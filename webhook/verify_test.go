package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"net/http"
	"testing"
)

func macHex(newHash func() hash.Hash, secret, body string) string {
	mac := hmac.New(newHash, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyEvent(t *testing.T) {
	cases := []struct {
		name   string
		header http.Header
		want   bool
	}{
		{"gitea push", http.Header{"X-Gitea-Event": {"push"}}, true},
		{"gogs push", http.Header{"X-Gogs-Event": {"push"}}, true},
		{"github push", http.Header{"X-GitHub-Event": {"push"}}, true},
		{"gitea issues", http.Header{"X-Gitea-Event": {"issues"}}, false},
		{"gitea wins over github", http.Header{"X-Gitea-Event": {"issues"}, "X-GitHub-Event": {"push"}}, false},
		{"missing headers", http.Header{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifyEvent(tc.header, "push"); got != tc.want {
				t.Fatalf("VerifyEvent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestVerifySignature(t *testing.T) {
	const secret = "s3cret"
	const body = `{"ref":"refs/heads/master"}`
	sha256Hex := macHex(sha256.New, secret, body)
	sha1Hex := macHex(sha1.New, secret, body)
	cases := []struct {
		name   string
		header http.Header
		want   bool
	}{
		{"github sha256", http.Header{"X-Hub-Signature-256": {"sha256=" + sha256Hex}}, true},
		{"github sha1 fallback", http.Header{"X-Hub-Signature": {"sha1=" + sha1Hex}}, true},
		{"github wrong signature", http.Header{"X-Hub-Signature-256": {"sha256=" + macHex(sha256.New, "other", body)}}, false},
		{"github sha256 takes precedence", http.Header{"X-Hub-Signature-256": {"sha256=bad"}, "X-Hub-Signature": {"sha1=" + sha1Hex}}, false},
		{"github prefix mismatch", http.Header{"X-Hub-Signature-256": {"sha1=" + sha1Hex}}, false},
		{"github malformed no equals", http.Header{"X-Hub-Signature": {sha1Hex}}, false},
		{"gitea", http.Header{"X-Gitea-Signature": {sha256Hex}}, true},
		{"gogs", http.Header{"X-Gogs-Signature": {sha256Hex}}, true},
		{"gitea wrong secret", http.Header{"X-Gitea-Signature": {macHex(sha256.New, "other", body)}}, false},
		{"no headers", http.Header{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.header, []byte(body), secret); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
