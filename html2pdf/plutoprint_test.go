package html2pdf

// PlutoPrint 测试集：用随附（linux/arm64）或运行时从 GitHub Releases 解析下载的 PlutoBook CLI
// 渲染真实页面样本，验证集成可用并输出 PDF。下载包缓存到 build/plutoprint-test/cache/；
// 平台无官方发布包、下载失败（如离线环境）时自动跳过，不参与正式编译与发布。

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/carlos7ags/folio/reader"
)

const (
	// plutoprintReleasesAPI 列出 PlutoBook 全部发布版本（新→旧），用于挑选含当前平台发布包的最新版本。
	plutoprintReleasesAPI = "https://api.github.com/repos/plutoprint/plutobook/releases?per_page=30"
	// plutoprintAPITimeout 是查询发布列表的超时时间。
	plutoprintAPITimeout = 30 * time.Second
	// plutoprintDownloadTimeout 是下载发布包的整体超时时间。
	plutoprintDownloadTimeout = 5 * time.Minute
	// plutoprintMaxDownloadBytes 是发布包大小上限，防止异常响应占满磁盘。
	plutoprintMaxDownloadBytes = 128 << 20
)

// plutoprintRelease 描述从 GitHub Releases 选中的官方发布包。
type plutoprintRelease struct {
	tag    string // 发布标签，如 v0.21.0
	asset  string // 发布包文件名
	url    string // 下载地址
	sha256 string // 发布包 SHA-256（取自 GitHub API digest，可能为空）
}

// plutoprintAssetMatchers 按 GOOS/GOARCH 匹配各版本的发布包文件名。
// 各版本资产命名并不统一（如 win-x64 与旧的 win64），且部分版本只发布了部分平台，
// 因此按平台特征匹配并在版本列表中向下寻找第一个包含匹配资产的版本。
var plutoprintAssetMatchers = map[string]func(name string) bool{
	"windows/amd64": func(name string) bool {
		n := strings.ToLower(name)
		return strings.HasSuffix(n, ".zip") && strings.Contains(n, "win") && !strings.Contains(n, "arm")
	},
	"linux/amd64": func(name string) bool {
		n := strings.ToLower(name)
		return strings.HasSuffix(n, ".tar.gz") && strings.Contains(n, "linux") &&
			(strings.Contains(n, "x64") || strings.Contains(n, "amd64") || strings.Contains(n, "x86_64"))
	},
	"darwin/arm64": func(name string) bool {
		n := strings.ToLower(name)
		return strings.HasSuffix(n, ".tar.gz") && strings.Contains(n, "macos") && strings.Contains(n, "arm64")
	},
}

// githubRelease 是 GitHub Releases API 返回的最小字段集合。
type githubRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

// plutoprintBundled 是随仓库提交的 PlutoBook CLI 相对路径。
// 官方 Releases 无 linux/arm64 产物，该平台使用自行交叉编译的全静态单文件二进制。
// 路径相对 html2pdf 包目录（go test 的工作目录）。
var plutoprintBundled = map[string]string{
	"linux/arm64": "testdata/plutoprint/linux-arm64/plutoprint",
}

// plutoprintCLIPath 返回当前平台可用的 PlutoBook CLI 绝对路径。
// t 为当前测试；随仓库分发的二进制缺失、平台无官方发布包或发布包下载失败时调用 t.Skip 跳过测试。
func plutoprintCLIPath(t *testing.T) string {
	t.Helper()
	key := runtime.GOOS + "/" + runtime.GOARCH
	if rel, ok := plutoprintBundled[key]; ok {
		bin, err := filepath.Abs(rel)
		if err != nil {
			t.Fatalf("resolve bundled plutoprint binary %q: %v", rel, err)
		}
		if _, err := os.Stat(bin); err != nil {
			t.Skipf("bundled plutoprint binary missing at %s (see testdata/plutoprint/README.md): %v", rel, err)
		}
		return makeExecutable(t, bin)
	}
	match, ok := plutoprintAssetMatchers[key]
	if !ok {
		t.Skipf("no plutoprint release available for %s", key)
	}
	return makeExecutable(t, ensurePlutoprintCLI(t, key, match))
}

