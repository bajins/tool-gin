package keygen

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestCharlesKeyGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/charles_golden.json")
	if err != nil {
		t.Fatalf("read golden samples: %v", err)
	}
	var cases []struct {
		Name   string `json:"name"`
		Suffix int    `json:"suffix"`
		Key    string `json:"key"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("parse golden samples: %v", err)
	}
	for _, tc := range cases {
		if got := charlesKey(tc.Name, tc.Suffix); got != tc.Key {
			t.Errorf("charlesKey(%q, %d) = %q, want %q", tc.Name, tc.Suffix, got, tc.Key)
		}
	}
}

// 源 JS 按 UTF-16 码元遍历字符，非 BMP 字符（emoji）的 4 字节分支实际不可达，
// 其行为与标准 UTF-8 不一致；Go 直接按标准 UTF-8 编码，与 Charles 客户端 Java 侧一致。
func TestCharlesKeyNonBMPUsesStandardUTF8(t *testing.T) {
	cases := []struct {
		name   string
		suffix int
		want   string
	}{
		{"😀", 500, "67e81cd4f3583bc9c9"},
		{"a😀b", 777, "2d34a8eea584065e80"},
	}
	for _, tc := range cases {
		if got := charlesKey(tc.name, tc.suffix); got != tc.want {
			t.Errorf("charlesKey(%q, %d) = %q, want %q", tc.name, tc.suffix, got, tc.want)
		}
	}
}

func TestCharlesCalcPrefix(t *testing.T) {
	if got := charlesCalcPrefix("test"); got != 2009299296 {
		t.Errorf("charlesCalcPrefix(%q) = %d, want 2009299296", "test", got)
	}
	if got := int32(charlesCalcPrefix("用户")); got != -1653116302 {
		t.Errorf("int32(charlesCalcPrefix(%q)) = %d, want -1653116302", "用户", got)
	}
}

func TestCharlesRC5RoundTrip(t *testing.T) {
	c := newCharlesRC5(charlesRC5KeyKey)
	for _, v := range []uint64{0, 1, 0xffffffffffffffff, 0x0123456789abcdef} {
		if got := c.decrypt(c.encrypt(v)); got != v {
			t.Errorf("decrypt(encrypt(%#016x)) = %#016x", v, got)
		}
	}
}

func TestCharlesKeyFormat(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{18}$`)
	key, err := CharlesKey("test")
	if err != nil {
		t.Fatalf("CharlesKey error: %v", err)
	}
	if !pattern.MatchString(key) {
		t.Errorf("CharlesKey(%q) = %q, want 18 lowercase hex characters", "test", key)
	}
}
