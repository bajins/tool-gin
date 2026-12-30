package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"net/http"
	"net/url"
	"strconv"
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
		{"github wrong secret", ProviderGitHub, http.Header{"X-Hub-Signature-256": {"sha256=" + macHex(sha256.New, "other", string(body))}}, false},
		{"github sha256 header with sha1 prefix", ProviderGitHub, http.Header{"X-Hub-Signature-256": {"sha1=" + sha256Hex}}, false},
		{"github signature without equals", ProviderGitHub, http.Header{"X-Hub-Signature": {sha1Hex}}, false},
		{"gitea", ProviderGitea, http.Header{"X-Gitea-Signature": {sha256Hex}}, true},
		{"gitea wrong secret", ProviderGitea, http.Header{"X-Gitea-Signature": {macHex(sha256.New, "other", string(body))}}, false},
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

func TestVerifySignatureAzureDevOpsCoding(t *testing.T) {
	const secret = "s3cret"
	body := []byte(`{"eventType":"git.push"}`)
	now := time.Now()
	basic := func(user, pass string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}
	cases := []struct {
		name     string
		provider Provider
		header   http.Header
		cfg      RepositoryConfig
		want     bool
	}{
		{"azure devops password only", ProviderAzureDevOps, http.Header{"Authorization": {basic("anyone", secret)}}, RepositoryConfig{Secret: secret}, true},
		{"azure devops lowercase scheme", ProviderAzureDevOps, http.Header{"Authorization": {"basic " + base64.StdEncoding.EncodeToString([]byte("anyone:"+secret))}}, RepositoryConfig{Secret: secret}, true},
		{"azure devops extra spaces", ProviderAzureDevOps, http.Header{"Authorization": {"Basic   " + base64.StdEncoding.EncodeToString([]byte("anyone:"+secret))}}, RepositoryConfig{Secret: secret}, true},
		{"azure devops credentials without colon", ProviderAzureDevOps, http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("nocolon"))}}, RepositoryConfig{Secret: secret}, false},
		{"azure devops password contains colon", ProviderAzureDevOps, http.Header{"Authorization": {basic("deploy", "s3:cret")}}, RepositoryConfig{Secret: "s3:cret", Username: "deploy"}, true},
		{"azure devops username match", ProviderAzureDevOps, http.Header{"Authorization": {basic("deploy", secret)}}, RepositoryConfig{Secret: secret, Username: "deploy"}, true},
		{"azure devops username mismatch", ProviderAzureDevOps, http.Header{"Authorization": {basic("other", secret)}}, RepositoryConfig{Secret: secret, Username: "deploy"}, false},
		{"azure devops wrong password", ProviderAzureDevOps, http.Header{"Authorization": {basic("deploy", "bad")}}, RepositoryConfig{Secret: secret, Username: "deploy"}, false},
		{"azure devops malformed", ProviderAzureDevOps, http.Header{"Authorization": {"Basic not-base64"}}, RepositoryConfig{Secret: secret}, false},
		{"azure devops missing", ProviderAzureDevOps, http.Header{}, RepositoryConfig{Secret: secret}, false},
		{"coding sha1", ProviderCoding, http.Header{"X-Coding-Signature": {"sha1=" + macHex(sha1.New, secret, string(body))}}, RepositoryConfig{Secret: secret}, true},
		{"coding wrong signature", ProviderCoding, http.Header{"X-Coding-Signature": {"sha1=bad"}}, RepositoryConfig{Secret: secret}, false},
		{"coding without prefix", ProviderCoding, http.Header{"X-Coding-Signature": {macHex(sha1.New, secret, string(body))}}, RepositoryConfig{Secret: secret}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.provider, tc.header, body, tc.cfg, now); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestVerifySignatureGitLabGiteeBitbucket(t *testing.T) {
	const secret = "s3cret"
	body := []byte(`{"repository":{"full_name":"owner/repo"}}`)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cfg := RepositoryConfig{Secret: secret}
	sha256Hex := macHex(sha256.New, secret, string(body))
	giteeTimestamp := strconv.FormatInt(now.UnixMilli(), 10)
	giteeMac := hmac.New(sha256.New, []byte(secret))
	giteeMac.Write([]byte(giteeTimestamp + "\n" + secret))
	giteeSig := base64.StdEncoding.EncodeToString(giteeMac.Sum(nil))
	expiredTimestamp := strconv.FormatInt(now.Add(-2*time.Hour).UnixMilli(), 10)
	cases := []struct {
		name     string
		provider Provider
		header   http.Header
		want     bool
	}{
		{"gitlab token", ProviderGitLab, http.Header{"X-Gitlab-Token": {secret}}, true},
		{"gitlab wrong token", ProviderGitLab, http.Header{"X-Gitlab-Token": {"bad"}}, false},
		{"gitlab missing token", ProviderGitLab, http.Header{}, false},
		{"gitee password", ProviderGitee, http.Header{"X-Gitee-Token": {secret}}, true},
		{"gitee signature", ProviderGitee, http.Header{"X-Gitee-Token": {giteeSig}, "X-Gitee-Timestamp": {giteeTimestamp}}, true},
		{"gitee url escaped signature", ProviderGitee, http.Header{"X-Gitee-Token": {url.QueryEscape(giteeSig)}, "X-Gitee-Timestamp": {giteeTimestamp}}, true},
		{"gitee expired", ProviderGitee, http.Header{"X-Gitee-Token": {giteeSig}, "X-Gitee-Timestamp": {expiredTimestamp}}, false},
		{"gitee malformed timestamp", ProviderGitee, http.Header{"X-Gitee-Token": {giteeSig}, "X-Gitee-Timestamp": {"not-a-number"}}, false},
		{"bitbucket", ProviderBitbucket, http.Header{"X-Hub-Signature": {"sha256=" + sha256Hex}}, true},
		{"bitbucket server fallback header", ProviderBitbucketServer, http.Header{"X-Hub-Signature-256": {"sha256=" + sha256Hex}}, true},
		{"bitbucket wrong prefix", ProviderBitbucket, http.Header{"X-Hub-Signature": {"sha1=" + sha256Hex}}, false},
		{"bitbucket bad primary no fallback", ProviderBitbucket, http.Header{"X-Hub-Signature": {"sha256=bad"}, "X-Hub-Signature-256": {"sha256=" + sha256Hex}}, false},
		{"gitee fresh timestamp wrong token", ProviderGitee, http.Header{"X-Gitee-Token": {"bad"}, "X-Gitee-Timestamp": {giteeTimestamp}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.provider, tc.header, body, cfg, now); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