// ensurePlutoprintCLI 解析当前平台最新可用的发布包并返回其 CLI 绝对路径。
// t 为当前测试；key 为 GOOS/GOARCH；match 为发布包文件名匹配函数。
// 已缓存时直接复用；查询发布列表失败时回退到上次成功解析的缓存，仍不可用则跳过测试。
func ensurePlutoprintCLI(t *testing.T, key string, match func(string) bool) string {
	t.Helper()
	cacheRoot, err := filepath.Abs(filepath.Join("..", "build", "plutoprint-test", "cache"))
	if err != nil {
		t.Fatalf("resolve cache dir: %v", err)
	}
	stateFile := filepath.Join(cacheRoot, strings.ReplaceAll(key, "/", "-")+".asset")

	rel, err := fetchLatestPlutoprintRelease(key, match)
	if err != nil {
		// 离线或 GitHub API 受限时回退到上次成功解析并缓存的发布包。
		if asset, readErr := readCachedAsset(stateFile); readErr == nil {
			if cli := findPlutoprintCLI(filepath.Join(cacheRoot, assetBase(asset))); cli != "" {
				return cli
			}
		}
		t.Skipf("resolve latest plutoprint release failed (offline?): %v", err)
	}

	cacheDir := filepath.Join(cacheRoot, assetBase(rel.asset))
	if cli := findPlutoprintCLI(cacheDir); cli != "" {
		writeCachedAsset(t, stateFile, rel.asset)
		return cli
	}

	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		t.Fatalf("create cache dir: %v", err)
	}
	archive := filepath.Join(cacheRoot, rel.asset)
	if err := downloadPlutoprintRelease(rel.url, archive); err != nil {
		t.Skipf("download plutoprint release %s failed (offline?): %v", rel.asset, err)
	}
	defer os.Remove(archive)
	if rel.sha256 != "" {
		if err := verifySHA256(archive, rel.sha256); err != nil {
			t.Fatalf("verify plutoprint release %s: %v", rel.asset, err)
		}
	}
	// 先解压到临时目录，成功后再替换缓存，避免中断留下半成品。
	tmpDir := cacheDir + ".tmp"
	if err := os.RemoveAll(tmpDir); err != nil {
		t.Fatalf("clean temp dir: %v", err)
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	if strings.HasSuffix(rel.asset, ".zip") {
		err = extractZip(archive, tmpDir)
	} else {
		err = extractTarGz(archive, tmpDir)
	}
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("extract plutoprint release %s: %v", rel.asset, err)
	}
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatalf("replace cache dir: %v", err)
	}
	if err := os.Rename(tmpDir, cacheDir); err != nil {
		t.Fatalf("move extracted release into cache: %v", err)
	}
	cli := findPlutoprintCLI(cacheDir)
	if cli == "" {
		t.Fatalf("plutoprint release %s does not contain %s", rel.asset, plutoprintCLIName())
	}
	writeCachedAsset(t, stateFile, rel.asset)
	t.Logf("downloaded plutoprint %s (%s)", rel.asset, rel.tag)
	return cli
}

// fetchLatestPlutoprintRelease 查询 GitHub Releases，返回第一个包含当前平台发布包的正式版本。
// key 为 GOOS/GOARCH，仅用于错误信息；match 为发布包文件名匹配函数。
func fetchLatestPlutoprintRelease(key string, match func(string) bool) (plutoprintRelease, error) {
	ctx, cancel := context.WithTimeout(context.Background(), plutoprintAPITimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, plutoprintReleasesAPI, nil)
	if err != nil {
		return plutoprintRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return plutoprintRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return plutoprintRelease{}, fmt.Errorf("github api status %s", resp.Status)
	}
	var releases []githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases); err != nil {
		return plutoprintRelease{}, fmt.Errorf("decode releases: %w", err)
	}
	for _, r := range releases {
		if r.Draft || r.Prerelease {
			continue
		}
		for _, a := range r.Assets {
			if !match(a.Name) {
				continue
			}
			return plutoprintRelease{
				tag:    r.TagName,
				asset:  a.Name,
				url:    a.BrowserDownloadURL,
				sha256: strings.TrimPrefix(a.Digest, "sha256:"),
			}, nil
		}
	}
	return plutoprintRelease{}, fmt.Errorf("no release asset matches %s", key)
}

