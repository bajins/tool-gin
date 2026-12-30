//go:build !noocr

// assets_test.go 验证 PaddleOCR 资源的平台映射、本地校验、跳过与下载回退逻辑。
// 所有测试均使用 httptest 离线运行，不访问外部网络；测试通过替换包级 assetSources 注入本地服务。
package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// mustAssets 返回当前平台的资源清单，平台不受支持时跳过测试。
// 参数 t 为当前测试上下文。
func mustAssets(t *testing.T) []assetFile {
	t.Helper()
	assets, err := paddleAssets()
	if err != nil {
		t.Skipf("当前平台不受支持: %v", err)
	}
	return assets
}

// overrideAssetSources 临时替换候选下载源，并在测试结束时恢复。
// 参数 t 为当前测试上下文；
// 参数 sources 为本次测试使用的下载源列表。
func overrideAssetSources(t *testing.T, sources ...string) {
	t.Helper()
	old := assetSources
	assetSources = sources
	t.Cleanup(func() {
		assetSources = old
	})
}

// assetTestServer 是按资源相对路径返回固定内容的本地测试服务。
type assetTestServer struct {
	*httptest.Server
	mu       sync.Mutex
	hits     map[string]int
	payloads map[string][]byte
}

// newAssetTestServer 启动一个为每个资源路径返回达标字节内容的测试服务。
// 参数 t 为当前测试上下文；
// 参数 assets 为需要提供下载内容的资源清单。
func newAssetTestServer(t *testing.T, assets []assetFile) *assetTestServer {
	t.Helper()
	payloads := make(map[string][]byte, len(assets))
	for i, a := range assets {
		payloads[a.rel] = bytes.Repeat([]byte{byte('a' + i)}, int(a.minSize))
	}
	s := &assetTestServer{
		hits:     make(map[string]int),
		payloads: payloads,
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/")
		s.mu.Lock()
		s.hits[rel]++
		s.mu.Unlock()
		body, ok := s.payloads[rel]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

// hitCount 返回指定资源相对路径被请求的次数。
// 参数 rel 为资源相对路径。
func (s *assetTestServer) hitCount(rel string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[rel]
}

// totalHits 返回服务被请求的总次数。
func (s *assetTestServer) totalHits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.hits {
		total += n
	}
	return total
}

// newFailingTestServer 启动一个始终返回指定状态码并统计请求次数的测试服务。
// 参数 t 为当前测试上下文；
// 参数 status 为返回的 HTTP 状态码。
// 返回值第二个元素用于读取累计请求次数。
func newFailingTestServer(t *testing.T, status int) (*httptest.Server, func() int) {
	t.Helper()
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return hits
	}
}

// closedTestServerURL 返回一个已关闭的本地测试服务地址，用于模拟不可达下载源。
// 参数 t 为当前测试上下文。
func closedTestServerURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	return url
}

// createSizedFile 创建一个指定大小的稀疏文件。
// 参数 t 为当前测试上下文；
// 参数 path 为目标文件路径，父目录会自动创建；
// 参数 size 为目标文件字节数。
func createSizedFile(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建文件失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭文件失败: %v", err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatalf("设置文件大小失败: %v", err)
	}
}

// localAssetPath 将资源相对路径转换为本地路径。
// 参数 dir 为资源根目录；
// 参数 rel 为使用正斜杠分隔的资源相对路径。
func localAssetPath(dir, rel string) string {
	return filepath.Join(dir, filepath.FromSlash(rel))
}

// assertNoPartFiles 断言资源目录中不存在未完成的 .part 临时文件。
// 参数 t 为当前测试上下文；
// 参数 dir 为资源根目录。
func assertNoPartFiles(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".part") {
			t.Errorf("发现残留临时文件: %s", path)
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("遍历目录失败: %v", err)
	}
}

