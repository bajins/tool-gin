package webhook

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "webhook.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigAppliesDefaultLogfile(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"owner/repo":{"secret":"s","commands":["deploy.sh"]}}}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	repo, ok := cfg.Repositories["owner/repo"]
	if !ok {
		t.Fatal("repository not loaded")
	}
	if repo.Secret != "s" || len(repo.Commands) != 1 || repo.Commands[0] != "deploy.sh" || repo.Logfile != "webhook.log" {
		t.Fatalf("unexpected repo config: %#v", repo)
	}
}

func TestLoadConfigKeepsExplicitLogfile(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"o/r":{"secret":"s","logfile":"repo.log","commands":["a.sh"]}}}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repositories["o/r"].Logfile != "repo.log" {
		t.Fatalf("logfile = %q", cfg.Repositories["o/r"].Logfile)
	}
}

func TestLoadConfigProviderAndUsername(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"o/r":{"provider":"gitlab","username":"deploy","secret":"s","commands":["a.sh"]}}}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	repo := cfg.Repositories["o/r"]
	if repo.Provider != "gitlab" || repo.Username != "deploy" {
		t.Fatalf("unexpected repo config: %#v", repo)
	}
}

func TestLoadConfigRejectsUnknownProvider(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"o/r":{"provider":"gitbucket","secret":"s","commands":["a.sh"]}}}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestLoadConfigRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"invalid json":   `{`,
		"empty secret":   `{"repositories":{"o/r":{"secret":"","commands":["a.sh"]}}}`,
		"blank secret":   `{"repositories":{"o/r":{"secret":"  ","commands":["a.sh"]}}}`,
		"empty commands": `{"repositories":{"o/r":{"secret":"s","commands":[]}}}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadConfig(writeConfigFile(t, content)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
	if _, err := LoadConfig(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestLoadConfigAllowsNestedLogfile(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"o/r":{"secret":"s","logfile":"team/deploy.log","commands":["a.sh"]}}}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Repositories["o/r"].Logfile; got != "team/deploy.log" {
		t.Fatalf("logfile = %q", got)
	}
}

func TestLoadConfigRejectsUnsafeLogfile(t *testing.T) {
	cases := map[string]string{
		"parent traversal":    "../escape.log",
		"backslash traversal": `..\escape.log`,
		"nested traversal":    "team/../../escape.log",
		"directory itself":    ".",
	}
	for name, logfile := range cases {
		t.Run(name, func(t *testing.T) {
			content := fmt.Sprintf(`{"repositories":{"o/r":{"secret":"s","logfile":%q,"commands":["a.sh"]}}}`, logfile)
			if _, err := LoadConfig(writeConfigFile(t, content)); err == nil {
				t.Fatalf("expected error for logfile %q", logfile)
			}
		})
	}
}

func TestLoadConfigRejectsAbsoluteLogfile(t *testing.T) {
	logfile := filepath.Join(t.TempDir(), "escape.log")
	content := fmt.Sprintf(`{"repositories":{"o/r":{"secret":"s","logfile":%q,"commands":["a.sh"]}}}`, logfile)
	if _, err := LoadConfig(writeConfigFile(t, content)); err == nil {
		t.Fatal("expected error for absolute logfile")
	}
}

func TestLoadConfigRejectsVolumeLogfileOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("volume paths are Windows-specific")
	}
	content := fmt.Sprintf(`{"repositories":{"o/r":{"secret":"s","logfile":%q,"commands":["a.sh"]}}}`, `C:\escape.log`)
	if _, err := LoadConfig(writeConfigFile(t, content)); err == nil {
		t.Fatal("expected error for volume logfile")
	}
}
