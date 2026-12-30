//go:build noocr

// noocr.go 为不包含 OCR 引擎的构建提供与完整实现一致的公共接口。
// 精简版用于 go-ocr 依赖无法编译的平台，识别请求统一返回平台不支持错误。
package ocr

import (
	"context"
	"errors"
)

// 识别引擎标识，与完整实现保持一致，供 handler 解析请求参数。
const (
	// EnginePaddle PaddleOCR 通用文字检测与识别。
	EnginePaddle = "paddle"
	// EngineDdddocrCaptcha DdddOCR 验证码识别。
	EngineDdddocrCaptcha = "ddddocr-captcha"
	// EngineDdddocrDetect DdddOCR 文本区域检测。
	EngineDdddocrDetect = "ddddocr-detect"
)

// 识别流程中的哨兵错误，与完整实现保持一致。
var (
	ErrNotReady            = errors.New("ocr: assets not ready")
	ErrEmptyImage          = errors.New("ocr: empty image")
	ErrInvalidImage        = errors.New("ocr: invalid image")
	ErrImageTooLarge       = errors.New("ocr: image too large")
	ErrUnsupportedEngine   = errors.New("ocr: unsupported engine")
	ErrUnsupportedPlatform = errors.New("ocr: unsupported platform")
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

// Paths 保存 PaddleOCR 运行所需的各个本地资源路径。
type Paths struct {
	Dir      string // 资源根目录
	LibPath  string // ONNX Runtime 动态库路径
	DetPath  string // 检测模型路径
	RecPath  string // 识别模型路径
	DictPath string // 识别字典路径
}

// DdddocrPaths 保存 DdddOCR 运行所需的各个本地资源路径。
type DdddocrPaths struct {
	Dir       string // 资源根目录
	LibPath   string // ONNX Runtime 动态库路径
	ModelPath string // 识别模型路径
	DetPath   string // 检测模型路径
	DictPath  string // 识别字典路径
}

// Available 报告当前构建是否包含 OCR 识别引擎。
func Available() bool { return false }

// EnsureAssets 在精简版中无需准备模型与动态库，直接返回成功。
// ctx 为调用上下文，当前实现不使用。
func EnsureAssets(ctx context.Context) error { return nil }

// Recognize 在精简版中统一返回平台不支持错误，由 handler 映射为 501 响应。
// ctx 为调用上下文；engine 为识别引擎标识；data 为图片字节，当前实现均不使用。
func Recognize(ctx context.Context, engine string, data []byte) (Result, error) {
	return Result{}, ErrUnsupportedPlatform
}
