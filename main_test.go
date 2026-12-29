package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"tool-gin/reptile"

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
