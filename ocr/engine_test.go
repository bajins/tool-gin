//go:build !noocr

package ocr

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	goocr "github.com/getcharzp/go-ocr"
	"github.com/getcharzp/go-ocr/ddddocr"
)

// stubRecognizer 是 Paddle recognizer 的离线桩实现，记录调用次数并返回预设结果。
type stubRecognizer struct {
	mu      sync.Mutex
	results []goocr.RecResult
	runErr  error
	calls   int
}

// RunOCR 返回预设的识别结果，不执行真实推理。
// img 为用户上传图片解码后的对象，桩实现忽略该参数。
func (s *stubRecognizer) RunOCR(image.Image) ([]goocr.RecResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.results, s.runErr
}

// Destroy 释放资源，桩实现无需处理。
func (s *stubRecognizer) Destroy() {}

// stubDdddRecognizer 是 DdddOCR recognizer 的离线桩实现。
type stubDdddRecognizer struct {
	mu                  sync.Mutex
	text                string
	classificationErr   error
	boxes               []ddddocr.DetResult
	detectErr           error
	classificationCalls int
	detectCalls         int
}

// Classification 返回预设的验证码文本，不执行真实推理。
// img 为用户上传图片解码后的对象，桩实现忽略该参数。
func (s *stubDdddRecognizer) Classification(image.Image) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.classificationCalls++
	return s.text, s.classificationErr
}

// Detect 返回预设的文本区域，不执行真实推理。
// img 为用户上传图片解码后的对象，桩实现忽略该参数。
func (s *stubDdddRecognizer) Detect(image.Image) ([]ddddocr.DetResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detectCalls++
	return s.boxes, s.detectErr
}

// Destroy 释放资源，桩实现无需处理。
func (s *stubDdddRecognizer) Destroy() {}

// withStubEngine 替换 Paddle 引擎工厂并重置单例，测试结束后恢复。
// t 为当前测试；factory 为返回桩引擎或预设错误的工厂函数。
func withStubEngine(t *testing.T, factory func(Paths) (recognizer, error)) {
	t.Helper()
	oldFactory := engineFactory
	engineFactory = factory
	sharedEngine = nil
	t.Cleanup(func() {
		engineFactory = oldFactory
		sharedEngine = nil
	})
}

// withStubDdddEngine 替换 DdddOCR 引擎工厂并重置单例，测试结束后恢复。
// t 为当前测试；factory 为返回桩引擎或预设错误的工厂函数。
func withStubDdddEngine(t *testing.T, factory func(DdddocrPaths) (ddddRecognizer, error)) {
	t.Helper()
	oldFactory := ddddEngineFactory
	ddddEngineFactory = factory
	sharedDdddEngine = nil
	t.Cleanup(func() {
		ddddEngineFactory = oldFactory
		sharedDdddEngine = nil
	})
}

// forbidPaddleEngine 将 Paddle 引擎工厂替换为调用即失败的桩，确保分支不触发初始化。
// t 为当前测试。
func forbidPaddleEngine(t *testing.T) {
	t.Helper()
	old := engineFactory
	engineFactory = func(Paths) (recognizer, error) {
		t.Fatal("paddle engine factory must not be called")
		return nil, nil
	}
	t.Cleanup(func() { engineFactory = old })
}

// forbidDdddEngine 将 DdddOCR 引擎工厂替换为调用即失败的桩，确保分支不触发初始化。
// t 为当前测试。
func forbidDdddEngine(t *testing.T) {
	t.Helper()
	old := ddddEngineFactory
	ddddEngineFactory = func(DdddocrPaths) (ddddRecognizer, error) {
		t.Fatal("ddddocr engine factory must not be called")
		return nil, nil
	}
	t.Cleanup(func() { ddddEngineFactory = old })
}

// encodeTestPNG 生成指定尺寸的透明 PNG，用于构造合法图片字节。
// t 为当前测试；width、height 为图片宽高像素。
func encodeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pngHeaderWithSize 构造只有 IHDR/IEND 的 PNG 字节，用于携带超大尺寸声明。
// t 为当前测试；width、height 为伪造的图片宽高。
func pngHeaderWithSize(t *testing.T, width, height uint32) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // 位深
	ihdr[9] = 2 // RGB 颜色类型
	writePNGChunk(&buf, "IHDR", ihdr)
	writePNGChunk(&buf, "IEND", nil)
	return buf.Bytes()
}

