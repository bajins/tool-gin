package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// newLangTestContext 构造带指定方法、路径、请求体与请求头的 Gin 上下文，用于测试语言解析。
// 参数 method 为 HTTP 方法；target 为请求路径（可含查询参数）；body 为请求体，可为 nil；
// headers 为附加请求头。
func newLangTestContext(method, target string, body io.Reader, headers map[string]string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(method, target, body)
	for k, v := range headers {
		c.Request.Header.Set(k, v)
	}
	return c
}

func TestRequestLang(t *testing.T) {
	form := url.Values{"lang": {"en"}}.Encode()
	tests := []struct {
		name string
		ctx  func() *gin.Context
		want string
	}{
		{
			name: "should default to chinese",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodGet, "/", nil, nil)
			},
			want: "zh",
		},
		{
			name: "should use x-lang header",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodGet, "/", nil, map[string]string{"X-Lang": "en"})
			},
			want: "en",
		},
		{
			name: "should normalize language subtag in header",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodGet, "/", nil, map[string]string{"X-Lang": "zh-CN"})
			},
			want: "zh",
		},
		{
			name: "should use query lang",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodGet, "/?lang=en", nil, nil)
			},
			want: "en",
		},
		{
			name: "should use form lang",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodPost, "/", strings.NewReader(form), map[string]string{
					"Content-Type": "application/x-www-form-urlencoded",
				})
			},
			want: "en",
		},
		{
			name: "should prefer header over query",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodGet, "/?lang=en", nil, map[string]string{"X-Lang": "zh"})
			},
			want: "zh",
		},
		{
			name: "should fall back to accept-language",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodGet, "/", nil, map[string]string{"Accept-Language": "en-US,en;q=0.9"})
			},
			want: "en",
		},
		{
			name: "should ignore unsupported language and fall back",
			ctx: func() *gin.Context {
				return newLangTestContext(http.MethodGet, "/", nil, map[string]string{
					"X-Lang":          "fr",
					"Accept-Language": "en",
				})
			},
			want: "en",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requestLang(tt.ctx()); got != tt.want {
				t.Fatalf("requestLang() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLocalize(t *testing.T) {
	zh := newLangTestContext(http.MethodGet, "/", nil, nil)
	if got := localize(zh, "中文", "English"); got != "中文" {
		t.Fatalf("localize(zh) = %q", got)
	}
	en := newLangTestContext(http.MethodGet, "/", nil, map[string]string{"X-Lang": "en"})
	if got := localize(en, "中文", "English"); got != "English" {
		t.Fatalf("localize(en) = %q", got)
	}
}
