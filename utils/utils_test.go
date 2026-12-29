package utils

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHttpRequestEscapesGetParams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("q"); got != "a b&c" {
			t.Fatalf("q = %q", got)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	body, err := HttpReadBodyString(http.MethodGet, srv.URL, "", map[string]string{"q": "a b&c"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body != "ok" {
		t.Fatalf("body = %q", body)
	}
}

func TestIsStringEmpty(t *testing.T) {
	if !IsStringEmpty(" ") || IsStringEmpty("x") {
		t.Fatal("IsStringEmpty failed")
	}
}
