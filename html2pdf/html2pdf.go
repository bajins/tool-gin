// Package html2pdf 将 HTML 转换为 PDF。
//
// 支持两个纯 Go 渲染引擎：默认 gopdfgo，可选 folio。页面参数由表单传入并转成
// @page CSS 注入 HTML；中文字体与 Emoji 字体压缩后随二进制内嵌，首次使用时解压并复用；
// 远程资源抓取会限制超时、体积并拦截内网地址。
package html2pdf

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 支持的渲染引擎标识。
const (
	EngineGopdfgo = "gopdfgo"
	EngineFolio   = "folio"
)

// cjkFontGzip 为 gzip 压缩后的 Noto Sans SC 字体数据，内容为 TrueType 静态字重 400 实例
// （由 NotoSansSC-VF 实例化，移除了康熙部首区段 U+2E80–U+2FFF 的 cmap 映射，避免 folio
// 提取文本时把常用汉字反查成部首字符；许可证见 fonts/OFL.txt）。folio v0.11.1 嵌入 CFF/OTF
// 字体时字形不可见，必须使用 TrueType。压缩存储用于减小二进制体积，首次使用时解压。
//
//go:embed fonts/NotoSansSC-Regular.ttf.gz
var cjkFontGzip []byte

// emojiFontGzip 为 gzip 压缩后的 Noto Emoji 字体数据，内容为 TrueType 静态字重 400 实例，
// 作为中文字体之后的回退，渲染 🌟、🚀、📅 等表情符号；许可证见 fonts/OFL-NotoEmoji.txt。
//
//go:embed fonts/NotoEmoji-Regular.ttf.gz
var emojiFontGzip []byte

var (
	embeddedFontsOnce sync.Once
	cjkFontData       []byte // 解压后的中文字体，两个引擎共享
	emojiFontData     []byte // 解压后的 Emoji 字体，两个引擎共享
	embeddedFontsErr  error
)

// loadEmbeddedFonts 惰性解压内嵌的中文与 Emoji 字体，结果在进程内缓存。
// 返回解压后的中文与 Emoji 字体 TrueType 字节及解压错误。
func loadEmbeddedFonts() (cjk, emoji []byte, err error) {
	embeddedFontsOnce.Do(func() {
		cjkFontData, embeddedFontsErr = gunzipFont("NotoSansSC-Regular.ttf", cjkFontGzip)
		if embeddedFontsErr != nil {
			return
		}
		emojiFontData, embeddedFontsErr = gunzipFont("NotoEmoji-Regular.ttf", emojiFontGzip)
	})
	return cjkFontData, emojiFontData, embeddedFontsErr
}

// gunzipFont 解压 gzip 编码的字体数据。
// name 为字体文件名，仅用于错误信息；compressed 为 gzip 压缩后的字体字节。
func gunzipFont(name string, compressed []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("html2pdf: open embedded font %s: %w", name, err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("html2pdf: decompress embedded font %s: %w", name, err)
	}
	return data, nil
}

// 远程资源抓取限制。
const (
	remoteFetchTimeout  = 10 * time.Second
	maxRemoteAssetBytes = 16 << 20
)

// 参数校验失败的哨兵错误。
var (
	ErrInvalidEngine      = errors.New("html2pdf: invalid engine")
	ErrInvalidPageSize    = errors.New("html2pdf: invalid page size")
	ErrInvalidOrientation = errors.New("html2pdf: invalid orientation")
	ErrInvalidMargin      = errors.New("html2pdf: invalid margin")
)

// engines 把表单值（小写）映射到规范引擎名称。
var engines = map[string]string{
	"gopdfgo": EngineGopdfgo,
	"folio":   EngineFolio,
}

// pageSizes 把表单值（小写）映射到规范纸张名称。
var pageSizes = map[string]string{
	"a4":     "A4",
	"a3":     "A3",
	"letter": "Letter",
	"legal":  "Legal",
}

// Margin 表示 PDF 页面四边边距，单位毫米。
type Margin struct {
	Top    float64
	Bottom float64
	Left   float64
	Right  float64
}

// Options 是已经校验、规范化的页面参数。
type Options struct {
	Engine      string // gopdfgo、folio
	PageSize    string // A4、A3、Letter、Legal
	Orientation string // portrait、landscape
	Margin      Margin
}

