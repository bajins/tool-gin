package webhook

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func waitQueueIdle(t *testing.T, q *Queue) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if q.pending.Load() == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("queue did not become idle")
}

func fixedNow() time.Time {
	return time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local)
}

func mustEnqueue(t *testing.T, q *Queue, script string) {
	t.Helper()
	if err := q.Enqueue(Task{Repo: "o/r", Logfile: "q.log", Commands: []string{script}}); err != nil {
		t.Fatal(err)
	}
}

func TestQueueExecutesCommandsInOrderAndLogs(t *testing.T) {
	logDir := t.TempDir()
	scriptDir := t.TempDir()
	first := filepath.Join(scriptDir, "first.sh")
	second := filepath.Join(scriptDir, "second.sh")
	var calls []string
	q := NewQueue(logDir, func(ctx context.Context, path string) (string, error) {
		calls = append(calls, path)
		return "ok", nil
	}, fixedNow, Options{})
	q.Enqueue(Task{Repo: "o/r", Logfile: "repo.log", Commands: []string{first, second}})
	waitQueueIdle(t, q)
	if len(calls) != 2 || calls[0] != first || calls[1] != second {
		t.Fatalf("calls = %v", calls)
	}
	data, err := os.ReadFile(filepath.Join(logDir, "repo.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"[2026-12-30 12:00:00]" + first + "执行结果：ok",
		"[2026-12-30 12:00:00]部署成功：" + first,
		"[2026-12-30 12:00:00]" + second + "执行结果：ok",
		"[2026-12-30 12:00:00]部署成功：" + second,
	}, "\n") + "\n"
	if string(data) != want {
		t.Fatalf("log =\n%s\nwant:\n%s", data, want)
	}
}

func TestQueueContinuesAfterCommandFailure(t *testing.T) {
	logDir := t.TempDir()
	scriptDir := t.TempDir()
	first := filepath.Join(scriptDir, "first.sh")
	second := filepath.Join(scriptDir, "second.sh")
	var calls []string
	q := NewQueue(logDir, func(ctx context.Context, path string) (string, error) {
		calls = append(calls, path)
		if path == first {
			return "boom", errors.New("exit 1")
		}
		return "ok", nil
	}, fixedNow, Options{})
	q.Enqueue(Task{Repo: "o/r", Logfile: "repo.log", Commands: []string{first, second}})
	waitQueueIdle(t, q)
	if len(calls) != 2 {
		t.Fatalf("calls = %v", calls)
	}
	data, err := os.ReadFile(filepath.Join(logDir, "repo.log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	if !strings.Contains(log, "部署失败："+first+" exit 1") {
		t.Fatalf("missing failure log: %s", log)
	}
	if !strings.Contains(log, "部署成功："+second) {
		t.Fatalf("missing success log: %s", log)
	}
}

func TestQueueKeepsQueuedTasksFIFO(t *testing.T) {
	logDir := t.TempDir()
	scriptDir := t.TempDir()
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	var calls []string
	q := NewQueue(logDir, func(ctx context.Context, path string) (string, error) {
		mu.Lock()
		first := len(calls) == 0
		calls = append(calls, path)
		mu.Unlock()
		if first {
			close(started)
			<-release
		}
		return "ok", nil
	}, fixedNow, Options{})
	a := filepath.Join(scriptDir, "a.sh")
	b := filepath.Join(scriptDir, "b.sh")
	c := filepath.Join(scriptDir, "c.sh")
	q.Enqueue(Task{Repo: "o/r", Logfile: "q.log", Commands: []string{a}})
	<-started
	q.Enqueue(Task{Repo: "o/r", Logfile: "q.log", Commands: []string{b}})
	q.Enqueue(Task{Repo: "o/r", Logfile: "q.log", Commands: []string{c}})
	close(release)
	waitQueueIdle(t, q)
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 3 || calls[0] != a || calls[1] != b || calls[2] != c {
		t.Fatalf("calls = %v", calls)
	}
}

func TestQueueConcurrentEnqueueDoesNotDropTasks(t *testing.T) {
	logDir := t.TempDir()
	scriptDir := t.TempDir()
	var mu sync.Mutex
	count := 0
	q := NewQueue(logDir, func(context.Context, string) (string, error) {
		time.Sleep(time.Millisecond)
		mu.Lock()
		count++
		mu.Unlock()
		return "ok", nil
	}, fixedNow, Options{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				q.Enqueue(Task{Repo: "o/r", Logfile: "q.log", Commands: []string{filepath.Join(scriptDir, "x.sh")}})
			}
		}(i)
	}
	wg.Wait()
	waitQueueIdle(t, q)
	mu.Lock()
	defer mu.Unlock()
	if count != 40 {
		t.Fatalf("executed %d tasks, want 40", count)
	}
}

func TestNewQueueUsesDefaultCapacity(t *testing.T) {
	q := NewQueue(t.TempDir(), func(context.Context, string) (string, error) { return "", nil }, fixedNow, Options{})
	if got := cap(q.tasks); got != 100 {
		t.Fatalf("capacity = %d, want 100", got)
	}
}

func TestQueueRejectsTaskWhenFull(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	q := NewQueue(t.TempDir(), func(ctx context.Context, _ string) (string, error) {
		once.Do(func() { close(started) })
		// 同时响应 release 与 ctx.Done，避免断言失败后 Shutdown 永久阻塞
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "ok", nil
	}, fixedNow, Options{Capacity: 1})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = q.Shutdown(ctx)
	})
	mustEnqueue(t, q, "a.sh")
	<-started
	mustEnqueue(t, q, "b.sh")
	if err := q.Enqueue(Task{Repo: "o/r", Logfile: "q.log", Commands: []string{"c.sh"}}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("err = %v, want ErrQueueFull", err)
	}
	close(release)
}