// assetBase 返回发布包文件名去掉归档扩展名后的缓存目录名。
// asset 为发布包文件名。
func assetBase(asset string) string {
	return strings.TrimSuffix(strings.TrimSuffix(asset, ".zip"), ".tar.gz")
}

// plutoprintCLIName 返回当前平台发布包内的 CLI 文件名。
func plutoprintCLIName() string {
	if runtime.GOOS == "windows" {
		return "html2pdf.exe"
	}
	return "html2pdf"
}

// findPlutoprintCLI 在解压目录中查找 CLI 文件，找不到返回空串。
// dir 为解压目录。
func findPlutoprintCLI(dir string) string {
	name := plutoprintCLIName()
	found := ""
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != name {
			return nil
		}
		found = path
		return filepath.SkipAll
	})
	return found
}

// readCachedAsset 读取上次成功解析的发布包文件名。
// path 为状态文件路径。
func readCachedAsset(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	asset := strings.TrimSpace(string(data))
	if asset == "" {
		return "", errors.New("empty cached asset")
	}
	return asset, nil
}

// writeCachedAsset 记录本次成功解析的发布包文件名，供离线时回退。
// t 为当前测试；path 为状态文件路径；asset 为发布包文件名。
func writeCachedAsset(t *testing.T, path, asset string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(asset+"\n"), 0o644); err != nil {
		t.Fatalf("write cached asset: %v", err)
	}
}

// makeExecutable 在类 Unix 平台为二进制补执行位（从 Windows 复制或解压可能丢失），返回原路径。
// t 为当前测试；path 为二进制路径。
func makeExecutable(t *testing.T, path string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return path
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat plutoprint binary: %v", err)
	}
	if info.Mode()&0o111 == 0 {
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatalf("chmod plutoprint binary: %v", err)
		}
	}
	return path
}

// downloadPlutoprintRelease 把 url 下载到 dest 文件，限制总耗时与体积。
// url 为发布包地址；dest 为本地保存路径。
func downloadPlutoprintRelease(url, dest string) error {
	ctx, cancel := context.WithTimeout(context.Background(), plutoprintDownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(resp.Body, plutoprintMaxDownloadBytes+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(dest)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if n > plutoprintMaxDownloadBytes {
		os.Remove(dest)
		return fmt.Errorf("release archive exceeds %d bytes", plutoprintMaxDownloadBytes)
	}
	return nil
}

// verifySHA256 校验文件的 SHA-256 是否等于 want。
// path 为待校验文件；want 为期望的十六进制摘要。
func verifySHA256(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("sha256 = %s, want %s", got, want)
	}
	return nil
}

// safeArchivePath 把归档内路径解析到 dest 下，拒绝绝对路径与越界路径。
// dest 为解压目标根目录；name 为归档内路径（斜杠分隔）。
func safeArchivePath(dest, name string) (string, error) {
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("absolute archive path %q", name)
	}
	target := filepath.Join(dest, filepath.FromSlash(name))
	rel, err := filepath.Rel(dest, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	return target, nil
}

// extractZip 把 zip 归档解压到 dest，拒绝越界路径。
// archive 为 zip 文件路径；dest 为解压目标目录。
func extractZip(archive, dest string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		target, err := safeArchivePath(dest, f.Name)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		if err := writeFile(target, rc, 0o644); err != nil {
			rc.Close()
			return err
		}
		if err := rc.Close(); err != nil {
			return err
		}
	}
	return nil
}

