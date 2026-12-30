package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"tool-gin/html2pdf"
	"tool-gin/ocr"
	"tool-gin/reptile"
	"tool-gin/webhook"

	"github.com/gin-gonic/gin"
)

func TestSystemInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/SystemInfo", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var resp Response
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != http.StatusOK {
		t.Fatalf("code = %d", resp.Code)
	}
	data, ok := resp.Data.(map[string]any)
	if !ok || data["Version"] == nil {
		t.Fatalf("unexpected data: %#v", resp.Data)
	}
}

func postForm(t *testing.T, r *gin.Engine, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	return w
}

// decodeResponseCode 解析 JSON 响应中的业务状态码。
func decodeResponseCode(t *testing.T, w *httptest.ResponseRecorder) int {
	t.Helper()
	var resp Response
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json response %q: %v", w.Body.String(), err)
	}
	return resp.Code
}

// withNavicatServer 用本地 HTTP 服务替换 Navicat 下载接口地址，返回测试用路由。
func withNavicatServer(t *testing.T, body string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	old := navicatDownloadURL
	navicatDownloadURL = server.URL
	t.Cleanup(func() { navicatDownloadURL = old })
	return newRouter()
}

// assertHTMLPage 断言响应为 200 的 HTML 页面。
func assertHTMLPage(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content-type = %q", w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("body does not look like html: %q", w.Body.String())
	}
}

// assertNavicatURL 断言 Navicat 响应状态码与 data.url。
func assertNavicatURL(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, wantURL string) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != wantStatus || resp.Data.URL != wantURL {
		t.Fatalf("code=%d url=%q, want code=%d url=%q", resp.Code, resp.Data.URL, wantStatus, wantURL)
	}
}