func TestOnnxRuntimeLibPath(t *testing.T) {
	cases := []struct {
		name          string
		goos          string
		goarch        string
		want          string
		wantErr       bool
		unsupportedOK bool
	}{
		{name: "should map windows amd64 to dll", goos: "windows", goarch: "amd64", want: "lib/onnxruntime.dll"},
		{name: "should map linux amd64 to so", goos: "linux", goarch: "amd64", want: "lib/onnxruntime_amd64.so"},
		{name: "should map linux arm64 to so", goos: "linux", goarch: "arm64", want: "lib/onnxruntime_arm64.so"},
		{name: "should map darwin amd64 to dylib", goos: "darwin", goarch: "amd64", want: "lib/onnxruntime_amd64.dylib"},
		{name: "should map darwin arm64 to dylib", goos: "darwin", goarch: "arm64", want: "lib/onnxruntime_arm64.dylib"},
		{name: "should reject windows arm64", goos: "windows", goarch: "arm64", wantErr: true, unsupportedOK: true},
		{name: "should reject windows 386", goos: "windows", goarch: "386", wantErr: true, unsupportedOK: true},
		{name: "should reject linux 386", goos: "linux", goarch: "386", wantErr: true, unsupportedOK: true},
		{name: "should reject darwin arm", goos: "darwin", goarch: "arm", wantErr: true, unsupportedOK: true},
		{name: "should reject unknown os", goos: "freebsd", goarch: "amd64", wantErr: true, unsupportedOK: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := onnxRuntimeLibPath(tc.goos, tc.goarch)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("期望返回错误，实际得到路径 %q", got)
				}
				if tc.unsupportedOK && !errors.Is(err, ErrUnsupportedPlatform) {
					t.Fatalf("错误应包装 ErrUnsupportedPlatform，实际: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("期望返回路径 %q，实际错误: %v", tc.want, err)
			}
			if got != tc.want {
				t.Fatalf("期望路径 %q，实际 %q", tc.want, got)
			}
		})
	}
}

func TestPaddleAssets(t *testing.T) {
	t.Run("should list dynamic library and weights in order with size thresholds", func(t *testing.T) {
		assets, err := paddleAssets()
		if err != nil {
			if errors.Is(err, ErrUnsupportedPlatform) {
				t.Skipf("当前平台不受支持: %v", err)
			}
			t.Fatalf("获取资源清单失败: %v", err)
		}
		libRel, err := onnxRuntimeLibPath(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			t.Fatalf("获取动态库路径失败: %v", err)
		}
		want := []assetFile{
			{rel: libRel, minSize: 5 << 20},
			{rel: "paddle_weights/det.onnx", minSize: 5 << 20},
			{rel: "paddle_weights/rec.onnx", minSize: 5 << 20},
			{rel: "paddle_weights/dict.txt", minSize: 10_000},
		}
		if len(assets) != len(want) {
			t.Fatalf("期望 %d 个资源，实际 %d 个", len(want), len(assets))
		}
		for i := range want {
			if assets[i] != want[i] {
				t.Fatalf("第 %d 个资源期望 %+v，实际 %+v", i, want[i], assets[i])
			}
		}
	})
}

func TestAssetPaths(t *testing.T) {
	t.Run("should join dir with every asset relative path", func(t *testing.T) {
		assets := mustAssets(t)
		dir := filepath.Join("config", "ocr", "PaddleOCR")
		paths, err := assetPaths(dir)
		if err != nil {
			t.Fatalf("计算资源路径失败: %v", err)
		}
		if paths.Dir != dir {
			t.Fatalf("期望 Dir %q，实际 %q", dir, paths.Dir)
		}
		if paths.LibPath != localAssetPath(dir, assets[0].rel) {
			t.Fatalf("期望 LibPath %q，实际 %q", localAssetPath(dir, assets[0].rel), paths.LibPath)
		}
		if paths.DetPath != localAssetPath(dir, assets[1].rel) {
			t.Fatalf("期望 DetPath %q，实际 %q", localAssetPath(dir, assets[1].rel), paths.DetPath)
		}
		if paths.RecPath != localAssetPath(dir, assets[2].rel) {
			t.Fatalf("期望 RecPath %q，实际 %q", localAssetPath(dir, assets[2].rel), paths.RecPath)
		}
		if paths.DictPath != localAssetPath(dir, assets[3].rel) {
			t.Fatalf("期望 DictPath %q，实际 %q", localAssetPath(dir, assets[3].rel), paths.DictPath)
		}
	})
}

