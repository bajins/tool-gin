package reptile

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"tool-gin/mailtm"
)

func TestWithAccountRecreatesOnInvalid(t *testing.T) {
	created := 0
	s := NewNetsarangService(mailtm.NewClient("http://127.0.0.1"))
	s.newAccount = func(context.Context) (*mailtm.Account, error) {
		created++
		return &mailtm.Account{}, nil
	}
	calls := 0
	err := s.withAccount(context.Background(), func(*mailtm.Account) error {
		calls++
		if calls == 1 {
			return &mailtm.APIError{Status: http.StatusUnauthorized}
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

func TestGetInfoUnsupportedProductReturnsSentinel(t *testing.T) {
	s := NewNetsarangService(nil)
	_, err := s.GetInfo(context.Background(), "nope")
	if !errors.Is(err, ErrUnsupportedProduct) {
		t.Fatalf("err = %v, want ErrUnsupportedProduct", err)
	}
}