// writePNGChunk 向缓冲区写入一个带长度和 CRC 的 PNG 数据块。
// buf 为目标缓冲区；kind 为块类型；data 为块数据。
func writePNGChunk(buf *bytes.Buffer, kind string, data []byte) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(data)))
	buf.Write(length[:])
	chunk := append([]byte(kind), data...)
	buf.Write(chunk)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], crc32.ChecksumIEEE(chunk))
	buf.Write(sum[:])
}

func TestRecognizeBuildsResult(t *testing.T) {
	stub := &stubRecognizer{results: []goocr.RecResult{
		{Box: [4]int{1, 2, 30, 20}, Text: " 你好 ", Score: 0.95},
		{Box: [4]int{1, 30, 30, 50}, Text: "   ", Score: 0.10},
		{Box: [4]int{1, 60, 30, 80}, Text: "world", Score: 0.88},
	}}
	forbidDdddEngine(t)
	var gotPaths Paths
	withStubEngine(t, func(p Paths) (recognizer, error) {
		gotPaths = p
		return stub, nil
	})

	result, err := Recognize(context.Background(), EnginePaddle, encodeTestPNG(t, 12, 9))
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "你好\nworld" {
		t.Fatalf("text = %q, want 你好\\nworld", result.Text)
	}
	if result.Width != 12 || result.Height != 9 {
		t.Fatalf("size = %dx%d, want 12x9", result.Width, result.Height)
	}
	if len(result.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(result.Items))
	}
	if result.Items[0].Text != "你好" || result.Items[0].Box != [4]int{1, 2, 30, 20} || result.Items[0].Score != 0.95 {
		t.Fatalf("first item = %+v", result.Items[0])
	}
	if result.Items[1].Text != "" {
		t.Fatalf("blank item text = %q, want empty", result.Items[1].Text)
	}
	if gotPaths.Dir != PaddleAssetsDir {
		t.Fatalf("paths dir = %q, want %q", gotPaths.Dir, PaddleAssetsDir)
	}
	if gotPaths.DetPath != filepath.Join(PaddleAssetsDir, "paddle_weights", "det.onnx") ||
		gotPaths.RecPath != filepath.Join(PaddleAssetsDir, "paddle_weights", "rec.onnx") ||
		gotPaths.DictPath != filepath.Join(PaddleAssetsDir, "paddle_weights", "dict.txt") {
		t.Fatalf("unexpected model paths: %+v", gotPaths)
	}
	if !strings.Contains(gotPaths.LibPath, "onnxruntime") {
		t.Fatalf("unexpected lib path: %q", gotPaths.LibPath)
	}
	if stub.calls != 1 {
		t.Fatalf("RunOCR calls = %d, want 1", stub.calls)
	}
}

