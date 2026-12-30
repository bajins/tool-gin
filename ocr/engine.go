//go:build !noocr

// Package ocr 封装 go-ocr 的 PaddleOCR 与 DdddOCR 文字识别能力与运行时资源管理。
//
// assets.go 负责两套引擎模型与 ONNX Runtime 动态库的检查、下载；本文件负责图片校验、
// 引擎懒加载与结果转换。引擎在首次识别时创建并在进程内复用。
package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"sync"

	goocr "github.com/getcharzp/go-ocr"
	"github.com/getcharzp/go-ocr/ddddocr"
	"github.com/getcharzp/go-ocr/paddle"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// maxImagePixels 限制解码图片的总像素数，避免超大图片耗尽内存。
const maxImagePixels = 30_000_000

// 识别引擎标识，用于接口 engine 字段选择具体引擎。
const (
	// EnginePaddle PaddleOCR 通用文字检测与识别。
	EnginePaddle = "paddle"
	// EngineDdddocrCaptcha DdddOCR 验证码识别。
	EngineDdddocrCaptcha = "ddddocr-captcha"
	// EngineDdddocrDetect DdddOCR 文本区域检测。
	EngineDdddocrDetect = "ddddocr-detect"
)

// 识别流程中的哨兵错误，handler 据此映射面向用户的提示。
var (
	ErrNotReady          = errors.New("ocr: assets not ready")
	ErrEmptyImage        = errors.New("ocr: empty image")
	ErrInvalidImage      = errors.New("ocr: invalid image")
	ErrImageTooLarge     = errors.New("ocr: image too large")
	ErrUnsupportedEngine = errors.New("ocr: unsupported engine")
)

// Item 是单个文本块的识别结果。
type Item struct {
	Box   [4]int  `json:"box"`   // 文本框坐标 [x1, y1, x2, y2]，相对原图像素
	Text  string  `json:"text"`  // 识别出的文本；仅检测模式下为空
	Score float32 `json:"score"` // 置信度，0~1；验证码识别无置信度时不返回明细
}

// Result 是一次图片识别的完整结果。
type Result struct {
	Text   string `json:"text"`   // PaddleOCR 全文（每行一个文本块）或 DdddOCR 验证码识别串
	Items  []Item `json:"items"`  // 文本块或文本区域明细，保持引擎返回顺序
	Width  int    `json:"width"`  // 原图宽度（像素）
	Height int    `json:"height"` // 原图高度（像素）
}

// recognizer 抽象 Paddle 引擎能力，便于测试替换为桩实现。
type recognizer interface {
	RunOCR(img image.Image) ([]goocr.RecResult, error)
	Destroy()
}

// ddddRecognizer 抽象 DdddOCR 引擎能力，便于测试替换为桩实现。
type ddddRecognizer interface {
	Classification(img image.Image) (string, error)
	Detect(img image.Image) ([]ddddocr.DetResult, error)
	Destroy()
}

var (
	// engineMu 保护 Paddle 引擎单例的懒加载，避免并发请求重复创建会话。
	engineMu     sync.Mutex
	sharedEngine recognizer
	// engineFactory 创建 Paddle 引擎，测试中可替换为桩函数。
	engineFactory = newPaddleEngine

	// ddddEngineMu 保护 DdddOCR 引擎单例的懒加载。
	ddddEngineMu     sync.Mutex
	sharedDdddEngine ddddRecognizer
	// ddddEngineFactory 创建 DdddOCR 引擎，测试中可替换为桩函数。
	ddddEngineFactory = newDdddocrEngine
)

// newPaddleEngine 校验本地资源后创建 PaddleOCR 引擎。
// p 为模型与动态库的本地路径集合；资源缺失时返回包装 ErrNotReady 的错误。
func newPaddleEngine(p Paths) (recognizer, error) {
	if err := checkAssets(p.Dir); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotReady, err)
	}
	engine, err := paddle.NewEngine(paddle.Config{
		OnnxRuntimeLibPath: p.LibPath,
		DetModelPath:       p.DetPath,
		RecModelPath:       p.RecPath,
		DictPath:           p.DictPath,
	})
	if err != nil {
		return nil, err
	}
	return engine, nil
}

// newDdddocrEngine 校验本地资源后创建 DdddOCR 引擎。
// p 为模型、字典与动态库的本地路径集合；资源缺失时返回包装 ErrNotReady 的错误。
func newDdddocrEngine(p DdddocrPaths) (ddddRecognizer, error) {
	if err := checkDdddocrAssets(p.Dir); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotReady, err)
	}
	engine, err := ddddocr.NewEngine(ddddocr.Config{
		OnnxRuntimeLibPath: p.LibPath,
		ModelPath:          p.ModelPath,
		DetModelPath:       p.DetPath,
		DictPath:           p.DictPath,
	})
	if err != nil {
		return nil, err
	}
	return engine, nil
}