// tarSymlink 是 tar 归档中待还原的符号链接。
type tarSymlink struct {
	name     string // 归档内链接路径
	linkname string // 链接内容（相对链接所在目录）
	target   string // 归档内目标路径（已解析）
}

// extractTarGz 把 tar.gz 归档解压到 dest：先还原目录与普通文件，再还原符号链接。
// archive 为 tar.gz 文件路径；dest 为解压目标目录。
func extractTarGz(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	// 符号链接可能指向后面才出现的文件或链接，等普通文件全部落盘后再还原。
	var links []tarSymlink
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		target, err := safeArchivePath(dest, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := writeFile(target, tr, os.FileMode(hdr.Mode).Perm()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(hdr.Linkname) {
				return fmt.Errorf("absolute symlink %q -> %q", hdr.Name, hdr.Linkname)
			}
			linkTarget := filepath.Join(filepath.Dir(hdr.Name), hdr.Linkname)
			if _, err := safeArchivePath(dest, linkTarget); err != nil {
				return err
			}
			links = append(links, tarSymlink{name: hdr.Name, linkname: hdr.Linkname, target: linkTarget})
		}
	}
	return restoreTarSymlinks(dest, links)
}

// restoreTarSymlinks 还原 tar 归档内的符号链接；不支持符号链接的环境退化为复制目标文件。
// 链接可能指向尚未还原的其他链接，按轮次重试直到全部完成。
// dest 为解压根目录；links 为待还原的符号链接。
func restoreTarSymlinks(dest string, links []tarSymlink) error {
	for len(links) > 0 {
		var pending []tarSymlink
		for _, link := range links {
			if err := restoreTarSymlink(dest, link); err != nil {
				pending = append(pending, link)
			}
		}
		if len(pending) == len(links) {
			return fmt.Errorf("cannot restore symlink %q", pending[0].name)
		}
		links = pending
	}
	return nil
}

// restoreTarSymlink 还原单个符号链接，失败时退化为复制目标文件。
// dest 为解压根目录；link 为待还原的符号链接。
func restoreTarSymlink(dest string, link tarSymlink) error {
	target, err := safeArchivePath(dest, link.name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(link.linkname, target); err == nil {
		return nil
	}
	src, err := safeArchivePath(dest, link.target)
	if err != nil {
		return err
	}
	return copyFile(src, target)
}

// writeFile 把 r 的内容写入 path，使用指定的文件权限。
// path 为落盘路径；r 为内容来源；perm 为文件权限。
func writeFile(path string, r io.Reader, perm os.FileMode) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// copyFile 把 src 内容复制到 dst。
// src 为源文件路径；dst 为目标文件路径。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeFile(dst, in, 0o644)
}

// runPlutoprintCLI 在独立临时目录中调用 PlutoBook CLI 渲染 HTML 并返回生成的 PDF 字节。
// bin 为 PlutoBook CLI 绝对路径；htmlContent 为待渲染的 HTML。
// CLI 的输入路径需为相对路径（Windows 版对盘符绝对路径会报错），因此统一在临时目录内执行。
func runPlutoprintCLI(t *testing.T, bin, htmlContent string) []byte {
	t.Helper()
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "fixture.html"), []byte(htmlContent), 0o644); err != nil {
		t.Fatalf("write fixture html: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "fixture.html", "out.pdf")
	cmd.Dir = workDir
	if out, err := cmd.CombinedOutput(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("plutoprint cli failed: %v\n%s", err, out)
		}
		// 非退出码错误通常是 Linux 缺少运行库或二进制无法执行（如旧 glibc）。
		t.Skipf("plutoprint cli cannot run on this host: %v\n%s", err, out)
	}
	pdf, err := os.ReadFile(filepath.Join(workDir, "out.pdf"))
	if err != nil {
		t.Fatalf("read plutoprint output pdf: %v", err)
	}
	return pdf
}

