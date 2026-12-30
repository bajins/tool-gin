package webhook

import (
	"errors"
	"net/http"
	"testing"
)

func TestParseProvider(t *testing.T) {
	names := []string{"github", "gitea", "gogs", "forgejo", "gitlab", "gitee", "bitbucket", "bitbucket-server", "azuredevops", "coding"}
	for _, name := range names {
		p, ok := parseProvider(name)
		if !ok || string(p) != name {
			t.Fatalf("parseProvider(%q) = %q, %v", name, p, ok)
		}
	}
	if p, ok := parseProvider(""); !ok || p != "" {
		t.Fatalf("empty provider = %q, %v", p, ok)
	}
	if _, ok := parseProvider("gitbucket"); ok {
		t.Fatal("unknown provider should be rejected")
	}
}

func TestDetectProvider(t *testing.T) {
	cases := []struct {
		name    string
		header  http.Header
		payload map[string]any
		want    Provider
		wantErr error
	}{
		{"forgejo wins over gitea", http.Header{"X-Forgejo-Event": {"push"}, "X-Gitea-Event": {"push"}}, nil, ProviderForgejo, nil},
		{"gitea", http.Header{"X-Gitea-Event": {"issues"}}, nil, ProviderGitea, nil},
		{"gogs", http.Header{"X-Gogs-Event": {"push"}}, nil, ProviderGogs, nil},
		{"github", http.Header{"X-GitHub-Event": {"ping"}}, nil, ProviderGitHub, nil},
		{"gitlab", http.Header{"X-Gitlab-Event": {"Push Hook"}}, nil, ProviderGitLab, nil},
		{"gitee", http.Header{"X-Gitee-Event": {"Push Hook"}}, nil, ProviderGitee, nil},
		{"coding", http.Header{"X-Coding-Event": {"push"}}, nil, ProviderCoding, nil},
		{"bitbucket cloud", http.Header{"X-Event-Key": {"repo:push"}}, nil, ProviderBitbucket, nil},
		{"bitbucket server", http.Header{"X-Event-Key": {"repo:refs_changed"}}, nil, ProviderBitbucketServer, nil},
		{"bitbucket other event", http.Header{"X-Event-Key": {"pullrequest:created"}}, nil, "", ErrNotPush},
		{"empty event key falls through", http.Header{"X-Event-Key": {""}}, map[string]any{"eventType": "git.push"}, ProviderAzureDevOps, nil},
		{"azure devops", http.Header{}, map[string]any{"eventType": "git.push"}, ProviderAzureDevOps, nil},
		{"unknown", http.Header{}, map[string]any{}, "", ErrUnknownProvider},
		{"nil payload", http.Header{}, nil, "", ErrUnknownProvider},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := detectProvider(tc.header, tc.payload)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, err %v, want %q", got, err, tc.want)
			}
		})
	}
}