func TestValidFile(t *testing.T) {
	t.Run("should accept regular file reaching min size", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "asset.bin")
		createSizedFile(t, path, 1024)
		if !validFile(path, 1024) {
			t.Fatal("大小达标的普通文件应视为有效")
		}
	})

	t.Run("should reject file smaller than min size", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "asset.bin")
		createSizedFile(t, path, 1023)
		if validFile(path, 1024) {
			t.Fatal("大小不足的文件应视为无效")
		}
	})

	t.Run("should reject missing path", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.bin")
		if validFile(path, 1) {
			t.Fatal("不存在的路径应视为无效")
		}
	})

	t.Run("should reject directory", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "dir")
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
		if validFile(path, 0) {
			t.Fatal("目录应视为无效")
		}
	})
}

func TestCheckAssets(t *testing.T) {
	t.Run("should report all missing asset relative paths", func(t *testing.T) {
		assets := mustAssets(t)
		err := checkAssets(t.TempDir())
		if err == nil {
			t.Fatal("空目录应返回错误")
		}
		for _, a := range assets {
			if !strings.Contains(err.Error(), a.rel) {
				t.Fatalf("错误信息应包含缺失资源 %q，实际: %v", a.rel, err)
			}
		}
	})

	t.Run("should report only invalid assets", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		createSizedFile(t, localAssetPath(dir, assets[0].rel), assets[0].minSize)
		createSizedFile(t, localAssetPath(dir, assets[1].rel), assets[1].minSize-1)
		createSizedFile(t, localAssetPath(dir, assets[2].rel), assets[2].minSize)
		err := checkAssets(dir)
		if err == nil {
			t.Fatal("存在无效资源时应返回错误")
		}
		if !strings.Contains(err.Error(), assets[1].rel) {
			t.Fatalf("错误信息应包含无效资源 %q，实际: %v", assets[1].rel, err)
		}
		if !strings.Contains(err.Error(), assets[3].rel) {
			t.Fatalf("错误信息应包含缺失资源 %q，实际: %v", assets[3].rel, err)
		}
		if strings.Contains(err.Error(), assets[0].rel) || strings.Contains(err.Error(), assets[2].rel) {
			t.Fatalf("错误信息不应包含有效资源，实际: %v", err)
		}
	})

	t.Run("should return nil when all assets are valid", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		for _, a := range assets {
			createSizedFile(t, localAssetPath(dir, a.rel), a.minSize)
		}
		if err := checkAssets(dir); err != nil {
			t.Fatalf("全部资源有效时应返回 nil，实际: %v", err)
		}
	})
}

func TestEnsureAssetsSkipsValidAssets(t *testing.T) {
	t.Run("should skip all valid assets and send no http request", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		for _, a := range assets {
			createSizedFile(t, localAssetPath(dir, a.rel), a.minSize)
		}
		srv, hits := newFailingTestServer(t, http.StatusInternalServerError)
		overrideAssetSources(t, srv.URL)

		if err := ensureAssets(context.Background(), dir); err != nil {
			t.Fatalf("资源齐全时不应返回错误，实际: %v", err)
		}
		if got := hits(); got != 0 {
			t.Fatalf("资源齐全时不应发起 HTTP 请求，实际请求 %d 次", got)
		}
		assertNoPartFiles(t, dir)
	})
}

func TestEnsureAssetsDownloadsFromPrimary(t *testing.T) {
	t.Run("should download missing assets from primary source and leave no part files", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		primary := newAssetTestServer(t, assets)
		mirror, mirrorHits := newFailingTestServer(t, http.StatusInternalServerError)
		// 主源地址故意带尾部斜杠，验证拼接下载地址时会去除多余斜杠。
		overrideAssetSources(t, primary.URL+"/", mirror.URL)

		if err := ensureAssets(context.Background(), dir); err != nil {
			t.Fatalf("从主源下载应成功，实际: %v", err)
		}
		for _, a := range assets {
			dest := localAssetPath(dir, a.rel)
			info, err := os.Stat(dest)
			if err != nil {
				t.Fatalf("资源 %q 应已下载: %v", a.rel, err)
			}
			if info.Size() != a.minSize {
				t.Fatalf("资源 %q 期望大小 %d，实际 %d", a.rel, a.minSize, info.Size())
			}
			content, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("读取资源 %q 失败: %v", a.rel, err)
			}
			if !bytes.Equal(content, primary.payloads[a.rel]) {
				t.Fatalf("资源 %q 内容与下载源不一致", a.rel)
			}
			if got := primary.hitCount(a.rel); got != 1 {
				t.Fatalf("资源 %q 期望请求主源 1 次，实际 %d 次", a.rel, got)
			}
		}
		if got := mirrorHits(); got != 0 {
			t.Fatalf("主源成功时不应请求镜像源，实际请求 %d 次", got)
		}
		assertNoPartFiles(t, dir)
	})
}