func TestRecognizeEmptyEngineResultSerializesEmptyItems(t *testing.T) {
	stub := &stubRecognizer{results: nil}
	withStubEngine(t, func(Paths) (recognizer, error) { return stub, nil })

	result, err := Recognize(context.Background(), EnginePaddle, encodeTestPNG(t, 4, 4))
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "" || result.Items == nil || len(result.Items) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestRecognizeDdddocrCaptcha(t *testing.T) {
	stub := &stubDdddRecognizer{text: "f233g"}
	forbidPaddleEngine(t)
	var gotPaths DdddocrPaths
	withStubDdddEngine(t, func(p DdddocrPaths) (ddddRecognizer, error) {
		gotPaths = p
		return stub, nil
	})

	result, err := Recognize(context.Background(), EngineDdddocrCaptcha, encodeTestPNG(t, 12, 9))
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "f233g" {
		t.Fatalf("text = %q, want f233g", result.Text)
	}
	if result.Items == nil || len(result.Items) != 0 {
		t.Fatalf("items = %#v, want empty non-nil slice", result.Items)
	}
	if result.Width != 12 || result.Height != 9 {
		t.Fatalf("size = %dx%d, want 12x9", result.Width, result.Height)
	}
	if gotPaths.Dir != DdddocrAssetsDir {
		t.Fatalf("paths dir = %q, want %q", gotPaths.Dir, DdddocrAssetsDir)
	}
	if gotPaths.ModelPath != filepath.Join(DdddocrAssetsDir, "ddddocr_weights", "common.onnx") ||
		gotPaths.DetPath != filepath.Join(DdddocrAssetsDir, "ddddocr_weights", "common_det.onnx") ||
		gotPaths.DictPath != filepath.Join(DdddocrAssetsDir, "ddddocr_weights", "dict.txt") {
		t.Fatalf("unexpected model paths: %+v", gotPaths)
	}
	if !strings.Contains(gotPaths.LibPath, "onnxruntime") {
		t.Fatalf("unexpected lib path: %q", gotPaths.LibPath)
	}
	if stub.classificationCalls != 1 || stub.detectCalls != 0 {
		t.Fatalf("calls = classification %d detect %d", stub.classificationCalls, stub.detectCalls)
	}
}

func TestRecognizeDdddocrDetect(t *testing.T) {
	stub := &stubDdddRecognizer{boxes: []ddddocr.DetResult{
		{Box: [4]int{1, 2, 11, 8}, Score: 0.91},
		{Box: [4]int{2, 3, 9, 7}, Score: 0.45},
	}}
	forbidPaddleEngine(t)
	withStubDdddEngine(t, func(DdddocrPaths) (ddddRecognizer, error) { return stub, nil })

	result, err := Recognize(context.Background(), EngineDdddocrDetect, encodeTestPNG(t, 12, 9))
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "" {
		t.Fatalf("text = %q, want empty", result.Text)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(result.Items))
	}
	if result.Items[0].Box != [4]int{1, 2, 11, 8} || result.Items[0].Score != 0.91 || result.Items[0].Text != "" {
		t.Fatalf("first item = %+v", result.Items[0])
	}
	if result.Width != 12 || result.Height != 9 {
		t.Fatalf("size = %dx%d, want 12x9", result.Width, result.Height)
	}
	if stub.detectCalls != 1 || stub.classificationCalls != 0 {
		t.Fatalf("calls = classification %d detect %d", stub.classificationCalls, stub.detectCalls)
	}
}

func TestRecognizeDdddocrErrors(t *testing.T) {
	tests := []struct {
		name   string
		engine string
		stub   *stubDdddRecognizer
	}{
		{"should return error when classification fails", EngineDdddocrCaptcha, &stubDdddRecognizer{classificationErr: errors.New("classify failed")}},
		{"should return error when detect fails", EngineDdddocrDetect, &stubDdddRecognizer{detectErr: errors.New("detect failed")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			forbidPaddleEngine(t)
			withStubDdddEngine(t, func(DdddocrPaths) (ddddRecognizer, error) { return tt.stub, nil })
			if _, err := Recognize(context.Background(), tt.engine, encodeTestPNG(t, 4, 4)); err == nil {
				t.Fatal("expected error when engine fails")
			}
		})
	}
}

func TestRecognizeUnsupportedEngine(t *testing.T) {
	forbidPaddleEngine(t)
	forbidDdddEngine(t)
	_, err := Recognize(context.Background(), "unknown", []byte("not an image"))
	if !errors.Is(err, ErrUnsupportedEngine) {
		t.Fatalf("err = %v, want ErrUnsupportedEngine", err)
	}
}

func TestRecognizeRejectsEmptyImage(t *testing.T) {
	withStubEngine(t, func(Paths) (recognizer, error) {
		t.Fatal("engine factory must not be called")
		return nil, nil
	})
	_, err := Recognize(context.Background(), EnginePaddle, nil)
	if !errors.Is(err, ErrEmptyImage) {
		t.Fatalf("err = %v, want ErrEmptyImage", err)
	}
}

func TestRecognizeRejectsInvalidImage(t *testing.T) {
	withStubEngine(t, func(Paths) (recognizer, error) {
		t.Fatal("engine factory must not be called")
		return nil, nil
	})
	_, err := Recognize(context.Background(), EnginePaddle, []byte("not an image"))
	if !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("err = %v, want ErrInvalidImage", err)
	}
}

