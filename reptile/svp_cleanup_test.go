package reptile

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDecodeCfEmail(t *testing.T) {
	tests := []struct {
		name    string
		encoded string
		want    string
		wantErr bool
	}{
		{name: "should decode valid encoded email", encoded: "016063", want: "ab"},
		{name: "should fail when encoded string is shorter than key", encoded: "0", wantErr: true},
		{name: "should fail when key is not hex", encoded: "zz00", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeCfEmail(tt.encoded)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestProcessSvpLinks(t *testing.T) {
	t.Run("should replace protected link with decoded email", func(t *testing.T) {
		in := `<p><a href="#" data-cfemail="016063">contact</a></p>`
		got, err := processSvpLinks(in)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "<p>ab</p>" {
			t.Fatalf("got %q, want %q", got, "<p>ab</p>")
		}
	})
	t.Run("should keep original tag when decode fails", func(t *testing.T) {
		in := `<a href="#" data-cfemail="0">x</a>`
		got, err := processSvpLinks(in)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != in {
			t.Fatalf("got %q, want original %q", got, in)
		}
	})
}

func TestIsLatestTime(t *testing.T) {
	t.Run("should return true when no timestamp present", func(t *testing.T) {
		smTime.Delete(9001)
		if !isLatestTime(9001, "no time here") {
			t.Fatal("expected true when timestamp is absent")
		}
	})
	t.Run("should return true on first sight of a timestamp", func(t *testing.T) {
		smTime.Delete(9002)
		if !isLatestTime(9002, "最后更新时间: 2025-01-01 00:00:00") {
			t.Fatal("expected true on first sight")
		}
	})
	t.Run("should return false for the same timestamp", func(t *testing.T) {
		smTime.Delete(9003)
		const text = "最后更新时间: 2025-01-01 00:00:00"
		isLatestTime(9003, text)
		if isLatestTime(9003, text) {
			t.Fatal("expected false for unchanged timestamp")
		}
	})
	t.Run("should return true for a newer timestamp", func(t *testing.T) {
		smTime.Delete(9004)
		isLatestTime(9004, "最后更新时间: 2025-01-01 00:00:00")
		if !isLatestTime(9004, "最后更新时间: 2025-01-02 00:00:00") {
			t.Fatal("expected true for newer timestamp")
		}
	})
	t.Run("should support subscription update label", func(t *testing.T) {
		smTime.Delete(9005)
		const text = "订阅地址更新于：2026-12-29 13:33:45"
		if !isLatestTime(9005, text) {
			t.Fatal("expected true on first sight")
		}
		if isLatestTime(9005, text) {
			t.Fatal("expected false for unchanged timestamp")
		}
	})
}

func TestParseSvpHtmlExtractsSubscriptionFromCard(t *testing.T) {
	// 避免 userAgent() 首次调用访问网络
	vnVersionOnce.Do(func() {})
	vnVersion.Store("test")

	const nodes = "ss://example-node-1\nss://example-node-2"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte(nodes))))
	}))
	defer srv.Close()

	html := fmt.Sprintf(`<html><body>
<section class="tj1044-card" aria-label="免费订阅地址">
  <small>订阅地址更新于：2026-12-29 13:33:45</small>
  <div class="tj-well"><input readonly="readonly" type="text" value="%s/sub" aria-label="订阅地址" /></div>
</section>
</body></html>`, srv.URL)
	got, err := parseSvpHtml([]byte(html))
	if err != nil {
		t.Fatal(err)
	}
	if got != nodes {
		t.Fatalf("got %q, want %q", got, nodes)
	}
}

func TestExtractLinksFromSection(t *testing.T) {
	content := "## 免费V2ray节点订阅链接\nhttps://example.com/a\nhttps://example.com/b\n## 其他\nhttps://example.com/c"
	links := extractLinksFromSection(content, "免费V2ray节点订阅链接")
	want := []string{"https://example.com/a", "https://example.com/b"}
	if len(links) != len(want) {
		t.Fatalf("got %d links, want %d: %v", len(links), len(want), links)
	}
	for i := range want {
		if links[i] != want[i] {
			t.Fatalf("links[%d] = %q, want %q", i, links[i], want[i])
		}
	}
}

func TestYouneedTodayLinks(t *testing.T) {
	links := youneedTodayLinks()
	if len(links) != 5 {
		t.Fatalf("got %d links, want 5", len(links))
	}
	date := time.Now().Format("20060102")
	for _, link := range links {
		if !strings.Contains(link, date) {
			t.Fatalf("link %q does not contain today's date %s", link, date)
		}
	}
}