// TestPlutoprintAssetMatchers 验证各平台发布包文件名匹配规则，覆盖不同版本的命名差异。
func TestPlutoprintAssetMatchers(t *testing.T) {
	cases := []struct {
		platform string
		asset    string
		want     bool
	}{
		{"windows/amd64", "plutobook-0.21.0-win-x64.zip", true},
		{"windows/amd64", "plutobook-win64-0.19.0.zip", true},
		{"windows/amd64", "plutobook-0.21.0-linux-x64.tar.gz", false},
		{"windows/amd64", "plutobook-0.21.0-win-arm64.zip", false},
		{"linux/amd64", "plutobook-0.21.0-linux-x64.tar.gz", true},
		{"linux/amd64", "plutobook-0.21.0-linux-arm64.tar.gz", false},
		{"linux/amd64", "plutobook-0.21.0-win-x64.zip", false},
		{"darwin/arm64", "plutobook-0.21.0-macos-arm64.tar.gz", true},
		{"darwin/arm64", "plutobook-0.21.0-linux-x64.tar.gz", false},
	}
	for _, c := range cases {
		match, ok := plutoprintAssetMatchers[c.platform]
		if !ok {
			t.Fatalf("no matcher for %s", c.platform)
		}
		if got := match(c.asset); got != c.want {
			t.Errorf("%s matcher(%q) = %v, want %v", c.platform, c.asset, got, c.want)
		}
	}
}

// TestPlutoprintRendersFixture 用 PlutoBook CLI 渲染 testdata/2.html 并校验 PDF 文本完整性。
// 页面参数与正式转换一致（默认 A4 纵向零边距，经 InjectStyle 注入 @page）。
// 生成的 PDF 同时复制到 build/plutoprint-test/2-<os>-<arch>.pdf，便于人工查看效果。
func TestPlutoprintRendersFixture(t *testing.T) {
	bin := plutoprintCLIPath(t)
	raw, err := os.ReadFile("testdata/2.html")
	if err != nil {
		t.Fatal(err)
	}
	// 与正式转换一致：把默认页面参数生成的 @page 规则注入 HTML，CLI 无需再传页面选项。
	htmlContent := InjectStyle(string(raw), DefaultOptions().PageCSS())
	pdf := runPlutoprintCLI(t, bin, htmlContent)

	if !strings.HasPrefix(string(pdf), "%PDF-") {
		t.Fatal("output is not a PDF file")
	}
	r, err := reader.Parse(pdf)
	if err != nil {
		t.Fatalf("parse plutoprint pdf: %v", err)
	}
	if r.PageCount() < 2 {
		t.Fatalf("page count = %d, want >= 2", r.PageCount())
	}
	var text strings.Builder
	for i := 0; i < r.PageCount(); i++ {
		page, err := r.Page(i)
		if err != nil {
			t.Fatal(err)
		}
		part, err := page.ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		text.WriteString(part)
	}
	extracted := text.String()
	// 仅校验代表性中文文本块：plutoprint 把 emoji 渲染为位图（文本层无 emoji），
	// 有序列表序号在文本层映射为控制字符（提取为 U+FFFD），因此不校验 emoji、
	// 缺失字形标记与整页文本块。
	compact := compactText(extracted)
	for _, want := range []string{
		"网络工程师:考试内容包括网络技术基础",
		"面向对象分析与设计",
		"信息系统项目管理师因涉及管理理论较多",
	} {
		if !strings.Contains(compact, want) {
			t.Fatalf("extracted text does not contain %q", want)
		}
	}

	outDir := filepath.Join("..", "build", "plutoprint-test")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("create output dir: %v", err)
	}
	outPath := filepath.Join(outDir, "2-"+runtime.GOOS+"-"+runtime.GOARCH+".pdf")
	if err := os.WriteFile(outPath, pdf, 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}
	absOut, err := filepath.Abs(outPath)
	if err != nil {
		absOut = outPath
	}
	t.Logf("generated %s (%d pages, %d bytes)", absOut, r.PageCount(), len(pdf))
}