func TestEnsureAssetsFallsBackToMirror(t *testing.T) {
	t.Run("should fall back to mirror when primary returns 500 and try primary only once", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		primary, primaryHits := newFailingTestServer(t, http.StatusInternalServerError)
		mirror := newAssetTestServer(t, assets)
		overrideAssetSources(t, primary.URL, mirror.URL)

		if err := ensureAssets(context.Background(), dir); err != nil {
			t.Fatalf("回退镜像源应成功，实际: %v", err)
		}
		if got := primaryHits(); got != 1 {
			t.Fatalf("本次调用中主源应只尝试一次，实际 %d 次", got)
		}
		if got := mirror.totalHits(); got != len(assets) {
			t.Fatalf("镜像源应请求 %d 次，实际 %d 次", len(assets), got)
		}
		for _, a := range assets {
			dest := localAssetPath(dir, a.rel)
			content, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("资源 %q 应已下载: %v", a.rel, err)
			}
			if !bytes.Equal(content, mirror.payloads[a.rel]) {
				t.Fatalf("资源 %q 内容与镜像源不一致", a.rel)
			}
			if got := mirror.hitCount(a.rel); got != 1 {
				t.Fatalf("资源 %q 期望请求镜像源 1 次，实际 %d 次", a.rel, got)
			}
		}
		assertNoPartFiles(t, dir)
	})

	t.Run("should fall back to mirror when primary is unreachable", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		mirror := newAssetTestServer(t, assets)
		overrideAssetSources(t, closedTestServerURL(t), mirror.URL)

		if err := ensureAssets(context.Background(), dir); err != nil {
			t.Fatalf("主源不可达时回退镜像源应成功，实际: %v", err)
		}
		if got := mirror.totalHits(); got != len(assets) {
			t.Fatalf("镜像源应请求 %d 次，实际 %d 次", len(assets), got)
		}
		for _, a := range assets {
			dest := localAssetPath(dir, a.rel)
			content, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("资源 %q 应已下载: %v", a.rel, err)
			}
			if !bytes.Equal(content, mirror.payloads[a.rel]) {
				t.Fatalf("资源 %q 内容与镜像源不一致", a.rel)
			}
		}
		assertNoPartFiles(t, dir)
	})
}

func TestEnsureAssetsRejectsTooSmallDownload(t *testing.T) {
	t.Run("should treat undersized response as failure without leaving target or part file", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		var mu sync.Mutex
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			hits++
			mu.Unlock()
			_, _ = w.Write(bytes.Repeat([]byte("x"), 100))
		}))
		t.Cleanup(srv.Close)
		overrideAssetSources(t, srv.URL)

		err := ensureAssets(context.Background(), dir)
		if err == nil {
			t.Fatal("过小文件应视为下载失败并返回错误")
		}
		if !strings.Contains(err.Error(), assets[0].rel) {
			t.Fatalf("错误信息应包含失败资源 %q，实际: %v", assets[0].rel, err)
		}
		mu.Lock()
		gotHits := hits
		mu.Unlock()
		if gotHits != 1 {
			t.Fatalf("过小文件失败后应停止下载，实际请求 %d 次", gotHits)
		}
		for _, a := range assets {
			if _, err := os.Stat(localAssetPath(dir, a.rel)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("资源 %q 不应存在目标文件，实际 stat 错误: %v", a.rel, err)
			}
		}
		assertNoPartFiles(t, dir)
	})

	t.Run("should fall back to next source when primary serves undersized file", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		small := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprint(w, "error page")
		}))
		t.Cleanup(small.Close)
		mirror := newAssetTestServer(t, assets)
		overrideAssetSources(t, small.URL, mirror.URL)

		if err := ensureAssets(context.Background(), dir); err != nil {
			t.Fatalf("主源返回过小内容后应回退镜像源成功，实际: %v", err)
		}
		if got := mirror.totalHits(); got != len(assets) {
			t.Fatalf("镜像源应请求 %d 次，实际 %d 次", len(assets), got)
		}
		assertNoPartFiles(t, dir)
	})
}

