// Package html2pdf 将 HTML 转换为 PDF。
//
// 渲染使用 folio 纯 Go 引擎；页面参数由表单传入，转化成 @page CSS 注入 HTML，
// 中文字体随二进制内嵌并通过 FallbackFonts 复用，远程资源使用内置内网拦截。
package html2pdf

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/carlos7ags/folio/document"
	"github.com/carlos7ags/folio/font"
	foliohtml "github.com/carlos7ags/folio/html"
	"golang.org/x/text/unicode/norm"
)

// cjkFontData 为 Noto Sans SC 的 TrueType 静态字重 400 实例（由 NotoSansSC-VF 实例化，
// 移除了康熙部首区段 U+2E80–U+2FFF 的 cmap 映射，避免 folio 提取文本时把常用汉字反查成部首字符；
// 许可证见 fonts/OFL.txt）。folio v0.11.1 嵌入 CFF/OTF 字体时字形不可见，必须使用 TrueType。
//
//go:embed fonts/NotoSansSC-Regular.ttf
var cjkFontData []byte

// emojiFontData 为 Noto Emoji 的 TrueType 静态字重 400 实例，作为中文字体之后的
// 回退，渲染 🌟、🚀、📅 等表情符号；许可证见 fonts/OFL-NotoEmoji.txt。
//
//go:embed fonts/NotoEmoji-Regular.ttf
var emojiFontData []byte

// 不可信 HTML 的渲染上限，防止超大或恶意输入耗尽资源。
const (
	maxElements        = 100000
	maxDepth           = 512
	maxAssetBytes      = 64 << 20
	remoteFetchTimeout = 10 * time.Second
)

// 参数校验失败的哨兵错误。
var (
	ErrInvalidPageSize    = errors.New("html2pdf: invalid page size")
	ErrInvalidOrientation = errors.New("html2pdf: invalid orientation")
	ErrInvalidMargin      = errors.New("html2pdf: invalid margin")
)

// pageSizes 把表单值（小写）映射到规范纸张名称。
var pageSizes = map[string]string{
	"a4":     "A4",
	"a3":     "A3",
	"letter": "Letter",
	"legal":  "Legal",
}

// remoteClient 抓取 HTML 引用的远程图片、样式表等资源，限制整体耗时。
var remoteClient = &http.Client{Timeout: remoteFetchTimeout}

// Margin 表示 PDF 页面四边边距，单位毫米。
type Margin struct {
	Top    float64
	Bottom float64
	Left   float64
	Right  float64
}

// Options 是已经校验、规范化的页面参数。
type Options struct {
	PageSize    string // A4、A3、Letter、Legal
	Orientation string // portrait、landscape
	Margin      Margin
}

// DefaultOptions 返回 A4 纵向、零边距的默认参数。
func DefaultOptions() Options {
	return Options{PageSize: "A4", Orientation: "portrait"}
}

