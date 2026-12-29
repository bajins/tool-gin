package reptile

import (
	"context"
	"encoding/base64"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func decode(t *testing.T, s string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAggregatorMergesDedupesAndEncodes(t *testing.T) {
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) { return "x\ny\n", nil }},
		Source{Name: "b", Fetch: func(context.Context) (string, error) { return "y\nz\n", nil }},
	)
	got, err := a.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := "x\ny\nz"; decode(t, got) != want {
		t.Fatalf("got %q, want %q", decode(t, got), want)
	}
}

func TestAggregatorCachesWithinTTL(t *testing.T) {
	var calls int32
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			atomic.AddInt32(&calls, 1)
			return "x", nil
		}},
	)
	for range 3 {
		if _, err := a.Get(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestAggregatorKeepsPreviousResultOnError(t *testing.T) {
	var fail atomic.Bool
	a := NewAggregator(0,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			if fail.Load() {
				return "", errors.New("boom")
			}
			return "x", nil
		}},
	)
	if _, err := a.Get(context.Background()); err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	got, err := a.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if decode(t, got) != "x" {
		t.Fatalf("got %q", decode(t, got))
	}
}

func TestAggregatorReturnsErrNoContent(t *testing.T) {
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) { return "", nil }},
	)
	if _, err := a.Get(context.Background()); !errors.Is(err, ErrNoContent) {
		t.Fatalf("err = %v", err)
	}
}

func TestAggregatorSingleFlight(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			close(entered)
			<-release
			return "x", nil
		}},
	)
	done := make(chan struct{})
	go func() {
		_, _ = a.Get(context.Background())
		close(done)
	}()
	<-entered
	if _, err := a.Get(context.Background()); !errors.Is(err, ErrRefreshing) {
		t.Fatalf("err = %v, want ErrRefreshing", err)
	}
	close(release)
	<-done
}

func TestStartKeepAliveOnlyCallsKeepAliveSources(t *testing.T) {
	var fetches, keeps int32
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			atomic.AddInt32(&fetches, 1)
			return "x", nil
		}, KeepAlive: func(context.Context) error {
			atomic.AddInt32(&keeps, 1)
			return nil
		}},
	)
	ctx, cancel := context.WithCancel(context.Background())
	go a.startKeepAlive(ctx, 5*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	cancel()
	if keeps == 0 {
		t.Fatal("keepalive was not called")
	}
	if fetches != 0 {
		t.Fatalf("fetch was called %d times", fetches)
	}
}

func TestAggregatorFiltersLines(t *testing.T) {
	const lines = "http://127.0.0.1:8080\n" +
		"https://example.com/path\n" +
		"https://example.com/\n" +
		"http://1.1.1.1:8080\n" +
		"http://user:pass@example.com\n" +
		"vmess://abc\n" +
		"ss://def"
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) { return lines, nil }},
	)
	got, err := a.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := "http://1.1.1.1:8080\nhttp://user:pass@example.com\nvmess://abc\nss://def"
	if decode(t, got) != want {
		t.Fatalf("got %q, want %q", decode(t, got), want)
	}
}

func TestAggregatorFiltersBeforeMergeAndDedupe(t *testing.T) {
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			return "https://example.com/path\nhttp://127.0.0.1:8080\nvmess://dup\nvmess://a", nil
		}},
		Source{Name: "b", Fetch: func(context.Context) (string, error) {
			return "https://example.com/\nvmess://dup\nvmess://b", nil
		}},
	)
	got, err := a.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := "vmess://dup\nvmess://a\nvmess://b"
	if decode(t, got) != want {
		t.Fatalf("got %q, want %q", decode(t, got), want)
	}
}