func TestEnsureAssetsRedownloadsCorruptAsset(t *testing.T) {
	t.Run("should redownload undersized existing asset and overwrite it", func(t *testing.T) {
		assets := mustAssets(t)
		dir := t.TempDir()
		corruptIdx := 1
		for i, a := range assets {
			dest := localAssetPath(dir, a.rel)
			if i == corruptIdx {
				if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
					t.Fatalf("创建目录失败: %v", err)
				}
				if err := os.WriteFile(dest, []byte("broken"), 0o644); err != nil {
					t.Fatalf("写入损坏文件失败: %v", err)
				}
				continue
			}
			createSizedFile(t, dest, a.minSize)
		}
		primary := newAssetTestServer(t, assets)
		overrideAssetSources(t, primary.URL)

		if err := ensureAssets(context.Background(), dir); err != nil {
			t.Fatalf("重新下载损坏文件应成功，实际: %v", err)
		}
		corrupt := assets[corruptIdx]
		if got := primary.totalHits(); got != 1 {
			t.Fatalf("仅应下载损坏文件，实际总请求 %d 次", got)
		}
		if got := primary.hitCount(corrupt.rel); got != 1 {
			t.Fatalf("损坏文件应被请求 1 次，实际 %d 次", got)
		}
		dest := localAssetPath(dir, corrupt.rel)
		content, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("读取重新下载的文件失败: %v", err)
		}
		if !bytes.Equal(content, primary.payloads[corrupt.rel]) {
			t.Fatal("损坏文件未被重新下载的内容覆盖")
		}
		for i, a := range assets {
			if i == corruptIdx {
				continue
			}
			if got := primary.hitCount(a.rel); got != 0 {
				t.Fatalf("有效资源 %q 不应重新下载，实际请求 %d 次", a.rel, got)
			}
		}
		assertNoPartFiles(t, dir)
	})
}

// mustDdddocrAssets 返回当前平台的 DdddOCR 资源清单，平台不受支持时跳过测试。
// 参数 t 为当前测试上下文。
func mustDdddocrAssets(t *testing.T) []assetFile {
	t.Helper()
	assets, err := ddddocrAssets()
	if err != nil {
		t.Skipf("当前平台不受支持: %v", err)
	}
	return assets
}

// assertGroupFiles 断言分组目录下的全部资源均已下载且内容与期望一致。
// 参数 t 为当前测试上下文；
// 参数 dir 为资源根目录；
// 参数 assets 为期望的资源清单；
// 参数 payloads 为按相对路径索引的期望文件内容。
func assertGroupFiles(t *testing.T, dir string, assets []assetFile, payloads map[string][]byte) {
	t.Helper()
	for _, a := range assets {
		dest := localAssetPath(dir, a.rel)
		info, err := os.Stat(dest)
		if err != nil {
			t.Fatalf("资源 %q 应已下载: %v", a.rel, err)
		}
		if info.Size() != a.minSize {
			t.Fatalf("资源 %q 期望大小 %d，实际 %d", a.rel, a.minSize, info.Size())
		}
		content, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("读取资源 %q 失败: %v", a.rel, err)
		}
		want, ok := payloads[a.rel]
		if !ok {
			t.Fatalf("测试服务缺少资源 %q 的内容", a.rel)
		}
		if !bytes.Equal(content, want) {
			t.Fatalf("资源 %q 内容与下载源不一致", a.rel)
		}
	}
}

func TestAssetDirConstants(t *testing.T) {
	t.Run("should use separate default dirs for paddle and ddddocr", func(t *testing.T) {
		if PaddleAssetsDir != "config/ocr/PaddleOCR" {
			t.Fatalf("期望 PaddleAssetsDir 为 config/ocr/PaddleOCR，实际 %q", PaddleAssetsDir)
		}
		if DdddocrAssetsDir != "config/ocr/DdddOCR" {
			t.Fatalf("期望 DdddocrAssetsDir 为 config/ocr/DdddOCR，实际 %q", DdddocrAssetsDir)
		}
	})
}

