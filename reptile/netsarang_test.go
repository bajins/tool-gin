package reptile

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"tool-gin/tempmail"
)

func TestWithAccountRecreatesOnInvalid(t *testing.T) {
	created := 0
	s := NewNetsarangService(tempmail.NewClient("http://127.0.0.1"))
	s.newAccount = func(context.Context) (*tempmail.Account, error) {
		created++
		return &tempmail.Account{}, nil
	}
	calls := 0
	err := s.withAccount(context.Background(), func(*tempmail.Account) error {
		calls++
		if calls == 1 {
			return &tempmail.APIError{Status: http.StatusUnauthorized}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if created != 2 || calls != 2 {
		t.Fatalf("created=%d calls=%d, want 2/2", created, calls)
	}
}

func TestNormalizeNetsarangProduct(t *testing.T) {
	if _, _, ok := normalizeNetsarangProduct("Xshell Plus"); !ok {
		t.Fatal("Xshell Plus should be supported")
	}
	if _, _, ok := normalizeNetsarangProduct("nope"); ok {
		t.Fatal("unknown product must be rejected")
	}
}

func TestGetInfoErrorIncludesProductAndStage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body></body></html>`))
	}))
	defer srv.Close()
	oldSite := netsarangSiteBaseURL
	netsarangSiteBaseURL = srv.URL
	t.Cleanup(func() { netsarangSiteBaseURL = oldSite })

	s := NewNetsarangService(nil)
	s.newAccount = func(context.Context) (*tempmail.Account, error) {
		return &tempmail.Account{}, nil
	}
	_, err := s.GetInfo(context.Background(), "Xshell")
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"netsarang xshell", "提交试用申请失败", "没有找到提交表单"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want contains %q", err, want)
		}
	}
}

func TestGetInfoUnsupportedProductReturnsSentinel(t *testing.T) {
	s := NewNetsarangService(nil)
	_, err := s.GetInfo(context.Background(), "nope")
	if !errors.Is(err, ErrUnsupportedProduct) {
		t.Fatalf("err = %v, want ErrUnsupportedProduct", err)
	}
}

const netsarangEvalFormHTML = `<html><body>
<form class="dlx-form" data-form-type="downloads.existing-user" action="%[1]s/d/r" method="post">
  <input type="hidden" name="productKey" value="" />
</form>
<form class="dlx-form" data-form-type="downloads.eval-request" action="%[1]s/d/r" method="post">
  <input type="hidden" name="downloadType" value="0" />
  <input type="hidden" name="licenseType" value="0" />
  <input type="hidden" name="productName" value="xshell" />
  <input type="hidden" name="language" value="3" />
  <input id="xshell-name" type="text" name="name" required />
  <input id="xshell-email" type="email" name="email" required />
  <input id="xshell-company" type="text" name="company" />
  <input type="checkbox" name="subscribeFlag" value="1" checked />
  <input type="checkbox" name="ignoredFlag" value="1" />
  <button type="submit">开始 30 天免费试用</button>
</form>
</body></html>`

func TestNetsarangSendMail(t *testing.T) {
	var got url.Values
	var gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zh/xshell-download":
			_, _ = fmt.Fprintf(w, netsarangEvalFormHTML, "http://"+r.Host)
		case r.Method == http.MethodPost && r.URL.Path == "/d/r":
			_ = r.ParseForm()
			got = r.PostForm
			gotContentType = r.Header.Get("Content-Type")
			_, _ = w.Write([]byte(`{"result":true,"errorCounter":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldSite, oldAPI := netsarangSiteBaseURL, netsarangDownloadAPIBaseURL
	netsarangSiteBaseURL, netsarangDownloadAPIBaseURL = srv.URL, srv.URL
	t.Cleanup(func() { netsarangSiteBaseURL, netsarangDownloadAPIBaseURL = oldSite, oldAPI })

	if err := netsarangSendMail("abc1234567@gmeenramy.com", "xshell-download"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotContentType, "application/x-www-form-urlencoded") {
		t.Fatalf("content-type = %q", gotContentType)
	}
	want := map[string]string{
		"formType":      "downloads.eval-request",
		"downloadType":  "0",
		"licenseType":   "0",
		"productName":   "xshell",
		"language":      "3",
		"email":         "abc1234567@gmeenramy.com",
		"name":          "abc1234567",
		"company":       "",
		"subscribeFlag": "1",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Fatalf("%s = %q, want %q", k, got.Get(k), v)
		}
	}
	if _, ok := got["ignoredFlag"]; ok {
		t.Fatal("未勾选的复选框不应提交")
	}
}

func TestNetsarangSendMailErrors(t *testing.T) {
	tests := []struct {
		name     string
		page     string
		response string
		wantErr  string
	}{
		{"missing form", `<html><body></body></html>`, `{}`, "没有找到提交表单"},
		{"missing action", `<form data-form-type="downloads.eval-request"></form>`, `{}`, "没有找到请求地址"},
		{"result false", netsarangEvalFormHTML, `{"result":false,"errorCounter":0}`, "邮箱发送失败！"},
		{"error counter", netsarangEvalFormHTML, `{"result":true,"errorCounter":1}`, "邮箱发送失败！"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					if strings.Contains(tt.page, "%[1]s") {
						_, _ = fmt.Fprintf(w, tt.page, "http://"+r.Host)
					} else {
						_, _ = w.Write([]byte(tt.page))
					}
					return
				}
				_, _ = w.Write([]byte(tt.response))
			}))
			defer srv.Close()
			oldSite := netsarangSiteBaseURL
			netsarangSiteBaseURL = srv.URL
			t.Cleanup(func() { netsarangSiteBaseURL = oldSite })

			err := netsarangSendMail("a@b.test", "xshell-download")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestResolveNetsarangDownloadURL(t *testing.T) {
	const token = "bKL%2BxaqJJDWKQ%2FkcefYs7aQsSwdJ%2FsE%3D"
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{"result":true,"downlink":"https://cdn.netsarang.net/ace70829/Xshell-8.0.0123.exe","errorCounter":0}`))
	}))
	defer srv.Close()
	oldAPI := netsarangDownloadAPIBaseURL
	netsarangDownloadAPIBaseURL = srv.URL
	t.Cleanup(func() { netsarangDownloadAPIBaseURL = oldAPI })

	text := "请点击以下链接开始下载：\n\nhttps://www.xshell.com/zh/downloading/?token=" + token + "\n\n此链接将于 January 28, 2027 到期"
	got, err := resolveNetsarangDownloadURL(text)
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://cdn.netsarang.net/ace70829/Xshell-8.0.0123r.exe"; got != want {
		t.Fatalf("url = %q, want %q", got, want)
	}
	if want := "/d/d/" + token; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
}

func TestResolveNetsarangDownloadURLErrors(t *testing.T) {
	if _, err := resolveNetsarangDownloadURL("no link here"); err == nil || !strings.Contains(err.Error(), "获取token链接为空") {
		t.Fatalf("err = %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result":false,"errorCounter":0}`))
	}))
	defer srv.Close()
	oldAPI := netsarangDownloadAPIBaseURL
	netsarangDownloadAPIBaseURL = srv.URL
	t.Cleanup(func() { netsarangDownloadAPIBaseURL = oldAPI })
	if _, err := resolveNetsarangDownloadURL("https://www.xshell.com/zh/downloading/?token=abc"); err == nil || !strings.Contains(err.Error(), "没有获取到url") {
		t.Fatalf("err = %v", err)
	}
}
