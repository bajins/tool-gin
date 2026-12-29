package keygen

import (
	"encoding/hex"
	"math/big"
	"testing"
)

func TestRegistryWorkshopCodeGolden(t *testing.T) {
	got, err := registryWorkshopCode("woytu", 10, [4]byte{1, 2, 3, 4})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	const want = "01db977cf7be3399796cea77b6326eb1ea94065af5a45b109125b2276218b190de769b8f9374fd29f4333ca96b1afde129595137132a2a4bd2e41808824ed399"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRegistryWorkshopCodePayload(t *testing.T) {
	code, err := registryWorkshopCode("woytu", 10, [4]byte{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hex.DecodeString(code)
	if err != nil {
		t.Fatal(err)
	}
	c := new(big.Int).SetBytes(raw)
	m := new(big.Int).Exp(c, registryE, registryN)
	k := (registryN.BitLen() + 7) / 8
	padded := m.FillBytes(make([]byte, k))
	if padded[0] != 0 || padded[1] != 1 {
		t.Fatalf("bad PKCS#1 prefix: %x", padded[:2])
	}
	sep := -1
	for i := 2; i < len(padded); i++ {
		if padded[i] == 0 {
			sep = i
			break
		}
		if padded[i] != 0xff {
			t.Fatalf("bad padding at %d", i)
		}
	}
	if sep < 0 {
		t.Fatal("padding separator not found")
	}
	msg := padded[sep+1:]
	want := "woytu\n10\n" + string([]byte{1, 2, 3, 4})
	if string(msg) != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
}

func TestRegistryWorkshopCodeBounds(t *testing.T) {
	for _, count := range []int{0, 501} {
		if _, err := RegistryWorkshopCode(count); err == nil {
			t.Fatalf("expected error for count %d", count)
		}
	}
	if _, err := RegistryWorkshopCode(1); err != nil {
		t.Fatalf("count 1 should be valid: %v", err)
	}
}
