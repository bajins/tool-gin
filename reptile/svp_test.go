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
	var calls atomic.Int32
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			calls.Add(1)
			close(entered)
			<-release
			return "x", nil
		}},
	)
	first := make(chan string, 1)
	firstErr := make(chan error, 1)
	go func() {
		got, err := a.Get(context.Background())
		first <- got
		firstErr <- err
	}()
	<-entered
	second := make(chan string, 1)
	secondErr := make(chan error, 1)
	go func() {
		got, err := a.Get(context.Background())
		second <- got
		secondErr <- err
	}()
	select {
	case err := <-secondErr:
		t.Fatalf("second Get returned before refresh finished: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	for i, ch := range []chan string{first, second} {
		got := <-ch
		var err error
		if i == 0 {
			err = <-firstErr
		} else {
			err = <-secondErr
		}
		if err != nil {
			t.Fatal(err)
		}
		if decode(t, got) != "x" {
			t.Fatalf("get[%d] = %q", i, decode(t, got))
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestAggregatorWaitingCallerHonorsContext(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := a.Get(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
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

func TestAggregatorReturnsStaleCacheWhileRefreshRuns(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	a := NewAggregator(20*time.Millisecond,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			if calls.Add(1) == 1 {
				return "old", nil
			}
			close(entered)
			<-release
			return "new", nil
		}},
	)
	if got, err := a.Get(context.Background()); err != nil || decode(t, got) != "old" {
		t.Fatalf("first get: got %q err=%v", got, err)
	}
	time.Sleep(30 * time.Millisecond)

	result := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		got, err := a.Get(context.Background())
		result <- got
		errCh <- err
	}()
	select {
	case got := <-result:
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
		if decode(t, got) != "old" {
			t.Fatalf("stale get = %q, want old", decode(t, got))
		}
	case <-time.After(time.Second):
		t.Fatal("Get 在刷新期间未立即返回旧缓存")
	}
	<-entered
	close(release)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		got, err := a.Get(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if decode(t, got) == "new" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("后台刷新完成后未更新缓存")
}

func TestAggregatorRefreshSurvivesRequestCancel(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(ctx context.Context) (string, error) {
			close(entered)
			<-release
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "x", nil
		}},
	)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := a.Get(ctx)
		done <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Get 未响应请求取消")
	}
	close(release)

	waitCtx, waitCancel := context.WithTimeout(context.Background(), time.Second)
	defer waitCancel()
	got, err := a.Get(waitCtx)
	if err != nil {
		t.Fatal(err)
	}
	if decode(t, got) != "x" {
		t.Fatalf("got %q, want x", decode(t, got))
	}
}