func TestDdddocrAssets(t *testing.T) {
	t.Run("should list dynamic library and ddddocr weights in order with size thresholds", func(t *testing.T) {
		assets, err := ddddocrAssets()
		if err != nil {
			if errors.Is(err, ErrUnsupportedPlatform) {
				t.Skipf("当前平台不受支持: %v", err)
			}
			t.Fatalf("获取 DdddOCR 资源清单失败: %v", err)
		}
		libRel, err := onnxRuntimeLibPath(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			t.Fatalf("获取动态库路径失败: %v", err)
		}
		want := []assetFile{
			{rel: libRel, minSize: 5 << 20},
			{rel: "ddddocr_weights/common.onnx", minSize: 5 << 20},
			{rel: "ddddocr_weights/common_det.onnx", minSize: 5 << 20},
			{rel: "ddddocr_weights/dict.txt", minSize: 10_000},
		}
		if len(assets) != len(want) {
			t.Fatalf("期望 %d 个资源，实际 %d 个", len(want), len(assets))
		}
		for i := range want {
			if assets[i] != want[i] {
				t.Fatalf("第 %d 个资源期望 %+v，实际 %+v", i, want[i], assets[i])
			}
		}
	})
}

func TestDdddocrAssetPaths(t *testing.T) {
	t.Run("should join dir with every ddddocr asset relative path", func(t *testing.T) {
		assets := mustDdddocrAssets(t)
		dir := filepath.Join("config", "ocr", "DdddOCR")
		paths, err := ddddocrAssetPaths(dir)
		if err != nil {
			t.Fatalf("计算 DdddOCR 资源路径失败: %v", err)
		}
		if paths.Dir != dir {
			t.Fatalf("期望 Dir %q，实际 %q", dir, paths.Dir)
		}
		if paths.LibPath != localAssetPath(dir, assets[0].rel) {
			t.Fatalf("期望 LibPath %q，实际 %q", localAssetPath(dir, assets[0].rel), paths.LibPath)
		}
		if paths.ModelPath != localAssetPath(dir, assets[1].rel) {
			t.Fatalf("期望 ModelPath %q，实际 %q", localAssetPath(dir, assets[1].rel), paths.ModelPath)
		}
		if paths.DetPath != localAssetPath(dir, assets[2].rel) {
			t.Fatalf("期望 DetPath %q，实际 %q", localAssetPath(dir, assets[2].rel), paths.DetPath)
		}
		if paths.DictPath != localAssetPath(dir, assets[3].rel) {
			t.Fatalf("期望 DictPath %q，实际 %q", localAssetPath(dir, assets[3].rel), paths.DictPath)
		}
	})
}

func TestCheckDdddocrAssets(t *testing.T) {
	t.Run("should report all missing ddddocr asset relative paths", func(t *testing.T) {
		assets := mustDdddocrAssets(t)
		err := checkDdddocrAssets(t.TempDir())
		if err == nil {
			t.Fatal("空目录应返回错误")
		}
		for _, a := range assets {
			if !strings.Contains(err.Error(), a.rel) {
				t.Fatalf("错误信息应包含缺失资源 %q，实际: %v", a.rel, err)
			}
		}
	})

	t.Run("should report only invalid ddddocr assets", func(t *testing.T) {
		assets := mustDdddocrAssets(t)
		dir := t.TempDir()
		createSizedFile(t, localAssetPath(dir, assets[0].rel), assets[0].minSize)
		createSizedFile(t, localAssetPath(dir, assets[1].rel), assets[1].minSize-1)
		createSizedFile(t, localAssetPath(dir, assets[2].rel), assets[2].minSize)
		err := checkDdddocrAssets(dir)
		if err == nil {
			t.Fatal("存在无效资源时应返回错误")
		}
		if !strings.Contains(err.Error(), assets[1].rel) {
			t.Fatalf("错误信息应包含无效资源 %q，实际: %v", assets[1].rel, err)
		}
		if !strings.Contains(err.Error(), assets[3].rel) {
			t.Fatalf("错误信息应包含缺失资源 %q，实际: %v", assets[3].rel, err)
		}
		if strings.Contains(err.Error(), assets[0].rel) || strings.Contains(err.Error(), assets[2].rel) {
			t.Fatalf("错误信息不应包含有效资源，实际: %v", err)
		}
	})

	t.Run("should return nil when all ddddocr assets are valid", func(t *testing.T) {
		assets := mustDdddocrAssets(t)
		dir := t.TempDir()
		for _, a := range assets {
			createSizedFile(t, localAssetPath(dir, a.rel), a.minSize)
		}
		if err := checkDdddocrAssets(dir); err != nil {
			t.Fatalf("全部资源有效时应返回 nil，实际: %v", err)
		}
	})
}

