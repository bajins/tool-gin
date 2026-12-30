//go:build !noocr

// assets.go 实现 PaddleOCR、DdddOCR 模型与 ONNX Runtime 动态库的检查与自动下载。
//
// 核心逻辑：按运行平台确定动态库文件名，本地文件达到最小大小阈值才视为有效；
// 缺失或大小不足的文件按候选下载源顺序尝试，某个源在一次调用中失败后跳过该源，
// 下载先写入临时 .part 文件，校验实际字节数达标后原子改名，失败则清理临时文件，
// 保证运行目录中不残留半成品文件；多个资源目录共享同一次调用中的来源跳过记录，
// 避免 HuggingFace 不可达时每个目录、每个文件重复等待连接超时。
package ocr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 资源目录常量，分别存放 PaddleOCR 与 DdddOCR 的模型和动态库。
const (
	PaddleAssetsDir  = "config/ocr/PaddleOCR"
	DdddocrAssetsDir = "config/ocr/DdddOCR"
)

// assetDownloadTimeout 是单个资源文件的下载超时时间。
const assetDownloadTimeout = 30 * time.Minute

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

// ErrUnsupportedPlatform 表示当前操作系统或 CPU 架构缺少对应的 ONNX Runtime 动态库。
var ErrUnsupportedPlatform = errors.New("ocr: unsupported platform")

// assetFile 描述单个需要下载校验的资源文件。
type assetFile struct {
	rel     string // 相对资源目录的路径，使用正斜杠分隔
	minSize int64  // 视为有效的最小文件字节数
}

// assetGroup 描述一组共享资源目录的资源清单。
type assetGroup struct {
	dir   string      // 资源根目录
	files []assetFile // 该目录下需要校验的资源文件
}

// assetSources 是候选下载源，按顺序尝试；测试中可替换以便离线运行。
var assetSources = []string{
	"https://huggingface.co/getcharzp/go-ocr/resolve/main",
	"https://www.modelscope.cn/models/getcharzp/go-ocr/resolve/master",
}

// assetHTTPClient 是下载资源使用的 HTTP 客户端。
// 仅设置连接与响应头超时，不设置整体超时，避免大文件下载被客户端超时中断；
// 单文件超时由下载时的 context 控制。
var assetHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout: 5 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	},
}

// onnxRuntimeLibPath 返回指定平台对应的 ONNX Runtime 动态库相对路径。
// 参数 goos 为目标操作系统（如 windows、linux、darwin）；
// 参数 goarch 为目标 CPU 架构（如 amd64、arm64）。
// 不支持的平台返回包装 ErrUnsupportedPlatform 的错误。
func onnxRuntimeLibPath(goos, goarch string) (string, error) {
	switch goos {
	case "windows":
		if goarch == "amd64" {
			return "lib/onnxruntime.dll", nil
		}
	case "linux":
		if goarch == "amd64" || goarch == "arm64" {
			return "lib/onnxruntime_" + goarch + ".so", nil
		}
	case "darwin":
		if goarch == "amd64" || goarch == "arm64" {
			return "lib/onnxruntime_" + goarch + ".dylib", nil
		}
	}
	return "", fmt.Errorf("%w: %s/%s", ErrUnsupportedPlatform, goos, goarch)
}

