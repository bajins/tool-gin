package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"net/http"
	"testing"
	"time"
)

func macHex(newHash func() hash.Hash, secret, body string) string {
	mac := hmac.New(newHash, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignatureCoreProviders(t *testing.T) {
	const secret = "s3cret"
	body := []byte(`{"repository":{"full_name":"owner/repo"}}`)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cfg := RepositoryConfig{Secret: secret}
	sha256Hex := macHex(sha256.New, secret, string(body))
	sha1Hex := macHex(sha1.New, secret, string(body))
	cases := []struct {
		name     string
		provider Provider
		header   http.Header
		want     bool
	}{
		{"github sha256", ProviderGitHub, http.Header{"X-Hub-Signature-256": {"sha256=" + sha256Hex}}, true},
		{"github sha1 fallback", ProviderGitHub, http.Header{"X-Hub-Signature": {"sha1=" + sha1Hex}}, true},
		{"github sha256 precedence", ProviderGitHub, http.Header{"X-Hub-Signature-256": {"sha256=bad"}, "X-Hub-Signature": {"sha1=" + sha1Hex}}, false},
		{"gitea", ProviderGitea, http.Header{"X-Gitea-Signature": {sha256Hex}}, true},
		{"gogs", ProviderGogs, http.Header{"X-Gogs-Signature": {sha256Hex}}, true},
		{"forgejo own", ProviderForgejo, http.Header{"X-Forgejo-Signature": {sha256Hex}}, true},
		{"forgejo gitea fallback", ProviderForgejo, http.Header{"X-Gitea-Signature": {sha256Hex}}, true},
		{"forgejo own invalid no fallback", ProviderForgejo, http.Header{"X-Forgejo-Signature": {"bad"}, "X-Gitea-Signature": {sha256Hex}}, false},
		{"cross platform header", ProviderGitHub, http.Header{"X-Hub-Signature": {"sha256=" + sha256Hex}}, false},
		{"missing", ProviderGitea, http.Header{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.provider, tc.header, body, cfg, now); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
