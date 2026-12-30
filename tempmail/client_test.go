package tempmail

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/email/new" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"email":"abc1234567@gmeenramy.com","token":"tok"}`))
	}))
	defer srv.Close()
	acc, err := NewClient(srv.URL).NewAccount(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acc.Address() != "abc1234567@gmeenramy.com" {
		t.Fatalf("address = %q", acc.Address())
	}
}

func TestNewAccountRejectsEmptyEmail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	if _, err := NewClient(srv.URL).NewAccount(context.Background()); err == nil {
		t.Fatal("expected error for empty email")
	}
}

func TestWaitMessage(t *testing.T) {
	var listCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/email/a@example.test/messages" {
			http.NotFound(w, r)
			return
		}
		listCalls++
		if listCalls < 2 {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":"m1","body_text":"hello"}]`))
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), address: "a@example.test"}
	acc.client.pollInterval = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	msg, err := acc.WaitMessage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Text != "hello" {
		t.Fatalf("text = %q", msg.Text)
	}
}

func TestWaitMessageSkipsExistingMessages(t *testing.T) {
	var listCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		listCalls++
		if listCalls == 1 {
			_, _ = w.Write([]byte(`[{"id":"old","body_text":"old"}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":"new","body_text":"new"},{"id":"old","body_text":"old"}]`))
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), address: "a@example.test"}
	acc.client.pollInterval = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	msg, err := acc.WaitMessage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if msg.ID != "new" || msg.Text != "new" {
		t.Fatalf("msg = %+v", msg)
	}
}

func TestWaitMessageTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), address: "a@example.test"}
	acc.client.pollInterval = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := acc.WaitMessage(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestWaitMessageTimeoutIncludesLastPollError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), address: "a@example.test"}
	acc.client.pollInterval = 5 * time.Millisecond
	// 超时需覆盖至少两次轮询，避免并行测试负载下只完成首次请求而丢失最后一次轮询错误
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := acc.WaitMessage(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if !strings.Contains(err.Error(), "unexpected status 429") {
		t.Fatalf("err = %v, want last poll error", err)
	}
}

func TestIsAccountInvalid(t *testing.T) {
	if !IsAccountInvalid(&APIError{Status: http.StatusUnauthorized}) {
		t.Fatal("401 must be invalid")
	}
	if !IsAccountInvalid(&APIError{Status: http.StatusNotFound}) {
		t.Fatal("404 must be invalid")
	}
	if IsAccountInvalid(&APIError{Status: http.StatusInternalServerError}) {
		t.Fatal("500 must not be invalid")
	}
	if IsAccountInvalid(errors.New("x")) {
		t.Fatal("plain error must not be invalid")
	}
}