func TestGetKeyNetsarang(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{"company": {"netsarang"}, "app": {"Xshell"}, "version": {"7"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{6}-11\d{4}-\d{6}$`).MatchString(resp.Data.Key) {
		t.Fatalf("key = %q", resp.Data.Key)
	}
}

func TestGetKeyTorchsoft(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{"company": {"torchsoft"}, "app": {"Registry Workshop"}, "version": {"1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var resp struct {
		Data struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(resp.Data.Key) {
		t.Fatalf("key = %q", resp.Data.Key)
	}
}

func TestGetKeyMobatekReturnsZipWithoutWritingFile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(filepath.Dir(exe), "Custom.mxtpro")
	_ = os.Remove(target)
	w := postForm(t, r, "/getKey", url.Values{"company": {"mobatek"}, "app": {"MobaXterm"}, "version": {"21.0"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatalf("handler wrote %s; it must stream the zip in memory", target)
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name == "Pro.key" {
			rc, _ := f.Open()
			_, _ = io.ReadAll(rc)
			_ = rc.Close()
			return
		}
	}
	t.Fatal("Pro.key not found")
}

func TestGetKeyRejectsUnknownCompany(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{"company": {"nope"}, "app": {"x"}, "version": {"1"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestGetKeyParameterErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	tests := []struct {
		name string
		form url.Values
	}{
		{"should reject missing company", url.Values{"app": {"Xshell"}, "version": {"7"}}},
		{"should reject missing app", url.Values{"company": {"netsarang"}, "version": {"7"}}},
		{"should reject missing version", url.Values{"company": {"netsarang"}, "app": {"Xshell"}}},
		{"should reject netsarang non-numeric version", url.Values{"company": {"netsarang"}, "app": {"Xshell"}, "version": {"abc"}}},
		{"should reject netsarang unknown product", url.Values{"company": {"netsarang"}, "app": {"nope"}, "version": {"7"}}},
		{"should reject mobatek non-numeric version", url.Values{"company": {"mobatek"}, "app": {"MobaXterm"}, "version": {"abc"}}},
		{"should reject mobatek negative version", url.Values{"company": {"mobatek"}, "app": {"MobaXterm"}, "version": {"-1"}}},
		{"should reject torchsoft zero count", url.Values{"company": {"torchsoft"}, "app": {"Registry Workshop"}, "version": {"0"}}},
		{"should reject torchsoft count over 500", url.Values{"company": {"torchsoft"}, "app": {"Registry Workshop"}, "version": {"501"}}},
		{"should reject torchsoft non-numeric count", url.Values{"company": {"torchsoft"}, "app": {"Registry Workshop"}, "version": {"abc"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postForm(t, r, "/getKey", tt.form)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestGetXshellUrlParameterErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	tests := []struct {
		name string
		form url.Values
	}{
		{"should reject missing app", url.Values{"version": {"7"}}},
		{"should reject missing version", url.Values{"app": {"Xshell"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postForm(t, r, "/getXshellUrl", tt.form)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestGetXshellUrlSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	old := netsarangGetInfo
	netsarangGetInfo = func(context.Context, string) (string, error) {
		return "https://example.test/xshell.exe", nil
	}
	t.Cleanup(func() { netsarangGetInfo = old })
	w := postForm(t, r, "/getXshellUrl", url.Values{"app": {"Xshell"}, "version": {"7"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != http.StatusOK || resp.Data.URL != "https://example.test/xshell.exe" {
		t.Fatalf("code=%d url=%q", resp.Code, resp.Data.URL)
	}
}

func TestGetXshellUrlUnsupportedProduct(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	old := netsarangGetInfo
	netsarangGetInfo = func(_ context.Context, app string) (string, error) {
		return "", fmt.Errorf("%w: %s", reptile.ErrUnsupportedProduct, app)
	}
	t.Cleanup(func() { netsarangGetInfo = old })
	w := postForm(t, r, "/getXshellUrl", url.Values{"app": {"nope"}, "version": {"7"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
}

func TestGetXshellUrlUpstreamFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	old := netsarangGetInfo
	netsarangGetInfo = func(context.Context, string) (string, error) {
		return "", errors.New("upstream failure")
	}
	t.Cleanup(func() { netsarangGetInfo = old })
	w := postForm(t, r, "/getXshellUrl", url.Values{"app": {"Xshell"}, "version": {"7"}})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if code := decodeResponseCode(t, w); code != http.StatusInternalServerError {
		t.Fatalf("code = %d", code)
	}
}

func TestNavicatGetSuccess(t *testing.T) {
	r := withNavicatServer(t, `{"download_link":"https://example.test/navicat.exe"}`)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/navicat", nil))
	assertNavicatURL(t, w, http.StatusOK, "https://example.test/navicat.exe")
}

func TestNavicatPostSuccess(t *testing.T) {
	r := withNavicatServer(t, `{"download_link":"https://example.test/navicat.exe"}`)
	w := postForm(t, r, "/navicat", url.Values{"location": {"1"}, "product": {"navicat_premium_cs_x64.exe"}})
	assertNavicatURL(t, w, http.StatusOK, "https://example.test/navicat.exe")
}

func TestNavicatNormalizesSchemelessLink(t *testing.T) {
	r := withNavicatServer(t, `{"download_link":"dn.navicat.com.cn/download/navicat_premium_cs_x64.exe"}`)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/navicat", nil))
	assertNavicatURL(t, w, http.StatusOK, "https://dn.navicat.com.cn/download/navicat_premium_cs_x64.exe")
}

func TestNavicatNormalizesProtocolRelativeLink(t *testing.T) {
	r := withNavicatServer(t, `{"download_link":"//dn.navicat.com.cn/download/navicat_premium_cs_x64.exe"}`)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/navicat", nil))
	assertNavicatURL(t, w, http.StatusOK, "https://dn.navicat.com.cn/download/navicat_premium_cs_x64.exe")
}

func TestNavicatUpstreamFailure(t *testing.T) {
	r := withNavicatServer(t, `not-json`)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/navicat", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if code := decodeResponseCode(t, w); code != http.StatusInternalServerError {
		t.Fatalf("code = %d", code)
	}
}

func TestNavicatMissingDownloadLink(t *testing.T) {
	r := withNavicatServer(t, `{}`)
	w := postForm(t, r, "/navicat", url.Values{"location": {"1"}, "product": {"navicat_premium_cs_x64.exe"}})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if code := decodeResponseCode(t, w); code != http.StatusInternalServerError {
		t.Fatalf("code = %d", code)
	}
}

func TestIndexPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	assertHTMLPage(t, w)
}

func TestNginxFormatPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/nginx-format", nil))
	assertHTMLPage(t, w)
}

func TestGetSvpReturnsWithoutWritingWhenClientCanceled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	old := svpGetAll
	svpGetAll = func(ctx context.Context) (string, error) { return "", ctx.Err() }
	t.Cleanup(func() { svpGetAll = old })
	r := newRouter()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/svp", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code == http.StatusInternalServerError {
		t.Fatalf("canceled client must not receive 500: body=%q", w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("unexpected body: %q", w.Body.String())
	}
}

func TestNginxFormatPost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	input, err := os.ReadFile("nginxfmt/testdata/basic.conf")
	if err != nil {
		t.Fatal(err)
	}
	w := postForm(t, r, "/nginx-format", url.Values{"code": {string(input)}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var resp struct {
		Data struct {
			Contents string `json:"contents"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(resp.Data.Contents, "\n") || strings.HasSuffix(resp.Data.Contents, "\n\n") {
		t.Fatalf("expected exactly one trailing newline, got %q", resp.Data.Contents)
	}
	if !strings.HasPrefix(resp.Data.Contents, "server {\n    listen 80;") {
		t.Fatalf("unexpected formatting: %q", resp.Data.Contents)
	}
}

// stubHTMLToPDFConvert 用桩函数替换真实转换器，返回恢复函数。
func stubHTMLToPDFConvert(t *testing.T, fn func(context.Context, string, html2pdf.Options) ([]byte, error)) {
	t.Helper()
	old := htmlToPDFConvert
	htmlToPDFConvert = fn
	t.Cleanup(func() { htmlToPDFConvert = old })
}

// newHTMLToPDFUploadRequest 构造 /html2pdf 的 multipart 上传请求。
// filename 为空且 content 为 nil 时不创建 html_file 字段，用于模拟缺少文件。
func newHTMLToPDFUploadRequest(t *testing.T, filename string, content []byte, fields map[string]string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if filename != "" || content != nil {
		fw, err := w.CreateFormFile("html_file", filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/html2pdf", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

func TestHTMLToPDFPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/html2pdf", nil))
	assertHTMLPage(t, w)
	if !strings.Contains(w.Body.String(), `action="/html2pdf"`) {
		t.Fatalf("page does not post to /html2pdf: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `name="converter"`) {
		t.Fatalf("page does not offer converter selection: %s", w.Body.String())
	}
}

func TestHTMLToPDFUploadSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	wantPDF := []byte("%PDF-1.7 fake")
	htmlContent := []byte("<html><body>你好</body></html>")
	var gotHTML string
	var gotOpts html2pdf.Options
	stubHTMLToPDFConvert(t, func(_ context.Context, html string, opts html2pdf.Options) ([]byte, error) {
		gotHTML = html
		gotOpts = opts
		return wantPDF, nil
	})
	r := newRouter()
	req := newHTMLToPDFUploadRequest(t, "demo.html", htmlContent, map[string]string{
		"page_size":     "A3",
		"orientation":   "landscape",
		"margin_top":    "10",
		"margin_bottom": "20",
		"margin_left":   "30",
		"margin_right":  "40",
		"converter":     "folio",
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("content-type = %q", got)
	}
	if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="converted_document.pdf"` {
		t.Fatalf("content-disposition = %q", got)
	}
	if !bytes.Equal(w.Body.Bytes(), wantPDF) {
		t.Fatalf("body = %q, want %q", w.Body.Bytes(), wantPDF)
	}
	if gotHTML != string(htmlContent) {
		t.Fatalf("converter html = %q", gotHTML)
	}
	wantOpts := html2pdf.Options{
		Engine:      html2pdf.EngineFolio,
		PageSize:    "A3",
		Orientation: "landscape",
		Margin:      html2pdf.Margin{Top: 10, Bottom: 20, Left: 30, Right: 40},
	}
	if gotOpts != wantOpts {
		t.Fatalf("converter opts = %+v, want %+v", gotOpts, wantOpts)
	}
}

func TestHTMLToPDFUploadDefaults(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var gotOpts html2pdf.Options
	stubHTMLToPDFConvert(t, func(_ context.Context, _ string, opts html2pdf.Options) ([]byte, error) {
		gotOpts = opts
		return []byte("%PDF-1.7"), nil
	})
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newHTMLToPDFUploadRequest(t, "DEMO.HTML", []byte("<p>hi</p>"), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if gotOpts != html2pdf.DefaultOptions() {
		t.Fatalf("opts = %+v, want defaults", gotOpts)
	}
}

func TestHTMLToPDFUploadErrors(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		content  []byte
		fields   map[string]string
		wantText string
	}{
		{"should reject missing file", "", nil, nil, "请选择要转换的 HTML 文件"},
		{"should reject non-html file", "demo.txt", []byte("hi"), nil, "文件类型无效"},
		{"should reject unknown converter", "demo.html", []byte("<p>hi</p>"), map[string]string{"converter": "weasyprint"}, "转换引擎无效"},
		{"should reject unknown page size", "demo.html", []byte("<p>hi</p>"), map[string]string{"page_size": "B5"}, "页面大小无效"},
		{"should reject unknown orientation", "demo.html", []byte("<p>hi</p>"), map[string]string{"orientation": "sideways"}, "页面方向无效"},
		{"should reject negative margin", "demo.html", []byte("<p>hi</p>"), map[string]string{"margin_top": "-1"}, "边距必须是不小于 0 的数字"},
		{"should reject invalid utf8", "demo.html", []byte{0xff, 0xfe, 0xfd}, nil, "UTF-8"},
		{"should reject empty html", "demo.html", []byte("  \n\t"), nil, "HTML 文件内容为空"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			stubHTMLToPDFConvert(t, func(context.Context, string, html2pdf.Options) ([]byte, error) {
				t.Fatal("converter must not be called")
				return nil, nil
			})
			r := newRouter()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, newHTMLToPDFUploadRequest(t, tt.filename, tt.content, tt.fields))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("content-type = %q", w.Header().Get("Content-Type"))
			}
			if !strings.Contains(w.Body.String(), tt.wantText) {
				t.Fatalf("body does not contain %q: %s", tt.wantText, w.Body.String())
			}
		})
	}
}

func TestHTMLToPDFUploadConversionFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stubHTMLToPDFConvert(t, func(context.Context, string, html2pdf.Options) ([]byte, error) {
		return nil, errors.New("render exploded")
	})
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newHTMLToPDFUploadRequest(t, "demo.html", []byte("<p>hi</p>"), nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content-type = %q", w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Body.String(), "PDF 转换过程中发生错误") {
		t.Fatalf("body = %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "render exploded") {
		t.Fatalf("internal error leaked to page: %s", w.Body.String())
	}
}

// TestHTMLToPDFUploadRealConversion 用真实默认引擎渲染验证上传链路，不访问网络。
func TestHTMLToPDFUploadRealConversion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	content := []byte("<!DOCTYPE html><html><head><title>测试</title></head><body><h1>你好</h1></body></html>")
	r.ServeHTTP(w, newHTMLToPDFUploadRequest(t, "demo.html", content, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if !bytes.HasPrefix(w.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("response is not a PDF: %q", w.Body.Bytes()[:min(w.Body.Len(), 8)])
	}
}

// stubOCRRecognize 用桩函数替换真实识别器，返回恢复函数。
func stubOCRRecognize(t *testing.T, fn func(context.Context, string, []byte) (ocr.Result, error)) {
	t.Helper()
	old := ocrRecognize
	ocrRecognize = fn
	t.Cleanup(func() { ocrRecognize = old })
}

// newOCRUploadRequest 构造 /ocr 的 multipart 上传请求。
// filename 为空且 content 为 nil 时不创建 image 字段，用于模拟缺少文件；
// fields 为额外的表单字段（如 engine），可为 nil。
func newOCRUploadRequest(t *testing.T, filename string, content []byte, fields map[string]string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if filename != "" || content != nil {
		fw, err := w.CreateFormFile("image", filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/ocr", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

// encodeTestPNG 生成指定尺寸的透明 PNG 字节，用于上传测试。
func encodeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ocrResponse 用于解析 /ocr 的 JSON 响应。
type ocrResponse struct {
	Code    int        `json:"code"`
	Message string     `json:"message"`
	Data    ocr.Result `json:"data"`
}

func TestIndexPageLinksOCR(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `href="/ocr"`) {
		t.Fatalf("index page does not link to /ocr")
	}
}

func TestOCRPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ocr", nil))
	assertHTMLPage(t, w)
	body := w.Body.String()
	if !strings.Contains(body, `id="ocr-form"`) || !strings.Contains(body, `name="image"`) {
		t.Fatalf("page is missing OCR form fields")
	}
	if !strings.Contains(body, `id="paste-button"`) || !strings.Contains(body, "Ctrl+V") {
		t.Fatalf("page is missing paste image support")
	}
}

func TestOCRUploadSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	imageData := encodeTestPNG(t, 10, 8)
	var gotData []byte
	var gotEngine string
	stubOCRRecognize(t, func(_ context.Context, engine string, data []byte) (ocr.Result, error) {
		gotEngine = engine
		gotData = data
		return ocr.Result{
			Text: "你好\nworld",
			Items: []ocr.Item{
				{Box: [4]int{1, 2, 30, 20}, Text: "你好", Score: 0.95},
				{Box: [4]int{1, 30, 30, 50}, Text: "world", Score: 0.88},
			},
			Width:  10,
			Height: 8,
		}, nil
	})
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newOCRUploadRequest(t, "demo.png", imageData, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if gotEngine != ocr.EnginePaddle {
		t.Fatalf("engine = %q, want %q", gotEngine, ocr.EnginePaddle)
	}
	if !bytes.Equal(gotData, imageData) {
		t.Fatalf("recognizer did not receive uploaded bytes")
	}
	var resp ocrResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != http.StatusOK || resp.Message != "识别成功" {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.Data.Text != "你好\nworld" || resp.Data.Width != 10 || resp.Data.Height != 8 || len(resp.Data.Items) != 2 {
		t.Fatalf("data = %+v", resp.Data)
	}
	if resp.Data.Items[0].Box != [4]int{1, 2, 30, 20} || resp.Data.Items[1].Text != "world" {
		t.Fatalf("items = %+v", resp.Data.Items)
	}
}

func TestOCRUploadEngineSelection(t *testing.T) {
	tests := []struct {
		name       string
		fields     map[string]string
		wantEngine string
		result     ocr.Result
	}{
		{
			name:       "should default to paddle when engine omitted",
			fields:     nil,
			wantEngine: ocr.EnginePaddle,
			result:     ocr.Result{Text: "text", Items: []ocr.Item{}, Width: 2, Height: 2},
		},
		{
			name:       "should pass captcha engine and return captcha text",
			fields:     map[string]string{"engine": ocr.EngineDdddocrCaptcha},
			wantEngine: ocr.EngineDdddocrCaptcha,
			result:     ocr.Result{Text: "f233g", Items: []ocr.Item{}, Width: 2, Height: 2},
		},
		{
			name:       "should pass detect engine and return boxes",
			fields:     map[string]string{"engine": ocr.EngineDdddocrDetect},
			wantEngine: ocr.EngineDdddocrDetect,
			result:     ocr.Result{Items: []ocr.Item{{Box: [4]int{0, 0, 2, 2}, Score: 0.9}}, Width: 2, Height: 2},
		},
		{
			name:       "should default to paddle when engine empty",
			fields:     map[string]string{"engine": ""},
			wantEngine: ocr.EnginePaddle,
			result:     ocr.Result{Text: "text", Items: []ocr.Item{}, Width: 2, Height: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			var gotEngine string
			stubOCRRecognize(t, func(_ context.Context, engine string, _ []byte) (ocr.Result, error) {
				gotEngine = engine
				return tt.result, nil
			})
			r := newRouter()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, newOCRUploadRequest(t, "demo.png", encodeTestPNG(t, 2, 2), tt.fields))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
			if gotEngine != tt.wantEngine {
				t.Fatalf("engine = %q, want %q", gotEngine, tt.wantEngine)
			}
			var resp ocrResponse
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Code != http.StatusOK || resp.Data.Text != tt.result.Text || len(resp.Data.Items) != len(tt.result.Items) {
				t.Fatalf("resp = %+v, want data %+v", resp, tt.result)
			}
			for i, item := range tt.result.Items {
				if resp.Data.Items[i] != item {
					t.Fatalf("item[%d] = %+v, want %+v", i, resp.Data.Items[i], item)
				}
			}
		})
	}
}

func TestOCRUploadParameterErrors(t *testing.T) {
	tests := []struct {
		name        string
		filename    string
		content     []byte
		wantMessage string
	}{
		{"should reject missing image", "", nil, "请选择要识别的图片"},
		{"should reject empty image", "empty.png", []byte{}, "图片内容为空"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			stubOCRRecognize(t, func(context.Context, string, []byte) (ocr.Result, error) {
				t.Fatal("recognizer must not be called")
				return ocr.Result{}, nil
			})
			r := newRouter()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, newOCRUploadRequest(t, tt.filename, tt.content, nil))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
			var resp Response
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Code != http.StatusBadRequest || !strings.Contains(resp.Message, tt.wantMessage) {
				t.Fatalf("resp = %+v, want message %q", resp, tt.wantMessage)
			}
		})
	}
}

func TestOCRRecognizeErrorMapping(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantMessage string
		leak        string
	}{
		{"should map invalid image to bad request", ocr.ErrInvalidImage, http.StatusBadRequest, "图片格式无效", "invalid image"},
		{"should map oversized image to bad request", ocr.ErrImageTooLarge, http.StatusBadRequest, "图片尺寸过大", "image too large"},
		{"should map empty image to bad request", ocr.ErrEmptyImage, http.StatusBadRequest, "图片内容为空", "empty image"},
		{"should map unsupported engine to bad request", fmt.Errorf("%w: unknown", ocr.ErrUnsupportedEngine), http.StatusBadRequest, "不支持的识别引擎", "unknown"},
		{"should map missing models to internal error", fmt.Errorf("%w: missing det.onnx", ocr.ErrNotReady), http.StatusInternalServerError, "OCR 模型未就绪", "missing det.onnx"},
		{"should hide internal error", errors.New("engine exploded"), http.StatusInternalServerError, "OCR 识别失败", "engine exploded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			stubOCRRecognize(t, func(context.Context, string, []byte) (ocr.Result, error) {
				return ocr.Result{}, tt.err
			})
			r := newRouter()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, newOCRUploadRequest(t, "demo.png", encodeTestPNG(t, 2, 2), nil))
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
			var resp Response
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Code != tt.wantStatus || !strings.Contains(resp.Message, tt.wantMessage) {
				t.Fatalf("resp = %+v, want message %q", resp, tt.wantMessage)
			}
			if tt.leak != "" && strings.Contains(w.Body.String(), tt.leak) {
				t.Fatalf("internal error leaked: %s", w.Body.String())
			}
		})
	}
}

func TestOCRUploadInvalidImageWithoutStub(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newOCRUploadRequest(t, "bad.png", []byte("not an image"), nil))

	// 精简版没有识别器，请求直接返回 501；完整版由识别器校验图片格式后返回 400
	wantStatus := http.StatusBadRequest
	wantMessage := "图片格式无效"
	if !ocr.Available() {
		wantStatus = http.StatusNotImplemented
		wantMessage = "当前构建不包含 OCR 功能"
	}
	if w.Code != wantStatus {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp Response
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Message, wantMessage) {
		t.Fatalf("message = %q", resp.Message)
	}
}

func TestOCRUploadTooLarge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stubOCRRecognize(t, func(context.Context, string, []byte) (ocr.Result, error) {
		t.Fatal("recognizer must not be called")
		return ocr.Result{}, nil
	})
	r := newRouter()
	content := make([]byte, maxOCRUploadBytes+1)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newOCRUploadRequest(t, "large.png", content, nil))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp Response
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Message, "20MB") {
		t.Fatalf("message = %q", resp.Message)
	}
}

func TestEnglishResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()

	t.Run("should return english getKey error when x-lang is en", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/getKey", strings.NewReader(url.Values{"company": {"netsarang"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Lang", "en")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", w.Code)
		}
		var resp Response
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(resp.Message, "Please select a product") {
			t.Fatalf("message = %q", resp.Message)
		}
	})

	t.Run("should hide internal keygen error in english", func(t *testing.T) {
		w := httptest.NewRecorder()
		form := url.Values{"company": {"netsarang"}, "app": {"nope"}, "version": {"7"}}
		req := httptest.NewRequest(http.MethodPost, "/getKey", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Lang", "en")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", w.Code)
		}
		var resp Response
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Message != "Unsupported product" {
			t.Fatalf("message = %q", resp.Message)
		}
	})

	t.Run("should return english nginx format error when x-lang is en", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/nginx-format", strings.NewReader(""))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Lang", "en")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", w.Code)
		}
		var resp Response
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(resp.Message, "Please enter the configuration code") {
			t.Fatalf("message = %q", resp.Message)
		}
	})

	t.Run("should render english html2pdf page error when form lang is en", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := newHTMLToPDFUploadRequest(t, "", nil, map[string]string{"lang": "en"})
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), "Please select an HTML file to convert") {
			t.Fatalf("body = %s", w.Body.String())
		}
	})

	t.Run("should return english ocr error when x-lang is en", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := newOCRUploadRequest(t, "", nil, nil)
		req.Header.Set("X-Lang", "en")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", w.Code)
		}
		var resp Response
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(resp.Message, "Please select an image to recognize") {
			t.Fatalf("message = %q", resp.Message)
		}
	})
}

func TestIndexPageLinksMarkdown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `href="/markdown"`) {
		t.Fatalf("index page does not link to /markdown")
	}
}

func TestMarkdownPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/markdown", nil))
	assertHTMLPage(t, w)
	body := w.Body.String()
	for _, needle := range []string{
		`id="editor"`, `id="preview"`, `id="export-html2pdf"`, `id="export-weasyprint"`,
		`id="options-panel"`, `id="share-modal"`, `data-i18n="markdown.title"`,
		`/static/js/i18n.js`, `/static/js/vendor/showdown.min.js`,
		`/static/js/vendor/html2pdf.bundle.min.js`, `/static/js/vendor/purify.min.js`,
		`/static/js/markdown.js`,
	} {
		if !strings.Contains(body, needle) {
			t.Fatalf("markdown page is missing %q", needle)
		}
	}
}

func TestMarkdownStaticAssets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	for _, path := range []string{
		"/static/js/i18n.js",
		"/static/js/markdown.js",
		"/static/css/markdown.css",
		"/static/js/vendor/showdown.min.js",
		"/static/js/vendor/html2pdf.bundle.min.js",
		"/static/js/vendor/purify.min.js",
		"/static/md/sample-zh.md",
		"/static/md/sample-en.md",
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", path, w.Code)
		}
		if w.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", path)
		}
	}
}

func TestPagesIncludeI18n(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	pages := []struct {
		path     string
		pageName string
	}{
		{"/", "index"},
		{"/nginx-format", "nginx-format"},
		{"/html2pdf", "html2pdf"},
		{"/ocr", "ocr"},
		{"/markdown", "markdown"},
	}
	for _, tt := range pages {
		t.Run(tt.pageName, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
			assertHTMLPage(t, w)
			body := w.Body.String()
			for _, needle := range []string{
				`/static/js/i18n.js`,
				`data-page="` + tt.pageName + `"`,
				`data-i18n`,
			} {
				if !strings.Contains(body, needle) {
					t.Fatalf("page %s is missing %q", tt.path, needle)
				}
			}
		})
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/html2pdf", nil))
	if !strings.Contains(w.Body.String(), `name="lang"`) {
		t.Fatalf("html2pdf page is missing lang hidden input")
	}
}

// TestIndexPageMobaCharlesFields 断言首页包含 Charles 选项与 MobaXterm 扩展字段，且前端脚本包含转义与授权类型参数。
func TestIndexPageMobaCharlesFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	assertHTMLPage(t, w)
	body := w.Body.String()
	for _, needle := range []string{
		`<option value="charles">Charles</option>`,
		`id="moba-version"`,
		`id="license-type"`,
		`id="username"`,
		`id="user-num"`,
		`data-i18n="index.licenseType"`,
		`data-i18n="index.username"`,
		`data-i18n="index.userNum"`,
	} {
		if !strings.Contains(body, needle) {
			t.Fatalf("index page is missing %q", needle)
		}
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/js/index.js", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	script := w.Body.String()
	for _, needle := range []string{"escapeHtml(data.username)", "licenseType"} {
		if !strings.Contains(script, needle) {
			t.Fatalf("index.js is missing %q", needle)
		}
	}
}

// mobaProKeyFromZip 从 /getKey 返回的 MobaXterm 授权 zip 中读取 Pro.key 条目内容。
// t 为当前测试；data 为完整 zip 字节，zip 非法或缺少条目时使测试失败。
func mobaProKeyFromZip(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != "Pro.key" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open Pro.key: %v", err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read Pro.key: %v", err)
		}
		return string(b)
	}
	t.Fatal("Pro.key entry not found")
	return ""
}

func TestGetKeyMobatekCustomOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	form := url.Values{
		"company":     {"mobatek"},
		"app":         {"MobaXterm"},
		"version":     {"21.0"},
		"licenseType": {"3"},
		"username":    {"Test"},
		"userNum":     {"5"},
	}
	w := postForm(t, r, "/getKey", form)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	const want = "0sGHtsDP0oXe4tWfrpXe7hnf4tGerh3a4tG"
	if got := mobaProKeyFromZip(t, w.Body.Bytes()); got != want {
		t.Fatalf("Pro.key = %q, want %q", got, want)
	}
}

func TestGetKeyMobatekVersionWithoutMinor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{
		"company": {"mobatek"},
		"app":     {"MobaXterm"},
		"version": {"21"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	const want = "2s2PnEDP9Qje5h3a5tme5tHe+h3a4tGerh3a"
	if got := mobaProKeyFromZip(t, w.Body.Bytes()); got != want {
		t.Fatalf("Pro.key = %q, want %q", got, want)
	}
}

func TestGetKeyMobatekInvalidOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	tests := []struct {
		name  string
		field string
		value string
	}{
		{"should reject license type 2", "licenseType", "2"},
		{"should reject non-numeric license type", "licenseType", "abc"},
		{"should reject explicit empty username", "username", ""},
		{"should reject username with digit", "username", "Test1"},
		{"should reject non-ascii username", "username", "用户"},
		{"should reject zero user count", "userNum", "0"},
		{"should reject negative user count", "userNum", "-1"},
		{"should reject non-numeric user count", "userNum", "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := url.Values{
				"company": {"mobatek"},
				"app":     {"MobaXterm"},
				"version": {"21.0"},
				tt.field:  {tt.value},
			}
			w := postForm(t, r, "/getKey", form)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestGetKeyCharles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{
		"company":  {"charles"},
		"username": {"test"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{18}$`).MatchString(resp.Data.Key) {
		t.Fatalf("key = %q", resp.Data.Key)
	}
}

func TestGetKeyCharlesMissingUsername(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	tests := []struct {
		name string
		form url.Values
	}{
		{"should reject missing username", url.Values{"company": {"charles"}}},
		{"should reject empty username", url.Values{"company": {"charles"}, "username": {""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postForm(t, r, "/getKey", tt.form)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

type fakeWebhookEnqueuer struct {
	tasks []webhook.Task
	err   error
}

func (f *fakeWebhookEnqueuer) Enqueue(task webhook.Task) error {
	if f.err != nil {
		return f.err
	}
	f.tasks = append(f.tasks, task)
	return nil
}

func (f *fakeWebhookEnqueuer) Shutdown(context.Context) error {
	return nil
}

func setupWebhookTest(t *testing.T) *fakeWebhookEnqueuer {
	t.Helper()
	content := `{"repositories":{"owner/repo":{"secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`
	return setupWebhookTestWithConfig(t, content)
}

func setupWebhookTestWithConfig(t *testing.T, content string) *fakeWebhookEnqueuer {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "webhook.json")
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	oldPath := *webhookConfigPath
	*webhookConfigPath = cfgPath
	oldTasks := webhookTasks
	fake := &fakeWebhookEnqueuer{}
	webhookTasks = fake
	// 重置包级配置快照，隔离各测试之间的已加载状态
	oldConfigs := webhookConfigs
	webhookConfigs = webhook.NewStore()
	t.Cleanup(func() {
		*webhookConfigPath = oldPath
		webhookTasks = oldTasks
		webhookConfigs = oldConfigs
	})
	return fake
}

func webhookSHA256Hex(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func webhookSHA1Hex(secret, body string) string {
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func postWebhook(r *gin.Engine, body string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestWebhookQueuesTaskOnValidPush(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	r := newRouter()
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(r, body, map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(fake.tasks) != 1 {
		t.Fatalf("tasks = %#v", fake.tasks)
	}
	task := fake.tasks[0]
	if task.Repo != "owner/repo" || task.Logfile != "repo.log" || len(task.Commands) != 1 || task.Commands[0] != "deploy.sh" {
		t.Fatalf("unexpected task: %#v", task)
	}
}

func TestWebhookAcceptsGitHubSHA256(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":        "application/json; charset=utf-8",
		"X-GitHub-Event":      "push",
		"X-Hub-Signature-256": "sha256=" + webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusOK || len(fake.tasks) != 1 {
		t.Fatalf("status = %d, tasks = %d", w.Code, len(fake.tasks))
	}
}

func TestWebhookAcceptsFormPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	body := url.Values{"payload": {`{"repository":{"full_name":"owner/repo"}}`}}.Encode()
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":     "application/x-www-form-urlencoded",
		"X-Gogs-Event":     "push",
		"X-Gogs-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusOK || len(fake.tasks) != 1 {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookAcceptsForgejo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":        "application/json",
		"X-Forgejo-Event":     "push",
		"X-Forgejo-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusOK || len(fake.tasks) != 1 {
		t.Fatalf("status = %d, tasks = %d", w.Code, len(fake.tasks))
	}
}

func TestWebhookReturnsTooManyRequestsWhenQueueFull(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	fake.err = webhook.ErrQueueFull
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookReturnsServiceUnavailableWhenQueueClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	fake.err = webhook.ErrQueueClosed
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookKeepsLastGoodConfigWhenReloadFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	r := newRouter()
	body := `{"repository":{"full_name":"owner/repo"}}`
	headers := map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	}
	if w := postWebhook(r, body, headers); w.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", w.Code, w.Body.String())
	}
	if err := os.WriteFile(*webhookConfigPath, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := postWebhook(r, body, headers); w.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(fake.tasks) != 2 {
		t.Fatalf("tasks = %d, want 2 (snapshot must survive broken config)", len(fake.tasks))
	}
}

func TestWebhookQueuesDuplicatePushTwice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	body := `{"repository":{"full_name":"owner/repo"}}`
	headers := map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	}
	for i := 0; i < 2; i++ {
		if w := postWebhook(newRouter(), body, headers); w.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
		}
	}
	if len(fake.tasks) != 2 {
		t.Fatalf("tasks = %d, want 2 (duplicate delivery is not deduplicated)", len(fake.tasks))
	}
}

func TestWebhookAcceptsExtendedProviders(t *testing.T) {
	tests := []struct {
		name      string
		repo      string
		config    string
		body      string
		headers   map[string]string
		signature bool
	}{
		{
			name:    "gitlab",
			repo:    "group/sub/repo",
			config:  `{"repositories":{"group/sub/repo":{"provider":"gitlab","secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`,
			body:    `{"project":{"path_with_namespace":"group/sub/repo"}}`,
			headers: map[string]string{"X-Gitlab-Event": "Push Hook", "X-Gitlab-Token": "s3cret"},
		},
		{
			name:    "gitee",
			repo:    "owner/repo",
			config:  `{"repositories":{"owner/repo":{"secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`,
			body:    `{"repository":{"full_name":"owner/repo"}}`,
			headers: map[string]string{"X-Gitee-Event": "Push Hook", "X-Gitee-Token": "s3cret"},
		},
		{
			name:      "bitbucket cloud",
			repo:      "workspace/repo",
			config:    `{"repositories":{"workspace/repo":{"secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`,
			body:      `{"repository":{"full_name":"workspace/repo"}}`,
			headers:   map[string]string{"X-Event-Key": "repo:push"},
			signature: true,
		},
		{
			name:      "bitbucket server",
			repo:      "PROJ/repo",
			config:    `{"repositories":{"PROJ/repo":{"secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`,
			body:      `{"repository":{"fullName":"PROJ/repo"}}`,
			headers:   map[string]string{"X-Event-Key": "repo:refs_changed"},
			signature: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			fake := setupWebhookTestWithConfig(t, tt.config)
			headers := map[string]string{"Content-Type": "application/json"}
			for k, v := range tt.headers {
				headers[k] = v
			}
			if tt.signature {
				headers["X-Hub-Signature"] = "sha256=" + webhookSHA256Hex("s3cret", tt.body)
			}
			w := postWebhook(newRouter(), tt.body, headers)
			if w.Code != http.StatusOK || len(fake.tasks) != 1 {
				t.Fatalf("status = %d, tasks = %d, body = %s", w.Code, len(fake.tasks), w.Body.String())
			}
			if fake.tasks[0].Repo != tt.repo {
				t.Fatalf("task repo = %q, want %q", fake.tasks[0].Repo, tt.repo)
			}
		})
	}
}

func TestWebhookAcceptsAzureDevOps(t *testing.T) {
	gin.SetMode(gin.TestMode)
	content := `{"repositories":{"project/repo":{"provider":"azuredevops","username":"deploy","secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`
	fake := setupWebhookTestWithConfig(t, content)
	body := `{"eventType":"git.push","resource":{"repository":{"name":"repo","project":{"name":"project"}}}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("deploy:s3cret")),
	})
	if w.Code != http.StatusOK || len(fake.tasks) != 1 {
		t.Fatalf("status = %d, tasks = %d, body = %s", w.Code, len(fake.tasks), w.Body.String())
	}
	if fake.tasks[0].Repo != "project/repo" {
		t.Fatalf("task repo = %q, want %q", fake.tasks[0].Repo, "project/repo")
	}
}

func TestWebhookAcceptsCoding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	content := `{"repositories":{"owner/repo":{"provider":"coding","secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`
	fake := setupWebhookTestWithConfig(t, content)
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":       "application/json",
		"X-Coding-Event":     "push",
		"X-Coding-Signature": "sha1=" + webhookSHA1Hex("s3cret", body),
	})
	if w.Code != http.StatusOK || len(fake.tasks) != 1 {
		t.Fatalf("status = %d, tasks = %d, body = %s", w.Code, len(fake.tasks), w.Body.String())
	}
	if fake.tasks[0].Repo != "owner/repo" {
		t.Fatalf("task repo = %q, want %q", fake.tasks[0].Repo, "owner/repo")
	}
}

func TestWebhookRejectsInvalidRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"repository":{"full_name":"owner/repo"}}`
	cases := []struct {
		name       string
		body       string
		headers    map[string]string
		wantStatus int
	}{
		{
			name:       "unsupported event",
			body:       body,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "issues", "X-Gitea-Signature": webhookSHA256Hex("s3cret", body)},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid json",
			body:       `{`,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "push", "X-Gitea-Signature": webhookSHA256Hex("s3cret", `{`)},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unsupported content type",
			body:       body,
			headers:    map[string]string{"Content-Type": "text/plain", "X-Gitea-Event": "push", "X-Gitea-Signature": webhookSHA256Hex("s3cret", body)},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unknown repository",
			body:       `{"repository":{"full_name":"other/repo"}}`,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "push"},
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "bad signature",
			body:       body,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "push", "X-Gitea-Signature": "bad"},
			wantStatus: http.StatusUnauthorized,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := setupWebhookTest(t)
			w := postWebhook(newRouter(), tc.body, tc.headers)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s", w.Code, tc.wantStatus, w.Body.String())
			}
			if len(fake.tasks) != 0 {
				t.Fatalf("task should not be queued: %#v", fake.tasks)
			}
		})
	}
}

func TestWebhookRejectsUnknownProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	w := postWebhook(newRouter(), `{}`, map[string]string{
		"Content-Type": "application/json",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(fake.tasks) != 0 {
		t.Fatalf("task should not be queued: %#v", fake.tasks)
	}
}

func TestWebhookRejectsProviderMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	content := `{"repositories":{"owner/repo":{"provider":"github","secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`
	fake := setupWebhookTestWithConfig(t, content)
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(fake.tasks) != 0 {
		t.Fatalf("task should not be queued: %#v", fake.tasks)
	}
}

func TestWebhookReturnsInternalErrorWhenConfigMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupWebhookTest(t)
	*webhookConfigPath = filepath.Join(t.TempDir(), "missing.json")
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":  "application/json",
		"X-Gitea-Event": "push",
	})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookRejectsOversizedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupWebhookTest(t)
	oldMax := webhookMaxBody
	webhookMaxBody = 8
	t.Cleanup(func() { webhookMaxBody = oldMax })
	w := postWebhook(newRouter(), `0123456789`, map[string]string{
		"Content-Type":  "application/json",
		"X-Gitea-Event": "push",
	})
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestNewHTTPServerSetsReadHeaderTimeout(t *testing.T) {
	srv := newHTTPServer(":0", http.NotFoundHandler())
	if srv.Addr != ":0" {
		t.Fatalf("Addr = %q", srv.Addr)
	}
	if srv.ReadHeaderTimeout != readHeaderTimeout {
		t.Fatalf("ReadHeaderTimeout = %s, want %s", srv.ReadHeaderTimeout, readHeaderTimeout)
	}
}