// getEngine 返回进程内共享的 PaddleOCR 引擎，首次调用时创建。
// 初始化失败时不会缓存，后续请求可再次尝试创建。
func getEngine() (recognizer, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	if sharedEngine != nil {
		return sharedEngine, nil
	}
	paths, err := assetPaths(PaddleAssetsDir)
	if err != nil {
		return nil, err
	}
	engine, err := engineFactory(paths)
	if err != nil {
		return nil, err
	}
	sharedEngine = engine
	return engine, nil
}

// getDdddocrEngine 返回进程内共享的 DdddOCR 引擎，首次调用时创建。
// 初始化失败时不会缓存，后续请求可再次尝试创建。
func getDdddocrEngine() (ddddRecognizer, error) {
	ddddEngineMu.Lock()
	defer ddddEngineMu.Unlock()
	if sharedDdddEngine != nil {
		return sharedDdddEngine, nil
	}
	paths, err := ddddocrAssetPaths(DdddocrAssetsDir)
	if err != nil {
		return nil, err
	}
	engine, err := ddddEngineFactory(paths)
	if err != nil {
		return nil, err
	}
	sharedDdddEngine = engine
	return engine, nil
}

// Available 报告当前构建是否包含 OCR 识别引擎。
func Available() bool { return true }

// Recognize 解码图片并按指定引擎执行识别。
// ctx 为请求上下文，用于提前感知取消；
// engine 为引擎标识（EnginePaddle、EngineDdddocrCaptcha、EngineDdddocrDetect）；
// data 为原始图片字节。
func Recognize(ctx context.Context, engine string, data []byte) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	switch engine {
	case EnginePaddle, EngineDdddocrCaptcha, EngineDdddocrDetect:
	default:
		return Result{}, fmt.Errorf("%w: %q", ErrUnsupportedEngine, engine)
	}
	img, err := decodeImage(data)
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	switch engine {
	case EnginePaddle:
		return recognizePaddle(img, width, height)
	case EngineDdddocrCaptcha:
		return recognizeDdddocrCaptcha(img, width, height)
	default:
		return recognizeDdddocrDetect(img, width, height)
	}
}

// recognizePaddle 使用 PaddleOCR 检测并识别图片中的全部文字。
// img 为已解码图片；width、height 为原图宽高。
func recognizePaddle(img image.Image, width, height int) (Result, error) {
	engine, err := getEngine()
	if err != nil {
		return Result{}, err
	}
	recs, err := engine.RunOCR(img)
	if err != nil {
		return Result{}, fmt.Errorf("run paddle ocr: %w", err)
	}
	return buildResult(recs, width, height), nil
}

// recognizeDdddocrCaptcha 使用 DdddOCR 识别验证码文本。
// img 为已解码图片；width、height 为原图宽高。
func recognizeDdddocrCaptcha(img image.Image, width, height int) (Result, error) {
	engine, err := getDdddocrEngine()
	if err != nil {
		return Result{}, err
	}
	text, err := engine.Classification(img)
	if err != nil {
		return Result{}, fmt.Errorf("run ddddocr classification: %w", err)
	}
	return Result{Text: text, Items: []Item{}, Width: width, Height: height}, nil
}

// recognizeDdddocrDetect 使用 DdddOCR 检测图片中的文本区域。
// img 为已解码图片；width、height 为原图宽高。
func recognizeDdddocrDetect(img image.Image, width, height int) (Result, error) {
	engine, err := getDdddocrEngine()
	if err != nil {
		return Result{}, err
	}
	boxes, err := engine.Detect(img)
	if err != nil {
		return Result{}, fmt.Errorf("run ddddocr detect: %w", err)
	}
	items := make([]Item, 0, len(boxes))
	for _, det := range boxes {
		items = append(items, Item{Box: det.Box, Score: det.Score})
	}
	return Result{Items: items, Width: width, Height: height}, nil
}

// decodeImage 校验并解码图片字节。
// data 为空返回 ErrEmptyImage；无法识别格式返回 ErrInvalidImage；
// 像素数超过 maxImagePixels 返回 ErrImageTooLarge。
func decodeImage(data []byte) (image.Image, error) {
	if len(data) == 0 {
		return nil, ErrEmptyImage
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidImage, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return nil, ErrImageTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidImage, err)
	}
	return img, nil
}

// buildResult 把 PaddleOCR 引擎结果转换为接口结构。
// recs 为 go-ocr 返回的识别块；width、height 为原图宽高。
func buildResult(recs []goocr.RecResult, width, height int) Result {
	items := make([]Item, 0, len(recs))
	lines := make([]string, 0, len(recs))
	for _, rec := range recs {
		text := strings.TrimSpace(rec.Text)
		items = append(items, Item{Box: rec.Box, Text: text, Score: rec.Score})
		if text != "" {
			lines = append(lines, text)
		}
	}
	return Result{
		Text:   strings.Join(lines, "\n"),
		Items:  items,
		Width:  width,
		Height: height,
	}
}
