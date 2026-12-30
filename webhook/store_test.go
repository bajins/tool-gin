package webhook

import (
	"os"
	"reflect"
	"sync"
	"testing"
)

func TestStoreGetReturnsFalseBeforeFirstReload(t *testing.T) {
	s := NewStore()
	if _, ok := s.Get(); ok {
		t.Fatal("Get() ok = true, want false before first reload")
	}
}

func TestStoreKeepsPreviousSnapshotWhenReloadFails(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"o/r":{"secret":"s","commands":["a.sh"]}}}`)
	s := NewStore()
	if err := s.Reload(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(path); err == nil {
		t.Fatal("expected reload error for broken config")
	}
	cfg, ok := s.Get()
	if !ok {
		t.Fatal("snapshot lost after failed reload")
	}
	if cfg.Repositories["o/r"].Secret != "s" {
		t.Fatalf("unexpected config: %#v", cfg)
	}
}

func TestStoreConcurrentReloadAndGet(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"o/r":{"secret":"s","commands":["a.sh"]}}}`)
	s := NewStore()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := s.Reload(path); err != nil {
					t.Errorf("Reload() error = %v", err)
				}
				if cfg, ok := s.Get(); ok && cfg.Repositories["o/r"].Secret != "s" {
					t.Errorf("unexpected config: %#v", cfg)
				}
			}
		}()
	}
	wg.Wait()
}

func TestConfigRepoNamesSorted(t *testing.T) {
	path := writeConfigFile(t, `{"repositories":{"b/repo":{"secret":"s2","commands":["b.sh"]},"a/repo":{"secret":"s1","commands":["a.sh"]}}}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.RepoNames(), []string{"a/repo", "b/repo"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RepoNames() = %v, want %v", got, want)
	}
}
