package html2pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/carlos7ags/folio/reader"
)

// testEngines 是行为验证覆盖的两个渲染引擎。
var testEngines = []string{EngineGopdfgo, EngineFolio}

// forEachEngine 对每个受支持的渲染引擎分别执行 fn。
// t 为当前测试；fn 的第一个参数为子测试上下文，第二个参数为引擎名称。
func forEachEngine(t *testing.T, fn func(t *testing.T, engine string)) {
	t.Helper()
	for _, engine := range testEngines {
		t.Run(engine, func(t *testing.T) {
			fn(t, engine)
		})
	}
}

// optionsForEngine 返回指定引擎的默认页面参数。
// engine 为引擎名称。
func optionsForEngine(engine string) Options {
	opts := DefaultOptions()
	opts.Engine = engine
	return opts
}

func TestParseOptionsDefaults(t *testing.T) {
	got, err := ParseOptions("", "", "", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != DefaultOptions() {
		t.Fatalf("got %+v, want %+v", got, DefaultOptions())
	}
	if got.Engine != EngineGopdfgo {
		t.Fatalf("default engine = %q, want %q", got.Engine, EngineGopdfgo)
	}
}

func TestParseOptionsNormalizesValues(t *testing.T) {
	got, err := ParseOptions(" letter ", "LANDSCAPE", "10", "20.5", "0", " 5 ", " FOLIO ")
	if err != nil {
		t.Fatal(err)
	}
	want := Options{
		Engine:      EngineFolio,
		PageSize:    "Letter",
		Orientation: "landscape",
		Margin:      Margin{Top: 10, Bottom: 20.5, Left: 0, Right: 5},
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseOptionsRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name string
		args [7]string
		want error
	}{
		{"should reject unknown engine", [7]string{"A4", "portrait", "0", "0", "0", "0", "weasyprint"}, ErrInvalidEngine},
		{"should reject unknown page size", [7]string{"B5"}, ErrInvalidPageSize},
		{"should reject unknown orientation", [7]string{"A4", "sideways"}, ErrInvalidOrientation},
		{"should reject negative margin", [7]string{"A4", "portrait", "-1"}, ErrInvalidMargin},
		{"should reject non-numeric margin", [7]string{"A4", "portrait", "abc"}, ErrInvalidMargin},
		{"should reject NaN margin", [7]string{"A4", "portrait", "NaN"}, ErrInvalidMargin},
		{"should reject infinite margin", [7]string{"A4", "portrait", "0", "Inf"}, ErrInvalidMargin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseOptions(tt.args[0], tt.args[1], tt.args[2], tt.args[3], tt.args[4], tt.args[5], tt.args[6])
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestOptionsPageCSS(t *testing.T) {
	opts := Options{
		PageSize:    "A4",
		Orientation: "landscape",
		Margin:      Margin{Top: 10, Bottom: 0, Left: 12.5, Right: 5},
	}
	want := `@page {
    size: A4 landscape;
    margin-top: 10mm;
    margin-bottom: 0mm;
    margin-left: 12.5mm;
    margin-right: 5mm;
}`
	if got := opts.PageCSS(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestInjectStyle(t *testing.T) {
	const style = "<style>\n@page {\n}\n</style>\n"
	tests := []struct {
		name string
		html string
		want string
	}{
		{
			"should insert before closing head",
			"<html><head><title>x</title></head><body>hi</body></html>",
			"<html><head><title>x</title>" + style + "</head><body>hi</body></html>",
		},
		{
			"should match uppercase head",
			"<html><HEAD></HEAD><body>hi</body></html>",
			"<html><HEAD>" + style + "</HEAD><body>hi</body></html>",
		},
		{
			"should insert before body when head missing",
			"<html><body>hi</body></html>",
			"<html>" + style + "<body>hi</body></html>",
		},
		{
			"should prepend when head and body missing",
			"<p>hi</p>",
			style + "<p>hi</p>",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := InjectStyle(tt.html, "@page {\n}"); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestConvertRejectsUnknownEngine(t *testing.T) {
	opts := DefaultOptions()
	opts.Engine = "unknown"
	if _, err := Convert(context.Background(), "<p>hi</p>", opts); !errors.Is(err, ErrInvalidEngine) {
		t.Fatalf("err = %v, want %v", err, ErrInvalidEngine)
	}
}

func TestConvertProducesPDFWithCJKText(t *testing.T) {
	src := `<!DOCTYPE html>
<html lang="zh-CN">
<head><title>测试</title></head>
<body><h1>你好，世界</h1><p>HTML to PDF 中文测试。</p></body>
</html>`
	forEachEngine(t, func(t *testing.T, engine string) {
		pdf, err := Convert(context.Background(), src, optionsForEngine(engine))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
			t.Fatalf("output is not a PDF: %q", pdf[:min(len(pdf), 8)])
		}
		r, err := reader.Parse(pdf)
		if err != nil {
			t.Fatalf("parse generated pdf: %v", err)
		}
		if r.PageCount() != 1 {
			t.Fatalf("page count = %d, want 1", r.PageCount())
		}
		page, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		text, err := page.ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"你好", "世界", "中文测试"} {
			if !strings.Contains(text, want) {
				t.Fatalf("extracted text %q does not contain %q", text, want)
			}
		}
	})
}

func TestConvertHonorsPageCSS(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine string) {
		opts := optionsForEngine(engine)
		opts.PageSize = "A3"
		opts.Orientation = "landscape"
		opts.Margin = Margin{Top: 10, Bottom: 10, Left: 10, Right: 10}
		pdf, err := Convert(context.Background(), "<html><head></head><body><p>hi</p></body></html>", opts)
		if err != nil {
			t.Fatal(err)
		}
		r, err := reader.Parse(pdf)
		if err != nil {
			t.Fatal(err)
		}
		page, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		// A3 横向：1190.55 x 841.89 pt
		if page.Width < 1190 || page.Width > 1192 || page.Height < 841 || page.Height > 843 {
			t.Fatalf("page size = %v x %v, want landscape A3", page.Width, page.Height)
		}
	})
}

func TestConvertOverridesAuthorPageRule(t *testing.T) {
	src := `<html><head><style>@page { size: A5 portrait; margin: 0; }</style></head>
<body><p>hi</p></body></html>`
	forEachEngine(t, func(t *testing.T, engine string) {
		pdf, err := Convert(context.Background(), src, optionsForEngine(engine))
		if err != nil {
			t.Fatal(err)
		}
		r, err := reader.Parse(pdf)
		if err != nil {
			t.Fatal(err)
		}
		page, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		// 表单参数注入的 @page 在作者规则之后，应覆盖为 A4 纵向。
		if page.Width < 594 || page.Width > 597 || page.Height < 841 || page.Height > 843 {
			t.Fatalf("page size = %v x %v, want A4 portrait", page.Width, page.Height)
		}
	})
}

func TestConvertReturnsErrorWhenContextCanceled(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine string) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := Convert(ctx, "<html><body><p>hi</p></body></html>", optionsForEngine(engine)); err == nil {
			t.Fatal("expected error for canceled context")
		}
	})
}

func TestConvertBlocksLoopbackRemoteAssets(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine string) {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		src := `<html><body><p>hi</p><img src="` + server.URL + `/secret.png"></body></html>`
		if _, err := Convert(context.Background(), src, optionsForEngine(engine)); err != nil {
			t.Fatal(err)
		}
		if hits.Load() != 0 {
			t.Fatalf("converter fetched loopback URL %d times; must block it", hits.Load())
		}
	})
}

