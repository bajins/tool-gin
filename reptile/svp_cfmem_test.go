package reptile

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseCfmemPage(t *testing.T) {
	fixture, err := os.ReadFile("testdata/cfmem.html")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("should extract v2ray link from third choice", func(t *testing.T) {
		subURL, expired, err := parseCfmemPage(fixture, time.UnixMilli(1798588822646-1))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if expired {
			t.Fatal("expected page not expired")
		}
		if subURL != "https://nodebuf.com/node-sub/test/v2ray" {
			t.Fatalf("subURL = %q", subURL)
		}
	})
	t.Run("should mark page expired when now reaches data-expires", func(t *testing.T) {
		subURL, expired, err := parseCfmemPage(fixture, time.UnixMilli(1798588822646))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !expired || subURL != "" {
			t.Fatalf("got expired=%v subURL=%q, want expired=true subURL=\"\"", expired, subURL)
		}
	})
	t.Run("should treat missing data-expires as not expired", func(t *testing.T) {
		html := `<section id="subscriptions"><div id="choices"><div class="formats"><div></div><div></div><div><div><a href="https://example.com/v2ray">下载</a></div></div></div></div></section>`
		subURL, expired, err := parseCfmemPage([]byte(html), time.Now())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if expired || subURL != "https://example.com/v2ray" {
			t.Fatalf("got expired=%v subURL=%q", expired, subURL)
		}
	})
	t.Run("should treat invalid data-expires as not expired", func(t *testing.T) {
		html := `<section id="subscriptions" data-expires="bad"><div id="choices"><div class="formats"><div></div><div></div><div><div><a href="https://example.com/v2ray">下载</a></div></div></div></div></section>`
		subURL, expired, err := parseCfmemPage([]byte(html), time.Now())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if expired || subURL != "https://example.com/v2ray" {
			t.Fatalf("got expired=%v subURL=%q", expired, subURL)
		}
	})
	t.Run("should fail when v2ray link is missing", func(t *testing.T) {
		_, _, err := parseCfmemPage([]byte(`<section id="subscriptions"></section>`), time.Now())
		if err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestParseSubscriptionContent(t *testing.T) {
	const plain = "hysteria2://a\nvmess://b"
	const urlSafePlain = "vmess://a#🇫🇷_FR\nss://b"
	urlSafeEncoded := base64.URLEncoding.EncodeToString([]byte(urlSafePlain))
	if !strings.ContainsAny(urlSafeEncoded, "-_") {
		t.Fatalf("test sample %q has no url-safe chars", urlSafeEncoded)
	}
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "should return plain text containing scheme links", body: plain + "\n", want: plain},
		{name: "should decode standard base64 subscription", body: base64.StdEncoding.EncodeToString([]byte(plain)), want: plain},
		{name: "should decode url-safe base64 subscription", body: urlSafeEncoded, want: urlSafePlain},
		{name: "should return empty when content is not a subscription", body: "not base64 !!!", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseSubscriptionContent([]byte(tt.body)); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFetchSvpCfmem(t *testing.T) {
	const plain = "hysteria2://a\nvmess://b"
	const urlSafePlain = "vmess://a#🇫🇷_FR\nss://b"
	urlSafeEncoded := base64.URLEncoding.EncodeToString([]byte(urlSafePlain))

	t.Run("should return plaintext subscription content", func(t *testing.T) {
		var hits atomic.Int32
		pageURL := newCfmemTestServer(t, plain, http.StatusOK, false, &hits)
		got, err := fetchSvpCfmem(context.Background(), pageURL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != plain {
			t.Fatalf("got %q, want %q", got, plain)
		}
		if hits.Load() != 1 {
			t.Fatalf("subscription hits = %d, want 1", hits.Load())
		}
	})
	t.Run("should decode standard base64 subscription content", func(t *testing.T) {
		var hits atomic.Int32
		body := base64.StdEncoding.EncodeToString([]byte(plain))
		pageURL := newCfmemTestServer(t, body, http.StatusOK, false, &hits)
		got, err := fetchSvpCfmem(context.Background(), pageURL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != plain {
			t.Fatalf("got %q, want %q", got, plain)
		}
	})
	t.Run("should decode url-safe base64 subscription content", func(t *testing.T) {
		var hits atomic.Int32
		pageURL := newCfmemTestServer(t, urlSafeEncoded, http.StatusOK, false, &hits)
		got, err := fetchSvpCfmem(context.Background(), pageURL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != urlSafePlain {
			t.Fatalf("got %q, want %q", got, urlSafePlain)
		}
	})
	t.Run("should skip subscription request when page expired", func(t *testing.T) {
		var hits atomic.Int32
		pageURL := newCfmemTestServer(t, plain, http.StatusOK, true, &hits)
		got, err := fetchSvpCfmem(context.Background(), pageURL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if hits.Load() != 0 {
			t.Fatalf("subscription hits = %d, want 0", hits.Load())
		}
	})
	t.Run("should fail when subscription response is error", func(t *testing.T) {
		var hits atomic.Int32
		pageURL := newCfmemTestServer(t, "boom", http.StatusInternalServerError, false, &hits)
		if _, err := fetchSvpCfmem(context.Background(), pageURL); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("should fail when v2ray link is missing", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `<section id="subscriptions"></section>`)
		}))
		t.Cleanup(srv.Close)
		if _, err := fetchSvpCfmem(context.Background(), srv.URL); err == nil {
			t.Fatal("expected error")
		}
	})
}

// newCfmemTestServer 启动模拟 cfmem 页面与订阅地址的测试服务器，返回页面地址。
//
// subBody 与 subStatus 为订阅地址的响应内容与状态码；
// expired 控制页面 data-expires 是否已过期；hits 记录订阅地址被请求的次数。
func newCfmemTestServer(t *testing.T, subBody string, subStatus int, expired bool, hits *atomic.Int32) string {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/free-subscription", func(w http.ResponseWriter, r *http.Request) {
		expires := time.Now().Add(time.Hour).UnixMilli()
		if expired {
			expires = time.Now().Add(-time.Hour).UnixMilli()
		}
		fmt.Fprintf(w, `<section id="subscriptions" data-expires="%d"><div id="choices"><div class="formats"><div></div><div></div><div><div><a href="%s/v2ray">下载</a></div></div></div></div></section>`, expires, srv.URL)
	})
	mux.HandleFunc("/v2ray", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(subStatus)
		fmt.Fprint(w, subBody)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/free-subscription"
}