func TestQueueRejectsEnqueueAfterShutdown(t *testing.T) {
	q := NewQueue(t.TempDir(), func(context.Context, string) (string, error) { return "", nil }, fixedNow, Options{})
	if err := q.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(Task{}); !errors.Is(err, ErrQueueClosed) {
		t.Fatalf("err = %v, want ErrQueueClosed", err)
	}
}

func TestQueueShutdownIsIdempotent(t *testing.T) {
	q := NewQueue(t.TempDir(), func(context.Context, string) (string, error) { return "", nil }, fixedNow, Options{})
	if err := q.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := q.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestQueueShutdownDrainsQueuedTasks(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	q := NewQueue(t.TempDir(), func(_ context.Context, path string) (string, error) {
		mu.Lock()
		calls = append(calls, path)
		mu.Unlock()
		return "ok", nil
	}, fixedNow, Options{})
	mustEnqueue(t, q, "a.sh")
	mustEnqueue(t, q, "b.sh")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := q.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("calls = %v, want 2 executions", calls)
	}
}

func TestQueueShutdownWithExpiredContextCancelsRunningCommand(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	q := NewQueue(t.TempDir(), func(ctx context.Context, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return "", ctx.Err()
	}, fixedNow, Options{})
	mustEnqueue(t, q, "slow.sh")
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	select {
	case <-cancelled:
	default:
		t.Fatal("running command was not cancelled")
	}
}

func TestQueueShutdownLogsDiscardedTasks(t *testing.T) {
	logDir := t.TempDir()
	started := make(chan struct{})
	q := NewQueue(logDir, func(ctx context.Context, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}, fixedNow, Options{})
	mustEnqueue(t, q, "slow.sh")
	<-started
	mustEnqueue(t, q, "queued.sh")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := q.Shutdown(ctx); err == nil {
		t.Fatal("expected shutdown deadline error")
	}
	data, err := os.ReadFile(filepath.Join(logDir, "q.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "任务未执行：服务关闭") {
		t.Fatalf("discard log missing: %s", data)
	}
}

func TestQueueCommandTimeoutLogsAndContinues(t *testing.T) {
	logDir := t.TempDir()
	var mu sync.Mutex
	var calls []string
	q := NewQueue(logDir, func(ctx context.Context, path string) (string, error) {
		mu.Lock()
		calls = append(calls, path)
		mu.Unlock()
		if strings.HasSuffix(path, "slow.sh") {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "ok", nil
	}, fixedNow, Options{CommandTimeout: 20 * time.Millisecond})
	if err := q.Enqueue(Task{Repo: "o/r", Logfile: "repo.log", Commands: []string{"slow.sh", "after.sh"}}); err != nil {
		t.Fatal(err)
	}
	waitQueueIdle(t, q)
	mu.Lock()
	got := len(calls)
	mu.Unlock()
	if got != 2 {
		t.Fatalf("calls = %d, want 2 (timeout must not stop later commands)", got)
	}
	data, err := os.ReadFile(filepath.Join(logDir, "repo.log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	if !strings.Contains(log, "部署超时") {
		t.Fatalf("timeout log missing: %s", log)
	}
	if !strings.Contains(log, "部署成功：") || !strings.Contains(log, "after.sh") {
		t.Fatalf("later command did not run: %s", log)
	}
}

func TestQueueShutdownLogsInterruptedCommand(t *testing.T) {
	logDir := t.TempDir()
	started := make(chan struct{})
	q := NewQueue(logDir, func(ctx context.Context, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}, fixedNow, Options{})
	mustEnqueue(t, q, "slow.sh")
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := q.Shutdown(ctx); err == nil {
		t.Fatal("expected shutdown deadline error")
	}
	data, err := os.ReadFile(filepath.Join(logDir, "q.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "部署中断：服务关闭") {
		t.Fatalf("interrupt log missing: %s", data)
	}
}

func TestQueueCreatesLogFileSubdirectory(t *testing.T) {
	logDir := t.TempDir()
	q := NewQueue(logDir, func(context.Context, string) (string, error) { return "ok", nil }, fixedNow, Options{})
	if err := q.Enqueue(Task{Repo: "o/r", Logfile: "team/deploy.log", Commands: []string{"a.sh"}}); err != nil {
		t.Fatal(err)
	}
	waitQueueIdle(t, q)
	if _, err := os.Stat(filepath.Join(logDir, "team", "deploy.log")); err != nil {
		t.Fatalf("nested log file not created: %v", err)
	}
}

func TestShellRunnerAppliesWaitDelayToBackgroundProcess(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	script := filepath.Join(t.TempDir(), "bg.sh")
	if err := os.WriteFile(script, []byte("sleep 5 &\necho done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := newShellRunner()(context.Background(), script)
	if err != nil {
		t.Fatalf("err = %v, output = %q", err, out)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("elapsed = %s; WaitDelay was not applied", elapsed)
	}
}

func TestShellRunnerReportsFailedCommandWithBackgroundProcess(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	script := filepath.Join(t.TempDir(), "fail.sh")
	if err := os.WriteFile(script, []byte("sleep 5 &\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// 进程非零退出且后台子进程持有管道：Wait 返回退出错误而非 ErrWaitDelay，
	// 归一化不得把这一失败吞成成功
	out, err := newShellRunner()(context.Background(), script)
	if err == nil {
		t.Fatalf("err = nil, want non-nil for exit 1, output = %q", out)
	}
}