func TestEmbeddedFontsAreTrueType(t *testing.T) {
	cjk, emoji, err := loadEmbeddedFonts()
	if err != nil {
		t.Fatalf("load embedded fonts: %v", err)
	}
	for name, data := range map[string][]byte{
		"cjk":   cjk,
		"emoji": emoji,
	} {
		if len(data) < 4 {
			t.Fatalf("%s font too small", name)
		}
		// TrueType sfnt 版本标识；CFF OTF 在 folio 中字形不可见，必须保持 TrueType
		if sig := binary.BigEndian.Uint32(data[:4]); sig != 0x00010000 {
			t.Fatalf("%s font signature = 0x%08x, want TrueType 0x00010000", name, sig)
		}
	}
}

func TestSanitizeHTML(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"should drop webkit placeholder rule",
			`<style>body{color:#222}::-webkit-input-placeholder{color:#ccc}p{margin:0}</style>`,
			`<style>body{color:#222}p{margin:0}</style>`,
		},
		{
			"should drop moz placeholder rule",
			`<style>::-moz-placeholder{color:#ccc}</style>`,
			`<style></style>`,
		},
		{
			"should keep supported pseudo elements",
			`<style>p::before{content:"x"}a::after{color:red}li::marker{color:red}input::placeholder{color:red}</style>`,
			`<style>p::before{content:"x"}a::after{color:red}li::marker{color:red}input::placeholder{color:red}</style>`,
		},
		{
			"should keep clean selector from mixed list",
			`<style>p, ::-webkit-input-placeholder{color:#ccc}</style>`,
			`<style>p{color:#ccc}</style>`,
		},
		{
			"should leave inline style untouched",
			`<p style="color:#222">x</p>`,
			`<p style="color:#222">x</p>`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeHTML(tt.in); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}

	in := `<style>@media print { p, ::selection { color: red } }</style>`
	got := SanitizeHTML(in)
	if strings.Contains(got, "::selection") || !strings.Contains(got, "p{ color: red }") {
		t.Fatalf("media rule not sanitized: %q", got)
	}
}

