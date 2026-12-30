package html2pdf

// PlutoPrint 测试集：用随附或自动下载的 PlutoBook CLI 渲染真实页面样本，验证集成可用并输出 PDF。
// ARM（linux/arm64）使用随仓库提交的二进制；其他平台在运行时从 GitHub Releases 下载并缓存到
// build/plutoprint-test/cache/，下载失败（如离线环境）时自动跳过，不参与正式编译与发布。

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// plutoprintReleaseTag 是测试集使用的 PlutoBook 发布版本。
	plutoprintReleaseTag = "v0.21.0"
	// plutoprintReleaseURL 是 PlutoBook GitHub Releases 的下载地址前缀。
	plutoprintReleaseURL = "https://github.com/plutoprint/plutobook/releases/download/" + plutoprintReleaseTag + "/"
	// plutoprintDownloadTimeout 是下载发布包的整体超时时间。
	plutoprintDownloadTimeout = 5 * time.Minute
	// plutoprintMaxDownloadBytes 是发布包大小上限，防止异常响应占满磁盘。
	plutoprintMaxDownloadBytes = 128 << 20
)

// plutoprintRelease 描述从 GitHub Releases 下载的官方 PlutoBook 包。
type plutoprintRelease struct {
	asset  string // 发布包文件名
	sha256 string // 发布包 SHA-256，取自 GitHub Release API 的 digest
	cli    string // 解压目录内 CLI 的相对路径
}

// plutoprintBundled 是随仓库提交的 PlutoBook CLI 相对路径（仅 ARM 平台）。
// 路径相对 html2pdf 包目录（go test 的工作目录）。
var plutoprintBundled = map[string]string{
	"linux/arm64": "testdata/plutoprint/linux-arm64/plutoprint",
}

// plutoprintReleases 是非 ARM 平台按需下载的官方发布包。
var plutoprintReleases = map[string]plutoprintRelease{
	"windows/amd64": {
		asset:  "plutobook-0.21.0-win-x64.zip",
		sha256: "4f6499ac0f8d396895c6a0b97eaee0736fe05f74f0f20bd9080531af2b10a8cc",
		cli:    "plutobook-win-x64/bin/html2pdf.exe",
	},
	"linux/amd64": {
		asset:  "plutobook-0.21.0-linux-x64.tar.gz",
		sha256: "c271692871dc5b697d3db73003e1062390c1b1f4b4703e86936d557affbcd23f",
		cli:    "plutobook-linux-x64/tools/html2pdf",
	},
}

// plutoprintCLIPath 返回当前平台可用的 PlutoBook CLI 绝对路径。
// t 为当前测试；随仓库分发的二进制缺失、平台不支持或发布包下载失败时调用 t.Skip 跳过测试。
func plutoprintCLIPath(t *testing.T) string {
	t.Helper()
	key := runtime.GOOS + "/" + runtime.GOARCH
	if rel, ok := plutoprintBundled[key]; ok {
		bin, err := filepath.Abs(rel)
		if err != nil {
			t.Fatalf("resolve plutoprint binary %q: %v", rel, err)
		}
		if _, err := os.Stat(bin); err != nil {
			t.Skipf("bundled plutoprint binary missing at %s (see testdata/plutoprint/README.md): %v", rel, err)
		}
		return makeExecutable(t, bin)
	}
	rel, ok := plutoprintReleases[key]
	if !ok {
		t.Skipf("plutoprint CLI not available for %s", key)
	}
	return makeExecutable(t, ensurePlutoprintRelease(t, rel))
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

// ensurePlutoprintRelease 返回下载并解压后的 CLI 绝对路径；已缓存时直接复用。
// t 为当前测试；rel 为发布包描述。下载失败（如离线）时跳过测试；校验失败按测试失败处理。
func ensurePlutoprintRelease(t *testing.T, rel plutoprintRelease) string {
	t.Helper()
	dirName := strings.TrimSuffix(strings.TrimSuffix(rel.asset, ".zip"), ".tar.gz")
	cacheRoot, err := filepath.Abs(filepath.Join("..", "build", "plutoprint-test", "cache", dirName))
	if err != nil {
		t.Fatalf("resolve cache dir: %v", err)
	}
	cli := filepath.Join(cacheRoot, filepath.FromSlash(rel.cli))
	if _, err := os.Stat(cli); err == nil {
		return cli
	}
	if err := os.MkdirAll(filepath.Dir(cacheRoot), 0o755); err != nil {
		t.Fatalf("create cache dir: %v", err)
	}
	archive := filepath.Join(filepath.Dir(cacheRoot), rel.asset)
	if err := downloadPlutoprintRelease(plutoprintReleaseURL+rel.asset, archive); err != nil {
		t.Skipf("download plutoprint release %s failed (offline?): %v", rel.asset, err)
	}
	defer os.Remove(archive)
	if err := verifySHA256(archive, rel.sha256); err != nil {
		t.Fatalf("verify plutoprint release %s: %v", rel.asset, err)
	}
	// 先解压到临时目录，成功后再替换缓存，避免中断留下半成品。
	tmpRoot := cacheRoot + ".tmp"
	if err := os.RemoveAll(tmpRoot); err != nil {
		t.Fatalf("clean temp dir: %v", err)
	}
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	if strings.HasSuffix(rel.asset, ".zip") {
		err = extractZip(archive, tmpRoot)
	} else {
		err = extractTarGz(archive, tmpRoot)
	}
	if err != nil {
		os.RemoveAll(tmpRoot)
		t.Fatalf("extract plutoprint release %s: %v", rel.asset, err)
	}
	if err := os.RemoveAll(cacheRoot); err != nil {
		t.Fatalf("replace cache dir: %v", err)
	}
	if err := os.Rename(tmpRoot, cacheRoot); err != nil {
		t.Fatalf("move extracted release into cache: %v", err)
	}
	return cli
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