// paddleAssets 返回按顺序排列的 PaddleOCR 资源清单（动态库、检测模型、识别模型、字典）。
// 当前平台不受支持时返回包装 ErrUnsupportedPlatform 的错误。
func paddleAssets() ([]assetFile, error) {
	libRel, err := onnxRuntimeLibPath(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	return []assetFile{
		{rel: libRel, minSize: 5 << 20},
		{rel: "paddle_weights/det.onnx", minSize: 5 << 20},
		{rel: "paddle_weights/rec.onnx", minSize: 5 << 20},
		{rel: "paddle_weights/dict.txt", minSize: 10_000},
	}, nil
}

// ddddocrAssets 返回按顺序排列的 DdddOCR 资源清单（动态库、识别模型、检测模型、字典）。
// 当前平台不受支持时返回包装 ErrUnsupportedPlatform 的错误。
func ddddocrAssets() ([]assetFile, error) {
	libRel, err := onnxRuntimeLibPath(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	return []assetFile{
		{rel: libRel, minSize: 5 << 20},
		{rel: "ddddocr_weights/common.onnx", minSize: 5 << 20},
		{rel: "ddddocr_weights/common_det.onnx", minSize: 5 << 20},
		{rel: "ddddocr_weights/dict.txt", minSize: 10_000},
	}, nil
}

// assetPaths 根据资源根目录计算 PaddleOCR 的四个本地资源路径。
// 参数 dir 为资源根目录，可以是相对路径或绝对路径。
func assetPaths(dir string) (Paths, error) {
	assets, err := paddleAssets()
	if err != nil {
		return Paths{}, err
	}
	paths := Paths{Dir: dir}
	for i, a := range assets {
		dest := filepath.Join(dir, filepath.FromSlash(a.rel))
		switch i {
		case 0:
			paths.LibPath = dest
		case 1:
			paths.DetPath = dest
		case 2:
			paths.RecPath = dest
		case 3:
			paths.DictPath = dest
		}
	}
	return paths, nil
}

// ddddocrAssetPaths 根据资源根目录计算 DdddOCR 的四个本地资源路径。
// 参数 dir 为资源根目录，可以是相对路径或绝对路径。
func ddddocrAssetPaths(dir string) (DdddocrPaths, error) {
	assets, err := ddddocrAssets()
	if err != nil {
		return DdddocrPaths{}, err
	}
	paths := DdddocrPaths{Dir: dir}
	for i, a := range assets {
		dest := filepath.Join(dir, filepath.FromSlash(a.rel))
		switch i {
		case 0:
			paths.LibPath = dest
		case 1:
			paths.ModelPath = dest
		case 2:
			paths.DetPath = dest
		case 3:
			paths.DictPath = dest
		}
	}
	return paths, nil
}

// validFile 判断指定路径是否为大小达标的普通文件。
// 参数 path 为待检查的文件路径；
// 参数 minSize 为视为有效的最小字节数。
func validFile(path string, minSize int64) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir() && info.Size() >= minSize
}

// checkAssetFiles 检查指定资源清单在目录中的文件是否全部有效。
// 参数 dir 为资源根目录；
// 参数 assets 为资源清单。
// 全部有效返回 nil，否则返回点名缺失或无效文件相对路径的普通错误。
func checkAssetFiles(dir string, assets []assetFile) error {
	var invalid []string
	for _, a := range assets {
		dest := filepath.Join(dir, filepath.FromSlash(a.rel))
		if !validFile(dest, a.minSize) {
			invalid = append(invalid, a.rel)
		}
	}
	if len(invalid) > 0 {
		return fmt.Errorf("ocr: 资源目录 %s 缺失或无效: %s", dir, strings.Join(invalid, ", "))
	}
	return nil
}

// checkAssets 检查 PaddleOCR 资源目录中的全部文件是否有效。
// 参数 dir 为资源根目录。
// 全部有效返回 nil，否则返回点名缺失或无效文件相对路径的普通错误，不包装 ErrNotReady。
func checkAssets(dir string) error {
	assets, err := paddleAssets()
	if err != nil {
		return err
	}
	return checkAssetFiles(dir, assets)
}

// checkDdddocrAssets 检查 DdddOCR 资源目录中的全部文件是否有效。
// 参数 dir 为资源根目录。
// 全部有效返回 nil，否则返回点名缺失或无效文件相对路径的普通错误，不包装 ErrNotReady。
func checkDdddocrAssets(dir string) error {
	assets, err := ddddocrAssets()
	if err != nil {
		return err
	}
	return checkAssetFiles(dir, assets)
}

// EnsureAssets 确保 PaddleOCR 与 DdddOCR 的默认资源目录完整可用，缺失时自动下载。
// 参数 ctx 控制下载请求的生命周期与取消。
// 平台不受支持时返回包装 ErrUnsupportedPlatform 的错误；各分组下载错误通过 errors.Join 返回。
func EnsureAssets(ctx context.Context) error {
	paddle, err := paddleAssets()
	if err != nil {
		return err
	}
	ddddocr, err := ddddocrAssets()
	if err != nil {
		return err
	}
	return ensureGroups(ctx, []assetGroup{
		{dir: PaddleAssetsDir, files: paddle},
		{dir: DdddocrAssetsDir, files: ddddocr},
	})
}

// ensureAssets 检查指定资源目录并下载缺失或无效的 PaddleOCR 资源。
// 参数 ctx 控制下载请求的生命周期与取消；
// 参数 dir 为 PaddleOCR 资源根目录。
func ensureAssets(ctx context.Context, dir string) error {
	assets, err := paddleAssets()
	if err != nil {
		return err
	}
	return ensureGroups(ctx, []assetGroup{{dir: dir, files: assets}})
}

// ensureGroups 依次检查多个资源分组并下载缺失或无效的文件。
// 参数 ctx 控制下载请求的生命周期与取消；
// 参数 groups 为资源分组列表。
// 所有分组共享来源跳过记录；单个分组失败不阻止后续分组，最终返回各组错误的合并结果。
func ensureGroups(ctx context.Context, groups []assetGroup) error {
	skipped := make(map[string]error, len(assetSources))
	var groupErrs []error
	for _, group := range groups {
		if err := ensureGroup(ctx, group, skipped); err != nil {
			groupErrs = append(groupErrs, err)
		}
	}
	return errors.Join(groupErrs...)
}

// ensureGroup 检查单个资源分组并下载其缺失或无效的文件。
// 参数 ctx 控制下载请求的生命周期与取消；
// 参数 group 为待检查的资源分组；
// 参数 skipped 为跨分组共享的失败来源记录，失败的来源会被写入其中。
func ensureGroup(ctx context.Context, group assetGroup, skipped map[string]error) error {
	var missing []assetFile
	for _, a := range group.files {
		dest := filepath.Join(group.dir, filepath.FromSlash(a.rel))
		if !validFile(dest, a.minSize) {
			missing = append(missing, a)
		}
	}
	if len(missing) == 0 {
		return nil
	}

	relList := make([]string, 0, len(missing))
	for _, a := range missing {
		relList = append(relList, a.rel)
	}
	log.Printf("ocr: 资源目录 %s 缺失或无效资源，开始下载: %s", group.dir, strings.Join(relList, ", "))

	for _, a := range missing {
		dest := filepath.Join(group.dir, filepath.FromSlash(a.rel))
		downloaded := false
		var errs []error
		// 正常情况下失败来源会被共享跳过；若所有来源此前都已失败，则清空跳过记录
		// 再尝试一轮，避免前一分组全部失败后后续分组完全没有可尝试的来源。
		for attempt := 0; attempt < 2 && !downloaded; attempt++ {
			attempted := false
			for _, source := range assetSources {
				if reason, ok := skipped[source]; ok {
					errs = append(errs, fmt.Errorf("%s: 已跳过（%v）", source, reason))
					continue
				}
				attempted = true
				rawURL := strings.TrimRight(source, "/") + "/" + a.rel
				log.Printf("ocr: 下载资源 %s，来源: %s", dest, rawURL)
				written, err := downloadAsset(ctx, rawURL, dest, a.minSize)
				if err != nil {
					skipped[source] = err
					log.Printf("ocr: 资源 %s 从 %s 下载失败: %v", dest, rawURL, err)
					errs = append(errs, fmt.Errorf("%s: %w", source, err))
					continue
				}
				log.Printf("ocr: 资源 %s 下载完成，共 %d 字节", dest, written)
				downloaded = true
				break
			}
			if attempted || len(assetSources) == 0 {
				break
			}
			clear(skipped)
			errs = errs[:0]
		}
		if !downloaded {
			if len(errs) == 0 {
				return fmt.Errorf("ocr: 资源目录 %s: 下载 %s 失败: 未配置可用下载源", group.dir, a.rel)
			}
			return fmt.Errorf("ocr: 资源目录 %s: 下载 %s 失败: %w", group.dir, a.rel, errors.Join(errs...))
		}
	}
	return nil
}

// downloadAsset 从指定地址下载单个资源文件到目标路径。
// 参数 ctx 为父上下文，内部为单文件下载附加超时；
// 参数 rawURL 为资源下载地址；
// 参数 dest 为目标文件路径，父目录不存在时自动创建；
// 参数 minSize 为下载内容的最小字节数要求。
// 下载内容先写入 dest+".part"，校验实际字节数达标后原子改名，任何失败都会清理临时文件。
func downloadAsset(ctx context.Context, rawURL, dest string, minSize int64) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, assetDownloadTimeout)
	defer cancel()

	part := dest + ".part"
	success := false
	defer func() {
		if !success {
			os.Remove(part)
		}
	}()

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := assetHTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP 状态码 %d", resp.StatusCode)
	}

	f, err := os.Create(part)
	if err != nil {
		return 0, err
	}
	written, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return 0, copyErr
	}
	if written < minSize {
		return 0, fmt.Errorf("文件大小 %d 字节小于最小要求 %d 字节", written, minSize)
	}
	if err := os.Rename(part, dest); err != nil {
		return 0, err
	}
	success = true
	return written, nil
}
