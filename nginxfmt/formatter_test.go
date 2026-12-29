package nginxfmt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatGolden(t *testing.T) {
	entries, err := filepath.Glob("testdata/*.conf")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no golden inputs found")
	}
	for _, in := range entries {
		name := strings.TrimSuffix(filepath.Base(in), ".conf")
		t.Run(name, func(t *testing.T) {
			input, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", name+".expected"))
			if err != nil {
				t.Fatal(err)
			}
			if got := Format(string(input)); got != string(want) {
				t.Fatalf("output mismatch\n--- got ---\n%q\n--- want ---\n%q", got, string(want))
			}
		})
	}
}

func TestFormatEmpty(t *testing.T) {
	if got := Format(""); got != "\n" {
		t.Fatalf("Format(\"\") = %q, want %q", got, "\n")
	}
}