func TestEnsureGroupsDownloadsBothGroups(t *testing.T) {
	t.Run("should download paddle and ddddocr assets into separate dirs without part files", func(t *testing.T) {
		paddle := mustAssets(t)
		ddddocr := mustDdddocrAssets(t)
		dirPaddle := filepath.Join(t.TempDir(), "PaddleOCR")
		dirDdddocr := filepath.Join(t.TempDir(), "DdddOCR")
		all := append(append([]assetFile{}, paddle...), ddddocr...)
		primary := newAssetTestServer(t, all)
		mirror, mirrorHits := newFailingTestServer(t, http.StatusInternalServerError)
		overrideAssetSources(t, primary.URL, mirror.URL)

		groups := []assetGroup{
			{dir: dirPaddle, files: paddle},
			{dir: dirDdddocr, files: ddddocr},
		}
		if err := ensureGroups(context.Background(), groups); err != nil {
			t.Fatalf("两个分组下载应成功，实际: %v", err)
		}
		if got := mirrorHits(); got != 0 {
			t.Fatalf("主源成功时不应请求镜像源，实际请求 %d 次", got)
		}
		if got := primary.totalHits(); got != len(all) {
			t.Fatalf("主源应请求 %d 次，实际 %d 次", len(all), got)
		}
		assertGroupFiles(t, dirPaddle, paddle, primary.payloads)
		assertGroupFiles(t, dirDdddocr, ddddocr, primary.payloads)
		assertNoPartFiles(t, dirPaddle)
		assertNoPartFiles(t, dirDdddocr)
	})
}

func TestEnsureGroupsSharesSkippedSources(t *testing.T) {
	t.Run("should try failing primary only once across both groups and download all from mirror", func(t *testing.T) {
		paddle := mustAssets(t)
		ddddocr := mustDdddocrAssets(t)
		dirPaddle := filepath.Join(t.TempDir(), "PaddleOCR")
		dirDdddocr := filepath.Join(t.TempDir(), "DdddOCR")
		all := append(append([]assetFile{}, paddle...), ddddocr...)
		primary, primaryHits := newFailingTestServer(t, http.StatusInternalServerError)
		mirror := newAssetTestServer(t, all)
		overrideAssetSources(t, primary.URL, mirror.URL)

		groups := []assetGroup{
			{dir: dirPaddle, files: paddle},
			{dir: dirDdddocr, files: ddddocr},
		}
		if err := ensureGroups(context.Background(), groups); err != nil {
			t.Fatalf("主源失败后回退镜像源应成功，实际: %v", err)
		}
		if got := primaryHits(); got != 1 {
			t.Fatalf("两个分组应共享主源失败跳过，主源总请求期望 1 次，实际 %d 次", got)
		}
		if got := mirror.totalHits(); got != len(all) {
			t.Fatalf("镜像源应请求 %d 次，实际 %d 次", len(all), got)
		}
		assertGroupFiles(t, dirPaddle, paddle, mirror.payloads)
		assertGroupFiles(t, dirDdddocr, ddddocr, mirror.payloads)
		assertNoPartFiles(t, dirPaddle)
		assertNoPartFiles(t, dirDdddocr)
	})
}