// DefaultOptions 返回默认引擎 gopdfgo、A4 纵向、零边距的参数。
func DefaultOptions() Options {
	return Options{Engine: EngineGopdfgo, PageSize: "A4", Orientation: "portrait"}
}

// ParseOptions 解析并校验表单传入的页面参数。
// pageSize 可选 A4/A3/Letter/Legal（大小写不敏感）；orientation 可选 portrait/landscape；
// marginTop、marginBottom、marginLeft、marginRight 为毫米边距字符串，空取 0，要求非负有限数字；
// engine 可选 gopdfgo/folio（大小写不敏感），空取默认 gopdfgo。
func ParseOptions(pageSize, orientation, marginTop, marginBottom, marginLeft, marginRight, engine string) (Options, error) {
	opts := DefaultOptions()

	if s := strings.TrimSpace(engine); s != "" {
		canonical, ok := engines[strings.ToLower(s)]
		if !ok {
			return Options{}, fmt.Errorf("%w: %q", ErrInvalidEngine, engine)
		}
		opts.Engine = canonical
	}

	if s := strings.TrimSpace(pageSize); s != "" {
		canonical, ok := pageSizes[strings.ToLower(s)]
		if !ok {
			return Options{}, fmt.Errorf("%w: %q", ErrInvalidPageSize, pageSize)
		}
		opts.PageSize = canonical
	}

	if s := strings.TrimSpace(orientation); s != "" {
		switch strings.ToLower(s) {
		case "portrait", "landscape":
			opts.Orientation = strings.ToLower(s)
		default:
			return Options{}, fmt.Errorf("%w: %q", ErrInvalidOrientation, orientation)
		}
	}

	margins := []struct {
		name string
		raw  string
		dst  *float64
	}{
		{"top", marginTop, &opts.Margin.Top},
		{"bottom", marginBottom, &opts.Margin.Bottom},
		{"left", marginLeft, &opts.Margin.Left},
		{"right", marginRight, &opts.Margin.Right},
	}
	for _, m := range margins {
		v, err := parseMargin(m.raw)
		if err != nil {
			return Options{}, fmt.Errorf("%w: %s %q", ErrInvalidMargin, m.name, m.raw)
		}
		*m.dst = v
	}
	return opts, nil
}

// parseMargin 解析单个边距值。
// raw 为空串时返回 0；负数、非数字与非有限值返回错误。
func parseMargin(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, errors.New("invalid margin value")
	}
	return v, nil
}

// PageCSS 生成与原 Flask 实现一致的 @page 规则。
func (o Options) PageCSS() string {
	return fmt.Sprintf(`@page {
    size: %s %s;
    margin-top: %smm;
    margin-bottom: %smm;
    margin-left: %smm;
    margin-right: %smm;
}`, o.PageSize, o.Orientation,
		formatNumber(o.Margin.Top), formatNumber(o.Margin.Bottom),
		formatNumber(o.Margin.Left), formatNumber(o.Margin.Right))
}

// formatNumber 以最短十进制形式输出数字，零统一输出为 "0"。
func formatNumber(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// InjectStyle 把 @page CSS 包装成 <style> 插入 HTML。
// htmlContent 为原始 HTML；css 为要插入的样式内容。
// 优先插在 </head> 之前，使表单参数覆盖页面自身的 @page 规则；
// 没有 </head> 时插在 <body> 之前，仍找不到则放到最前面。
func InjectStyle(htmlContent, css string) string {
	style := "<style>\n" + css + "\n</style>\n"
	lower := strings.ToLower(htmlContent)
	if i := strings.Index(lower, "</head>"); i >= 0 {
		return htmlContent[:i] + style + htmlContent[i:]
	}
	if i := strings.Index(lower, "<body"); i >= 0 {
		return htmlContent[:i] + style + htmlContent[i:]
	}
	return style + htmlContent
}

// Convert 将 HTML 转换为 PDF 字节。
// ctx 控制转换取消与超时；htmlContent 为待转换的 HTML；opts 需已通过 ParseOptions 校验。
func Convert(ctx context.Context, htmlContent string, opts Options) ([]byte, error) {
	switch opts.Engine {
	case "", EngineGopdfgo:
		return convertGopdfgo(ctx, htmlContent, opts)
	case EngineFolio:
		return convertFolio(ctx, htmlContent, opts)
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidEngine, opts.Engine)
	}
}
