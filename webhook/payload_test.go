package webhook

import (
	"encoding/json"
	"net/url"
	"testing"
)

func TestParsePushPayload(t *testing.T) {
	payload := `{"repository":{"full_name":"owner/repo"}}`
	formBody := url.Values{"payload": {payload}}.Encode()
	cases := []struct {
		name        string
		contentType string
		body        string
		wantRepo    string
		wantErr     bool
	}{
		{"json", "application/json", payload, "owner/repo", false},
		{"json with charset", "application/json; charset=utf-8", payload, "owner/repo", false},
		{"form payload", "application/x-www-form-urlencoded", formBody, "owner/repo", false},
		{"empty content type form", "", formBody, "owner/repo", false},
		{"invalid json", "application/json", `{`, "", true},
		{"missing repository", "application/json", `{}`, "", true},
		{"missing full_name", "application/json", `{"repository":{}}`, "", true},
		{"full_name wrong type", "application/json", `{"repository":{"full_name":1}}`, "", true},
		{"unsupported content type", "text/plain", payload, "", true},
		{"form missing payload", "application/x-www-form-urlencoded", "foo=bar", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParsePushPayload(tc.contentType, []byte(tc.body))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got repo %q", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.wantRepo {
				t.Fatalf("repo = %q, want %q", got, tc.wantRepo)
			}
		})
	}
}

func TestParsePushPayloadIgnoresExtraFields(t *testing.T) {
	body, _ := json.Marshal(map[string]any{
		"ref":        "refs/heads/master",
		"repository": map[string]any{"full_name": "a/b", "id": 1},
	})
	got, err := ParsePushPayload("application/json", body)
	if err != nil || got != "a/b" {
		t.Fatalf("got %q, err %v", got, err)
	}
}
