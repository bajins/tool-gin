package html2pdf

// PlutoPrint 测试集：用随附的 PlutoBook CLI 渲染真实页面样本，验证集成可用并输出 PDF。
// 仅在当前平台存在对应二进制时运行，其他平台或缺少文件时自动跳过；
// 二进制位于 testdata/plutoprint/<os>-<arch>/，只作为本地测试资产，不参与正式编译与发布。

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/carlos7ags/folio/reader"
)

// plutoprintCLIs 按 GOOS/GOARCH 映射随测试集分发的 PlutoBook CLI 相对路径。
// 路径相对 html2pdf 包目录（go test 的工作目录）。
var plutoprintCLIs = map[string]string{
	"windows/amd64": "testdata/plutoprint/windows-amd64/html2pdf.exe",
	"linux/amd64":   "testdata/plutoprint/linux-amd64/plutoprint",
	"linux/arm64":   "testdata/plutoprint/linux-arm64/plutoprint",
}

// plutoprintCLIPath 返回当前平台可用的 PlutoBook CLI 绝对路径。
// t 为当前测试；平台不受支持、二进制缺失或无法赋予执行权限时调用 t.Skip 跳过测试。
func plutoprintCLIPath(t *testing.T) string {
	t.Helper()
	key := runtime.GOOS + "/" + runtime.GOARCH
	rel, ok := plutoprintCLIs[key]
	if !ok {
		t.Skipf("plutoprint test binary not bundled for %s", key)
	}
	bin, err := filepath.Abs(rel)
	if err != nil {
		t.Fatalf("resolve plutoprint binary %q: %v", rel, err)
	}
	info, err := os.Stat(bin)
	if err != nil {
		t.Skipf("plutoprint test binary missing at %s (see testdata/plutoprint/README.md): %v", rel, err)
	}
	// 从 Windows 复制到仓库的 Linux 二进制可能没有执行位，运行前补上。
	if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
		if err := os.Chmod(bin, 0o755); err != nil {
			t.Skipf("plutoprint binary %s is not executable and chmod failed: %v", rel, err)
		}
	}
	return bin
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
