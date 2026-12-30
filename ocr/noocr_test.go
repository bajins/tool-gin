//go:build noocr

package ocr

import (
	"context"
	"errors"
	"testing"
)

func TestAvailableFalseWhenNoOCR(t *testing.T) {
	if Available() {
		t.Fatal("Available() = true, want false")
	}
}

func TestRecognizeReturnsUnsupportedWhenNoOCR(t *testing.T) {
	_, err := Recognize(context.Background(), EnginePaddle, []byte{1})
	if !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("Recognize error = %v, want ErrUnsupportedPlatform", err)
	}
}

func TestEnsureAssetsNoopWhenNoOCR(t *testing.T) {
	if err := EnsureAssets(context.Background()); err != nil {
		t.Fatalf("EnsureAssets error = %v, want nil", err)
	}
}
