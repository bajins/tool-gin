package mailtm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/domains":
			_, _ = w.Write([]byte(`{"hydra:member":[{"domain":"example.test"}]}`))
		case r.URL.Path == "/accounts" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"token":"tok","id":"acc1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	c.pollInterval = 5 * time.Millisecond
	acc, err := c.NewAccount(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(acc.Address(), "@example.test") {
		t.Fatalf("address = %q", acc.Address())
	}
}

func TestWaitMessage(t *testing.T) {
	var listCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/messages":
			listCalls++
			if listCalls < 2 {
				_, _ = w.Write([]byte(`{"hydra:member":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"hydra:member":[{"id":"m1"}]}`))
		case r.URL.Path == "/messages/m1":
			_, _ = w.Write([]byte(`{"id":"m1","text":"hello"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), bearer: "t"}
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

func TestWaitMessageTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hydra:member":[]}`))
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), bearer: "t"}
	acc.client.pollInterval = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := acc.WaitMessage(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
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
