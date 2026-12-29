package keygen

import (
	"testing"
	"time"
)

func TestNetsarangKeyGolden(t *testing.T) {
	got, err := netsarangKey("Xshell", 6, time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), 123)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "240102-111123-999321" {
		t.Fatalf("got %q, want %q", got, "240102-111123-999321")
	}
}

func TestNetsarangKeyRejectsUnknownProduct(t *testing.T) {
	if _, err := NetsarangKey("Nope", 6); err == nil {
		t.Fatal("expected error for unknown product")
	}
}

func TestNetsarangKeyRejectsDateBeforePublish(t *testing.T) {
	_, err := netsarangKey("Xshell", 6, time.Date(2018, 1, 1, 0, 0, 0, 0, time.UTC), 1)
	if err == nil {
		t.Fatal("expected error for issue date before publish date")
	}
}

func TestNormalizeNetsarangProduct(t *testing.T) {
	cases := map[string]string{
		"xshell":      "Xshell",
		"xshellplus":  "Xshell Plus",
		"xshell plus": "Xshell Plus",
		"powersuite":  "Xmanager",
		"Xftp":        "Xftp",
	}
	for in, want := range cases {
		got, ok := NormalizeNetsarangProduct(in)
		if !ok || got != want {
			t.Fatalf("NormalizeNetsarangProduct(%q) = %q,%v; want %q,true", in, got, ok, want)
		}
	}
	if _, ok := NormalizeNetsarangProduct("unknown"); ok {
		t.Fatal("expected unknown product to be rejected")
	}
}
