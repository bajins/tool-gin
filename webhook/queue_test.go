package webhook

import (
	"errors"
	"os"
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
		q.mu.Lock()
		idle := !q.running && len(q.pending) == 0
		q.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("queue did not become idle")
}

func fixedNow() time.Time {
	return time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local)
}

func TestQueueExecutesCommandsInOrderAndLogs(t *testing.T) {
	logDir := t.TempDir()
	scriptDir := t.TempDir()
	first := filepath.Join(scriptDir, "first.sh")
	second := filepath.Join(scriptDir, "second.sh")
	var calls []string
	q := NewQueue(logDir, func(path string) (string, error) {
		calls = append(calls, path)
		return "ok", nil
	}, fixedNow)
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
	q := NewQueue(logDir, func(path string) (string, error) {
		calls = append(calls, path)
		if path == first {
			return "boom", errors.New("exit 1")
		}
		return "ok", nil
	}, fixedNow)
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
	q := NewQueue(logDir, func(path string) (string, error) {
		mu.Lock()
		first := len(calls) == 0
		calls = append(calls, path)
		mu.Unlock()
		if first {
			close(started)
			<-release
		}
		return "ok", nil
	}, fixedNow)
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
	q := NewQueue(logDir, func(string) (string, error) {
		time.Sleep(time.Millisecond)
		mu.Lock()
		count++
		mu.Unlock()
		return "ok", nil
	}, fixedNow)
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