func TestRecognizeRejectsOversizedImage(t *testing.T) {
	withStubEngine(t, func(Paths) (recognizer, error) {
		t.Fatal("engine factory must not be called")
		return nil, nil
	})
	_, err := Recognize(context.Background(), EnginePaddle, pngHeaderWithSize(t, 6000, 6000))
	if !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("err = %v, want ErrImageTooLarge", err)
	}
}

func TestRecognizeContextCanceled(t *testing.T) {
	withStubEngine(t, func(Paths) (recognizer, error) {
		t.Fatal("engine factory must not be called")
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Recognize(ctx, EnginePaddle, encodeTestPNG(t, 4, 4))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestRecognizeEngineInitFailureIsRetried(t *testing.T) {
	stub := &stubRecognizer{results: []goocr.RecResult{{Text: "ok"}}}
	attempts := 0
	withStubEngine(t, func(Paths) (recognizer, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("create session failed")
		}
		return stub, nil
	})
	data := encodeTestPNG(t, 4, 4)

	if _, err := Recognize(context.Background(), EnginePaddle, data); err == nil {
		t.Fatal("first call should fail when engine init fails")
	}
	result, err := Recognize(context.Background(), EnginePaddle, data)
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if result.Text != "ok" {
		t.Fatalf("text = %q, want ok", result.Text)
	}
	if _, err := Recognize(context.Background(), EnginePaddle, data); err != nil {
		t.Fatalf("third call failed: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("factory attempts = %d, want 2", attempts)
	}
}

func TestRecognizeDdddocrInitFailureIsRetried(t *testing.T) {
	stub := &stubDdddRecognizer{text: "abcd"}
	attempts := 0
	forbidPaddleEngine(t)
	withStubDdddEngine(t, func(DdddocrPaths) (ddddRecognizer, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("create ddddocr session failed")
		}
		return stub, nil
	})
	data := encodeTestPNG(t, 4, 4)

	if _, err := Recognize(context.Background(), EngineDdddocrCaptcha, data); err == nil {
		t.Fatal("first call should fail when engine init fails")
	}
	result, err := Recognize(context.Background(), EngineDdddocrCaptcha, data)
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if result.Text != "abcd" {
		t.Fatalf("text = %q, want abcd", result.Text)
	}
	if _, err := Recognize(context.Background(), EngineDdddocrCaptcha, data); err != nil {
		t.Fatalf("third call failed: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("factory attempts = %d, want 2", attempts)
	}
}

func TestRecognizeEngineRunFailure(t *testing.T) {
	stub := &stubRecognizer{runErr: errors.New("inference exploded")}
	withStubEngine(t, func(Paths) (recognizer, error) { return stub, nil })
	_, err := Recognize(context.Background(), EnginePaddle, encodeTestPNG(t, 4, 4))
	if err == nil {
		t.Fatal("expected error when engine RunOCR fails")
	}
}

func TestRecognizeCreatesEngineOnceUnderConcurrency(t *testing.T) {
	stub := &stubRecognizer{results: []goocr.RecResult{{Text: "ok"}}}
	var mu sync.Mutex
	attempts := 0
	withStubEngine(t, func(Paths) (recognizer, error) {
		mu.Lock()
		attempts++
		mu.Unlock()
		return stub, nil
	})
	data := encodeTestPNG(t, 4, 4)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Recognize(context.Background(), EnginePaddle, data); err != nil {
				t.Errorf("Recognize failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if attempts != 1 {
		t.Fatalf("factory attempts = %d, want 1", attempts)
	}
	if stub.calls != 8 {
		t.Fatalf("RunOCR calls = %d, want 8", stub.calls)
	}
}

func TestNewPaddleEngineReportsNotReadyWhenAssetsMissing(t *testing.T) {
	paths, err := assetPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = newPaddleEngine(paths)
	if !errors.Is(err, ErrNotReady) {
		t.Fatalf("err = %v, want ErrNotReady", err)
	}
}

func TestNewDdddocrEngineReportsNotReadyWhenAssetsMissing(t *testing.T) {
	paths, err := ddddocrAssetPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = newDdddocrEngine(paths)
	if !errors.Is(err, ErrNotReady) {
		t.Fatalf("err = %v, want ErrNotReady", err)
	}
}