func TestConvertIgnoresUnsupportedPseudoElementColor(t *testing.T) {
	src := `<html><head><style>body{color:#222}::-webkit-input-placeholder{color:#ccc}::-moz-placeholder{color:#ccc}</style></head>` +
		`<body><p>Hello</p></body></html>`
	forEachEngine(t, func(t *testing.T, engine string) {
		pdf, err := Convert(context.Background(), src, optionsForEngine(engine))
		if err != nil {
			t.Fatal(err)
		}
		r, err := reader.Parse(pdf)
		if err != nil {
			t.Fatal(err)
		}
		page, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		spans, err := page.TextSpans()
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for _, sp := range spans {
			text.WriteString(sp.Text)
			if sp.Color[0] > 0.5 {
				t.Fatalf("text color = %v, want dark body color", sp.Color)
			}
		}
		if !strings.Contains(text.String(), "Hello") {
			t.Fatalf("Hello not found in spans: %+v", spans)
		}
	})
}

func TestConvertPaginatesWhenRootHeightIsFixed(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<html><head><style>html,body{height:100%}p{margin:0 0 12px}</style></head><body>`)
	for i := 0; i < 120; i++ {
		b.WriteString("<p>第 " + strconv.Itoa(i) + " 行内容内容内容内容内容内容内容内容内容内容内容内容内容内容内容</p>")
	}
	b.WriteString("</body></html>")

	forEachEngine(t, func(t *testing.T, engine string) {
		pdf, err := Convert(context.Background(), b.String(), optionsForEngine(engine))
		if err != nil {
			t.Fatal(err)
		}
		r, err := reader.Parse(pdf)
		if err != nil {
			t.Fatal(err)
		}
		if r.PageCount() < 2 {
			t.Fatalf("page count = %d, want >= 2", r.PageCount())
		}
	})
}

func TestConvertPreservesUnifiedIdeographsAndEmoji(t *testing.T) {
	src := `<html><body><p>网络 面 广 入 高 生 目 工 力 用 十 ★☆</p><p>🌟 重要提醒 🚀 系统集成 📅 备考</p></body></html>`
	forEachEngine(t, func(t *testing.T, engine string) {
		pdf, err := Convert(context.Background(), src, optionsForEngine(engine))
		if err != nil {
			t.Fatal(err)
		}
		r, err := reader.Parse(pdf)
		if err != nil {
			t.Fatal(err)
		}
		page, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		text, err := page.ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		// 常用汉字不能反查成康熙部首（如 网 U+7F51 变成 ⽹ U+2F79），表情不能缺字
		for _, bad := range []string{"\u2f79", "\u2f00", "\u2f45", "\x00", "\ufffd"} {
			if strings.Contains(text, bad) {
				t.Fatalf("extracted text contains %q: %q", bad, text)
			}
		}
		for _, want := range []string{"网络", "★☆", "🌟", "🚀", "📅"} {
			if !strings.Contains(text, want) {
				t.Fatalf("extracted text %q does not contain %q", text, want)
			}
		}
	})
}

func TestConvertNormalizesKangxiRadicals(t *testing.T) {
	// 页面内容可能从 PDF/OCR 粘贴而来，含康熙部首字符（⽹ U+2F79、⼯ U+2F2F 等）
	src := "<html><body><p>⽹络⼯程师 ⾯ ⼴ ⼊ ⾼ ⽣ ⽬ ⼒ ⽤ ⼗</p></body></html>"
	forEachEngine(t, func(t *testing.T, engine string) {
		pdf, err := Convert(context.Background(), src, optionsForEngine(engine))
		if err != nil {
			t.Fatal(err)
		}
		r, err := reader.Parse(pdf)
		if err != nil {
			t.Fatal(err)
		}
		page, err := r.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		text, err := page.ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		compact := strings.Join(strings.Fields(text), "")
		if !strings.Contains(compact, "网络工程师面广入高生目力用十") {
			t.Fatalf("extracted text = %q, want normalized unified ideographs", text)
		}
		for _, bad := range []string{"⽹", "⼯", "\x00"} {
			if strings.Contains(text, bad) {
				t.Fatalf("extracted text contains %q: %q", bad, text)
			}
		}
	})
}

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255",
		"fe80::1", "fc00::1", "::ffff:127.0.0.1",
	}
	for _, s := range blocked {
		if ip := net.ParseIP(s); !isBlockedIP(ip) {
			t.Errorf("isBlockedIP(%s) = false, want true", s)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"}
	for _, s := range allowed {
		if ip := net.ParseIP(s); isBlockedIP(ip) {
			t.Errorf("isBlockedIP(%s) = true, want false", s)
		}
	}
	if !isBlockedIP(nil) {
		t.Error("isBlockedIP(nil) = false, want true")
	}
}

func TestFetchRemoteResourceRejectsInvalidURL(t *testing.T) {
	for _, rawURL := range []string{"ftp://example.com/a.png", "file:///etc/passwd", "http:///nohost"} {
		if _, err := fetchRemoteResource(rawURL); err == nil {
			t.Errorf("fetchRemoteResource(%q) = nil error, want error", rawURL)
		}
	}
}

func TestFetchRemoteResourceBlocksLoopback(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	if _, err := fetchRemoteResource(server.URL + "/x.png"); err == nil {
		t.Fatal("expected loopback fetch to be blocked")
	}
	if hits.Load() != 0 {
		t.Fatalf("loopback server was hit %d times", hits.Load())
	}
}
