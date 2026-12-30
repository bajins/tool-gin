package webhook

import (
	"errors"
	"net/http"
	"net/url"
	"testing"
)

func TestParsePushCoreProviders(t *testing.T) {
	cases := []struct {
		name        string
		header      http.Header
		contentType string
		body        string
		want        PushEvent
		wantErr     error
	}{
		{"github", http.Header{"X-GitHub-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitHub, "owner/repo"}, nil},
		{"gitea", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitea, "owner/repo"}, nil},
		{"gogs form", http.Header{"X-Gogs-Event": {"push"}}, "application/x-www-form-urlencoded", url.Values{"payload": {`{"repository":{"full_name":"owner/repo"}}`}}.Encode(), PushEvent{ProviderGogs, "owner/repo"}, nil},
		{"forgejo", http.Header{"X-Forgejo-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderForgejo, "owner/repo"}, nil},
		{"forgejo gitea fallback header", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitea, "owner/repo"}, nil},
		{"github ping", http.Header{"X-GitHub-Event": {"ping"}}, "application/json", `{}`, PushEvent{}, ErrNotPush},
		{"unknown provider", http.Header{}, "application/json", `{}`, PushEvent{}, ErrUnknownProvider},
		{"unsupported content type", http.Header{"X-Gitea-Event": {"push"}}, "text/plain", `{}`, PushEvent{}, nil},
		{"missing full_name", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{}}`, PushEvent{}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParsePush(tc.header, tc.contentType, []byte(tc.body))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if tc.want.Repo == "" {
				if err == nil {
					t.Fatalf("expected error, got %#v", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %#v, err %v, want %#v", got, err, tc.want)
			}
		})
	}
}