func TestEnsureGroupsContinuesAfterGroupFailure(t *testing.T) {
	badFiles := []assetFile{{rel: "broken/model.bin", minSize: 128}}
	goodFiles := []assetFile{
		{rel: "good/a.bin", minSize: 128},
		{rel: "good/b.bin", minSize: 64},
	}
	payloads := map[string][]byte{
		"broken/model.bin": bytes.Repeat([]byte("x"), 128),
		"good/a.bin":       bytes.Repeat([]byte("y"), 128),
		"good/b.bin":       bytes.Repeat([]byte("z"), 64),
	}

	// newMixedServer 对 broken/model.bin 返回 500，其余资源正常返回内容。
	newMixedServer := func() (*httptest.Server, func(rel string) int) {
		var mu sync.Mutex
		hits := make(map[string]int)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rel := strings.TrimPrefix(r.URL.Path, "/")
			mu.Lock()
			hits[rel]++
			mu.Unlock()
			if rel == "broken/model.bin" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			body, ok := payloads[rel]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(body)
		}))
		t.Cleanup(srv.Close)
		return srv, func(rel string) int {
			mu.Lock()
			defer mu.Unlock()
			return hits[rel]
		}
	}

	t.Run("should keep downloading later group when earlier group fails all sources", func(t *testing.T) {
		dirBad := filepath.Join(t.TempDir(), "Bad")
		dirGood := filepath.Join(t.TempDir(), "Good")
		primary, primaryHits := newMixedServer()
		mirror, mirrorHits := newMixedServer()
		overrideAssetSources(t, primary.URL, mirror.URL)

		groups := []assetGroup{
			{dir: dirBad, files: badFiles},
			{dir: dirGood, files: goodFiles},
		}
		err := ensureGroups(context.Background(), groups)
		if err == nil {
			t.Fatal("前一分组全部来源失败时应返回错误")
		}
		if !strings.Contains(err.Error(), badFiles[0].rel) {
			t.Fatalf("错误信息应包含失败资源 %q，实际: %v", badFiles[0].rel, err)
		}
		if !strings.Contains(err.Error(), dirBad) {
			t.Fatalf("错误信息应包含失败分组目录 %q，实际: %v", dirBad, err)
		}
		if primaryHits(badFiles[0].rel) != 1 || mirrorHits(badFiles[0].rel) != 1 {
			t.Fatalf("失败分组应分别尝试主源与镜像源各 1 次，实际主源 %d 次、镜像 %d 次",
				primaryHits(badFiles[0].rel), mirrorHits(badFiles[0].rel))
		}
		assertGroupFiles(t, dirGood, goodFiles, payloads)
		assertNoPartFiles(t, dirBad)
		assertNoPartFiles(t, dirGood)
	})

	t.Run("should join errors from multiple failed groups", func(t *testing.T) {
		dirBad := filepath.Join(t.TempDir(), "Bad")
		dirGood := filepath.Join(t.TempDir(), "Good")
		primary, _ := newFailingTestServer(t, http.StatusInternalServerError)
		overrideAssetSources(t, primary.URL)

		groups := []assetGroup{
			{dir: dirBad, files: badFiles},
			{dir: dirGood, files: goodFiles},
		}
		err := ensureGroups(context.Background(), groups)
		if err == nil {
			t.Fatal("多个分组失败时应返回合并错误")
		}
		if !strings.Contains(err.Error(), badFiles[0].rel) {
			t.Fatalf("错误信息应包含第一分组失败资源 %q，实际: %v", badFiles[0].rel, err)
		}
		if !strings.Contains(err.Error(), goodFiles[0].rel) {
			t.Fatalf("错误信息应包含第二分组失败资源 %q，实际: %v", goodFiles[0].rel, err)
		}
		if !strings.Contains(err.Error(), dirBad) || !strings.Contains(err.Error(), dirGood) {
			t.Fatalf("错误信息应包含两个分组目录，实际: %v", err)
		}
		for _, dest := range []string{
			localAssetPath(dirBad, badFiles[0].rel),
			localAssetPath(dirGood, goodFiles[0].rel),
		} {
			if _, statErr := os.Stat(dest); !errors.Is(statErr, fs.ErrNotExist) {
				t.Fatalf("失败资源不应存在目标文件 %q，实际 stat 错误: %v", dest, statErr)
			}
		}
		assertNoPartFiles(t, dirBad)
		assertNoPartFiles(t, dirGood)
	})
}
