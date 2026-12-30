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
		{"gogs empty content type form", http.Header{"X-Gogs-Event": {"push"}}, "", url.Values{"payload": {`{"repository":{"full_name":"owner/repo"}}`}}.Encode(), PushEvent{ProviderGogs, "owner/repo"}, nil},
		{"forgejo", http.Header{"X-Forgejo-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderForgejo, "owner/repo"}, nil},
		{"forgejo gitea fallback header", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitea, "owner/repo"}, nil},
		{"github ping", http.Header{"X-GitHub-Event": {"ping"}}, "application/json", `{}`, PushEvent{}, ErrNotPush},
		{"unknown provider", http.Header{}, "application/json", `{}`, PushEvent{}, ErrUnknownProvider},
		{"unsupported content type", http.Header{"X-Gitea-Event": {"push"}}, "text/plain", `{}`, PushEvent{}, nil},
		{"invalid json", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{`, PushEvent{}, nil},
		{"form missing payload", http.Header{"X-Gitea-Event": {"push"}}, "application/x-www-form-urlencoded", "foo=bar", PushEvent{}, nil},
		{"missing full_name", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{}}`, PushEvent{}, nil},
		{"full_name wrong type", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{"full_name":1}}`, PushEvent{}, nil},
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

func TestParsePushAzureDevOpsCoding(t *testing.T) {
	cases := []struct {
		name    string
		header  http.Header
		body    string
		want    PushEvent
		wantErr error
	}{
		{"azure devops", http.Header{}, `{"eventType":"git.push","resource":{"repository":{"name":"repo","project":{"name":"project"}}}}`, PushEvent{ProviderAzureDevOps, "project/repo"}, nil},
		{"azure devops other event", http.Header{}, `{"eventType":"git.pullrequest.created","resource":{"repository":{"name":"repo","project":{"name":"project"}}}}`, PushEvent{}, ErrNotPush},
		{"azure devops missing project", http.Header{}, `{"eventType":"git.push","resource":{"repository":{"name":"repo"}}}`, PushEvent{}, nil},
		{"coding", http.Header{"X-Coding-Event": {"push"}}, `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderCoding, "owner/repo"}, nil},
		{"coding project fallback", http.Header{"X-Coding-Event": {"push"}}, `{"project":{"path_with_namespace":"owner/repo"}}`, PushEvent{ProviderCoding, "owner/repo"}, nil},
		{"coding repository path fallback", http.Header{"X-Coding-Event": {"push"}}, `{"repository":{"path_with_namespace":"owner/repo"}}`, PushEvent{ProviderCoding, "owner/repo"}, nil},
		{"coding other event", http.Header{"X-Coding-Event": {"merge_request"}}, `{}`, PushEvent{}, ErrNotPush},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParsePush(tc.header, "application/json", []byte(tc.body))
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
		wantAnyErr  bool
	}{
		{"gitlab", http.Header{"X-Gitlab-Event": {"Push Hook"}}, "application/json", `{"project":{"path_with_namespace":"group/sub/repo"}}`, PushEvent{ProviderGitLab, "group/sub/repo"}, nil, false},
		{"gitlab tag", http.Header{"X-Gitlab-Event": {"Tag Push Hook"}}, "application/json", `{"project":{"path_with_namespace":"group/sub/repo"}}`, PushEvent{}, ErrNotPush, false},
		{"gitlab missing project", http.Header{"X-Gitlab-Event": {"Push Hook"}}, "application/json", `{}`, PushEvent{}, nil, true},
		{"gitee", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil, false},
		{"gitee namespace object fallback", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"namespace":{"path":"owner"},"path":"repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil, false},
		{"gitee namespace string fallback", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"namespace":"owner","path":"repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil, false},
		{"gitee name fallback", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{"namespace":{"path":"owner"},"name":"repo"}}`, PushEvent{ProviderGitee, "owner/repo"}, nil, false},
		{"gitee missing namespace and path", http.Header{"X-Gitee-Event": {"Push Hook"}}, "application/json", `{"repository":{}}`, PushEvent{}, nil, true},
		{"gitee ping", http.Header{"X-Gitee-Event": {"Push Hook"}, "X-Gitee-Ping": {"true"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{}, ErrNotPush, false},
		{"gitee ping case insensitive", http.Header{"X-Gitee-Event": {"Push Hook"}, "X-Gitee-Ping": {"TRUE"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{}, ErrNotPush, false},
		{"bitbucket", http.Header{"X-Event-Key": {"repo:push"}}, "application/json", `{"repository":{"full_name":"workspace/repo"}}`, PushEvent{ProviderBitbucket, "workspace/repo"}, nil, false},
		{"bitbucket server", http.Header{"X-Event-Key": {"repo:refs_changed"}}, "application/json", `{"repository":{"fullName":"PROJ/repo"}}`, PushEvent{ProviderBitbucketServer, "PROJ/repo"}, nil, false},
		{"bitbucket server missing fullName", http.Header{"X-Event-Key": {"repo:refs_changed"}}, "application/json", `{"repository":{}}`, PushEvent{}, nil, true},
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
			if tc.wantAnyErr {
				if err == nil {
					t.Fatalf("expected error, got %#v", got)
				}
				if errors.Is(err, ErrNotPush) {
					t.Fatalf("expected ordinary error, got %v", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %#v, err %v, want %#v", got, err, tc.want)
			}
		})
	}
}

func TestParsePushAzureDevOpsMissingProjectIsNotPushError(t *testing.T) {
	_, err := ParsePush(http.Header{}, "application/json", []byte(`{"eventType":"git.push","resource":{"repository":{"name":"repo"}}}`))
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if errors.Is(err, ErrNotPush) {
		t.Fatalf("expected ordinary error, got %v", err)
	}
}