// ParseOptions 解析并校验表单传入的页面参数。
// pageSize 可选 A4/A3/Letter/Legal（大小写不敏感）；orientation 可选 portrait/landscape；
// marginTop、marginBottom、marginLeft、marginRight 为毫米边距字符串，空取 0，要求非负有限数字。
// 空字符串统一取默认值。
func ParseOptions(pageSize, orientation, marginTop, marginBottom, marginLeft, marginRight string) (Options, error) {
	opts := DefaultOptions()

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

// paginateFixCSS 覆盖根元素固定高度：folio 遇到 html/body 的 height:100% 时只输出一页并裁剪后续内容。
const paginateFixCSS = "html, body { height: auto !important; }"

// supportedPseudoElements 是 folio 能正确解析的伪元素，其余 ::xxx 会被 folio 当成通配符匹配所有元素。
var supportedPseudoElements = map[string]bool{
	"before":      true,
	"after":       true,
	"marker":      true,
	"placeholder": true,
}

var (
	styleBlockPattern    = regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style>`)
	cssRulePattern       = regexp.MustCompile(`(?s)([^{}]*)\{([^{}]*)\}`)
	pseudoElementPattern = regexp.MustCompile(`::([a-zA-Z-][a-zA-Z0-9-]*)`)
)

// SanitizeHTML 移除 folio 无法正确解析的伪元素规则。
// htmlContent 为待转换的 HTML，只处理其中的 <style> 块。
// 不支持的 ::pseudo-element 选择器在 folio 中会匹配所有元素（例如
// ::-webkit-input-placeholder 的 color 泄漏到整篇文档），这里按浏览器语义将其剔除。
func SanitizeHTML(htmlContent string) string {
	return styleBlockPattern.ReplaceAllStringFunc(htmlContent, func(block string) string {
		open := strings.IndexByte(block, '>')
		closeStart := strings.LastIndex(strings.ToLower(block), "</style>")
		if open < 0 || closeStart < open {
			return block
		}
		return block[:open+1] + sanitizeCSS(block[open+1:closeStart]) + block[closeStart:]
	})
}

// sanitizeCSS 逐条检查 CSS 规则，剔除含不支持伪元素的选择器。
// css 为 <style> 块内的样式文本。
func sanitizeCSS(css string) string {
	return cssRulePattern.ReplaceAllStringFunc(css, func(rule string) string {
		parts := cssRulePattern.FindStringSubmatch(rule)
		prelude, decls := parts[1], parts[2]
		if strings.HasPrefix(strings.TrimSpace(prelude), "@") || !hasUnsupportedPseudoElement(prelude) {
			return rule
		}
		cleaned, ok := filterSelectors(prelude)
		if !ok {
			return ""
		}
		return cleaned + "{" + decls + "}"
	})
}

// hasUnsupportedPseudoElement 判断选择器串中是否含 folio 不支持的 ::pseudo-element。
// prelude 为规则 { 之前的选择器文本。
func hasUnsupportedPseudoElement(prelude string) bool {
	for _, m := range pseudoElementPattern.FindAllStringSubmatch(prelude, -1) {
		if !supportedPseudoElements[strings.ToLower(m[1])] {
			return true
		}
	}
	return false
}

// filterSelectors 从逗号分隔的选择器列表中移除不支持的项。
// prelude 为规则 { 之前的选择器文本；返回清理后的选择器串及是否仍有可用选择器。
func filterSelectors(prelude string) (string, bool) {
	var kept []string
	for _, sel := range splitSelectorList(prelude) {
		trimmed := strings.TrimSpace(sel)
		if trimmed == "" || hasUnsupportedPseudoElement(trimmed) {
			continue
		}
		kept = append(kept, trimmed)
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, ", "), true
}

// splitSelectorList 按顶层逗号拆分选择器列表，忽略括号、方括号与引号内的逗号。
// s 为选择器列表文本。
func splitSelectorList(s string) []string {
	var parts []string
	parenDepth, bracketDepth := 0, 0
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			parenDepth++
		case c == ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case c == '[':
			bracketDepth++
		case c == ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case c == ',' && parenDepth == 0 && bracketDepth == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// normalizeCJKRadicals 把康熙部首（U+2F00–U+2FDF）等兼容字符规范化为对应的常用汉字。
// htmlContent 为待转换的 HTML。内嵌字体移除了部首区段映射，且 folio 的反查会把共享字形
// 提取成部首字符，因此在渲染前统一规范化（如 ⽹ → 网）。
func normalizeCJKRadicals(htmlContent string) string {
	var b strings.Builder
	changed := false
	for _, r := range htmlContent {
		if r >= 0x2E80 && r <= 0x2FDF {
			if mapped := norm.NFKC.String(string(r)); mapped != string(r) {
				b.WriteString(mapped)
				changed = true
				continue
			}
		}
		b.WriteRune(r)
	}
	if !changed {
		return htmlContent
	}
	return b.String()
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

var (
	fallbackFontsOnce sync.Once
	fallbackFontFaces []font.Face
	fallbackFontErr   error
)

// loadFallbackFonts 惰性解析内嵌中文字体与 Emoji 字体，字体对象可被并发复用。
func loadFallbackFonts() ([]font.Face, error) {
	fallbackFontsOnce.Do(func() {
		cjk, err := font.ParseFont(cjkFontData)
		if err != nil {
			fallbackFontErr = err
			return
		}
		emoji, err := font.ParseFont(emojiFontData)
		if err != nil {
			fallbackFontErr = err
			return
		}
		fallbackFontFaces = []font.Face{cjk, emoji}
	})
	return fallbackFontFaces, fallbackFontErr
}

// Convert 将 HTML 转换为 PDF 字节。
// ctx 控制转换取消与超时；htmlContent 为待转换的 HTML；opts 需已通过 ParseOptions 校验。
func Convert(ctx context.Context, htmlContent string, opts Options) ([]byte, error) {
	faces, err := loadFallbackFonts()
	if err != nil {
		return nil, fmt.Errorf("html2pdf: load font: %w", err)
	}

	content := InjectStyle(normalizeCJKRadicals(SanitizeHTML(htmlContent)), opts.PageCSS()+"\n"+paginateFixCSS)
	doc := document.NewDocument(document.PageSize{Width: 595.28, Height: 841.89})
	err = doc.AddHTMLWithContext(ctx, content, &foliohtml.Options{
		FallbackFonts: faces,
		// 固定使用内嵌字体，不扫描宿主系统字体
		NoSystemFonts: true,
		// 允许抓取远程图片/样式，URLPolicy 留空使用内置内网地址拦截
		AllowRemoteFetch:   true,
		Client:             remoteClient,
		MaxElements:        maxElements,
		MaxDepth:           maxDepth,
		MaxTotalAssetBytes: maxAssetBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("html2pdf: convert: %w", err)
	}

	pdf, err := doc.ToBytes()
	if err != nil {
		return nil, fmt.Errorf("html2pdf: write: %w", err)
	}
	return pdf, nil
}
