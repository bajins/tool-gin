package keygen

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestMobaLicenseGolden(t *testing.T) {
	opts := MobaLicenseOptions{
		Type:     MobaLicenseProfessional,
		UserName: "woytu",
		Count:    1,
		Major:    21,
		Minor:    0,
	}
	if got := mobaLicense(opts); got != "1#woytu|210#1#213060#0#0#0#" {
		t.Fatalf("got %q", got)
	}
}

// mobaProKeyFromZip 从 MobaXterm 授权 zip 字节中读取 Pro.key 条目内容。
// data 为完整 zip 字节；找不到条目或 zip 非法时使测试失败。
func mobaProKeyFromZip(t *testing.T, data []byte) string {
	t.Helper()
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
		return string(b)
	}
	t.Fatal("Pro.key entry not found")
	return ""
}

func TestMobaXtermLicenseZip(t *testing.T) {
	data, err := MobaXtermLicense(21, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	const want = "2s2PnEDP9Qje5h3a5tme5tHe+h3a4tGerh3a"
	if got := mobaProKeyFromZip(t, data); got != want {
		t.Fatalf("Pro.key = %q, want %q", got, want)
	}
}

func TestMobaXtermLicenseCustomGolden(t *testing.T) {
	tests := []struct {
		name string
		opts MobaLicenseOptions
		want string
	}{
		{
			name: "professional defaultUser",
			opts: MobaLicenseOptions{Type: MobaLicenseProfessional, UserName: "defaultUser", Count: 1, Major: 21, Minor: 0},
			want: "2sGLt4SK9QCPdsTL6Qje5h3a5tme5tHe+h3a4tGerh3a",
		},
		{
			name: "educational Test count 5",
			opts: MobaLicenseOptions{Type: MobaLicenseEducational, UserName: "Test", Count: 5, Major: 21, Minor: 0},
			want: "0sGHtsDP0oXe4tWfrpXe7hnf4tGerh3a4tG",
		},
		{
			name: "personal Student count 10 version 20.2",
			opts: MobaLicenseOptions{Type: MobaLicensePersonal, UserName: "Student", Count: 10, Major: 20, Minor: 2},
			want: "zs2G80DLtYCP0oHe6tWe4tme4tne+p3a4tGerh3a",
		},
		{
			name: "professional abc count 100 version 12.4",
			opts: MobaLicenseOptions{Type: MobaLicenseProfessional, UserName: "abc", Count: 100, Major: 12, Minor: 4},
			want: "2sWKqsCN5pHfrlHe4tWe6tHf+x3a4tGerh3a",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := MobaXtermLicenseWithOptions(tt.opts)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := mobaProKeyFromZip(t, data); got != tt.want {
				t.Fatalf("Pro.key = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMobaXtermLicenseRejectsInvalidOptions(t *testing.T) {
	valid := MobaLicenseOptions{Type: MobaLicenseProfessional, UserName: "Test", Count: 1, Major: 21, Minor: 0}
	tests := []struct {
		name    string
		mutate  func(*MobaLicenseOptions)
		wantErr error
	}{
		{name: "type 2", mutate: func(o *MobaLicenseOptions) { o.Type = 2 }, wantErr: ErrInvalidMobaLicenseType},
		{name: "empty username", mutate: func(o *MobaLicenseOptions) { o.UserName = "" }, wantErr: ErrInvalidMobaUserName},
		{name: "username with digit", mutate: func(o *MobaLicenseOptions) { o.UserName = "Test1" }, wantErr: ErrInvalidMobaUserName},
		{name: "username non-ascii", mutate: func(o *MobaLicenseOptions) { o.UserName = "用户" }, wantErr: ErrInvalidMobaUserName},
		{name: "username with space", mutate: func(o *MobaLicenseOptions) { o.UserName = "a b" }, wantErr: ErrInvalidMobaUserName},
		{name: "count 0", mutate: func(o *MobaLicenseOptions) { o.Count = 0 }, wantErr: ErrInvalidMobaUserCount},
		{name: "count -1", mutate: func(o *MobaLicenseOptions) { o.Count = -1 }, wantErr: ErrInvalidMobaUserCount},
		{name: "major -1", mutate: func(o *MobaLicenseOptions) { o.Major = -1 }, wantErr: ErrInvalidMobaVersion},
		{name: "minor -1", mutate: func(o *MobaLicenseOptions) { o.Minor = -1 }, wantErr: ErrInvalidMobaVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := valid
			tt.mutate(&opts)
			_, err := MobaXtermLicenseWithOptions(opts)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want errors.Is %v", err, tt.wantErr)
			}
		})
	}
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
