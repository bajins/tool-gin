package keygen

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
)

func TestMobaLicenseGolden(t *testing.T) {
	if got := mobaLicense(21, 0); got != "1#woytu|210#1#213060#0#0#0#" {
		t.Fatalf("got %q", got)
	}
}

func TestMobaXtermLicenseZip(t *testing.T) {
	data, err := MobaXtermLicense(21, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != "Pro.key" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry: %v", err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read entry: %v", err)
		}
		const want = "2s2PnEDP9Qje5h3a5tme5tHe+h3a4tGerh3a"
		if string(b) != want {
			t.Fatalf("Pro.key = %q, want %q", string(b), want)
		}
		return
	}
	t.Fatal("Pro.key entry not found")
}

func TestMobaXtermLicenseRejectsNegativeVersion(t *testing.T) {
	for _, v := range [][2]int{{-1, 0}, {21, -1}} {
		if _, err := MobaXtermLicense(v[0], v[1]); err == nil {
			t.Fatalf("expected error for version %d.%d", v[0], v[1])
		}
	}
}

func TestVariantBase64RoundTrip(t *testing.T) {
	for _, in := range [][]byte{[]byte("a"), []byte("ab"), []byte("abc"), []byte("hello world")} {
		enc := variantBase64Encode(in)
		got, err := variantBase64Decode(enc)
		if err != nil {
			t.Fatalf("decode %q: %v", enc, err)
		}
		if !bytes.Equal(got, in) {
			t.Fatalf("round trip %q -> %q", in, got)
		}
	}
}
