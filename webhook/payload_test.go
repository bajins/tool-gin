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

func TestParsePushGitLabGiteeBitbucket(t *testing.T) {
	cases := []struct {
		name        string
		header      http.Header
		contentType string
		body        string
		want        PushEvent
		wantErr     error
	}{
		{"gitlab", http.Header{"X-Gitlab-Event": {"Push Hook"}}, "application/json", `{"project":{"path_with_namespace":"group/sub/repo"}}`, PushEvent{ProviderGitLab, "group/sub/repo"}, nil},
		{"gitlab tag", http.Header{"X-Gitlab-Event": {"Tag Push Hook"}}, "application/json", `{"project":{"path_with_namespace":"group/sub/repo"}}`, PushEvent{}, ErrNotPush},
		{"gitee", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil},
		{"gitee namespace object fallback", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"namespace":{"path":"owner"},"path":"repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil},
		{"gitee namespace string fallback", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"namespace":"owner","path":"repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil},
		{"gitee name fallback", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"namespace":{"path":"owner"},"name":"repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil},
		{"gitee ping", http.Header{"X-Gitee-Event": {"Push Hook"}, "X-Gitee-Ping": {"true"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{}, ErrNotPush},
		{"gitee ping case insensitive", http.Header{"X-Gitee-Event": {"Push Hook"}, "X-Gitee-Ping": {"TRUE"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{}, ErrNotPush},
		{"bitbucket", http.Header{"X-Event-Key": {"repo:push"}}, "application/json", `{"repository":{"full_name":"workspace/repo"}}`, PushEvent{ProviderBitbucket, "workspace/repo"}, nil},
		{"bitbucket server", http.Header{"X-Event-Key": {"repo:refs_changed"}}, "application/json", `{"repository":{"fullName":"PROJ/repo"}}`, PushEvent{ProviderBitbucketServer, "PROJ/repo"}, nil},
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
			if err != nil || got != tc.want {
				t.Fatalf("got %#v, err %v, want %#v", got, err, tc.want)
			}
		})
	}
}
