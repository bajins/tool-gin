# Webhook 部署可靠性实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 tool-gin 的 webhook 部署执行层引入命令超时、队列上限、优雅退出、配置快照回退与日志路径校验。

**Architecture:** `webhook` 包新增 `Store`（原子配置快照）并把 `Queue` 重构为带缓冲 channel + 按需 worker；`controller.go` 接入快照与入队失败响应；`app.go` 用显式 `http.Server` 与信号监听替换 `router.Run`，实现两阶段优雅退出。

**Tech Stack:** Go 1.27、Gin、标准库（`context`、`os/exec`、`sync/atomic`、`os/signal`）。

**Spec:** `docs/superpowers/specs/2026-12-30-webhook-reliability-design.md`

## Global Constraints

- 仅使用标准库，不新增依赖。
- 所有测试离线运行；默认 shell runner 的测试必须在 `sh` 不存在时 `t.Skip`。
- 保持现有平台识别、验签、响应体结构与 400/401/404/500 语义不变。
- 不实现失败重试、失败即停、每仓库队列、额外的 `ReadTimeout`/`WriteTimeout`/`IdleTimeout`。
- 提交信息使用 Conventional Commits，中文祈使句；**禁止** `Co-Authored-By` 行。
- 提交前验证：`gofmt -l .` 无输出、`go vet ./...`、`go build ./...`、`go test -count=1 ./...` 全部通过。

## Review Focus

以下五类失败模式由规格隐含，均已在对应任务中加入测试锁定：

1. 平台重投同一 push 会重复入队并重复执行脚本（无去重）→ Task 5 `TestWebhookQueuesDuplicatePushTwice` 锁定当前语义。
2. 关闭预算已耗尽（ctx 已取消）时，`Shutdown` 仍须中断在途命令并返回错误 → Task 3 `TestQueueShutdownWithExpiredContextCancelsRunningCommand`。
3. 单条命令超时后，同一任务的后续命令仍继续执行 → Task 4 `TestQueueContinuesAfterCommandTimeout`。
4. 配置成功加载后被写坏，服务仍按上一份快照工作 → Task 1 Store 测试 + Task 5 handler 回退测试。
5. 并发 `Reload` 与 `Get` 的竞态 → Task 1 `TestStoreConcurrentReloadAndGet`，并在 Task 1 与最终验证运行 `-race`。

---

### Task 1: 配置原子快照 Store 与仓库名列表

**Files:**
- Create: `webhook/store.go`
- Modify: `webhook/config.go`（新增 `RepoNames`，imports 增加 `sort`）
- Test: `webhook/store_test.go`

**Interfaces:**
- Consumes: 现有 `LoadConfig(path string) (Config, error)` 与 `Config.Repositories`。
- Produces:
  - `func NewStore() *Store`
  - `func (s *Store) Reload(path string) error`（成功原子替换；失败保留上一份）
  - `func (s *Store) Get() (Config, bool)`（从未成功加载时 `ok=false`）
  - `func (c Config) RepoNames() []string`（排序后的仓库键）

- [ ] **Step 1: 写失败测试**

创建 `webhook/store_test.go`（复用 `config_test.go` 中同包的 `writeConfigFile`）：

```go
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
				_ = s.Reload(path)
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
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./webhook -run 'TestStore|TestConfigRepoNames' -count=1`
Expected: FAIL，`undefined: NewStore` / `cfg.RepoNames undefined`。

- [ ] **Step 3: 实现**

创建 `webhook/store.go`：`Store` 仅持有 `current atomic.Pointer[Config]`；`Reload` 调用 `LoadConfig`，成功时 `current.Store(&cfg)`，失败原样返回错误；`Get` 解引用快照，`nil` 时返回 `(Config{}, false)`。

在 `webhook/config.go` 增加：

```go
// RepoNames 返回排序后的仓库键，供启动日志使用，不含 secret。
func (c Config) RepoNames() []string
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./webhook -count=1 && go test -race ./webhook -count=1`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add webhook/store.go webhook/store_test.go webhook/config.go
git commit -m "feat(webhook): 添加配置原子快照与仓库名列表"
```

---

### Task 2: logfile 路径安全校验

**Files:**
- Modify: `webhook/config.go`
- Test: `webhook/config_test.go`

**Interfaces:**
- Produces: 未导出 `func validLogName(name string) bool`；`LoadConfig` 在填充默认 `webhook.log` 后校验，非法时返回 `repository %q: invalid logfile %q` 错误。

- [ ] **Step 1: 写失败测试**

在 `webhook/config_test.go` 追加：

```go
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
```

imports 增加 `fmt`、`runtime`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./webhook -run 'TestLoadConfig(AllowsNested|RejectsUnsafe|RejectsAbsolute|RejectsVolume)' -count=1`
Expected: FAIL，非法路径用例未返回错误。

- [ ] **Step 3: 实现**

在 `LoadConfig` 中：`Logfile == ""` 时先填 `defaultLogfile` 并写回，再统一校验：

```go
if !validLogName(repo.Logfile) {
	return Config{}, fmt.Errorf("repository %q: invalid logfile %q", name, repo.Logfile)
}
```

`validLogName` 规则：空串、`filepath.IsAbs`、`filepath.VolumeName(name) != ""`、`filepath.Clean(name) == "."`、按 `/` 与 `\` 拆分后任一段为 `..`，均返回 false。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./webhook -count=1`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add webhook/config.go webhook/config_test.go
git commit -m "feat(webhook): 校验 logfile 路径安全"
```

---

### Task 3: 队列容量上限与优雅关闭

**Files:**
- Modify: `webhook/queue.go`
- Test: `webhook/queue_test.go`（改写现有 4 个用例并新增）

**Interfaces:**
- Consumes: 现有 `Task{Repo, Logfile, Commands}`。
- Produces:
  - `type Runner func(ctx context.Context, scriptPath string) (output string, err error)`
  - `type Options struct { Capacity int; CommandTimeout time.Duration }`（零值分别取 100 与 10m）
  - `var ErrQueueFull, ErrQueueClosed error`
  - `func NewQueue(logDir string, run Runner, now func() time.Time, opts Options) *Queue`
  - `func (q *Queue) Enqueue(task Task) error`
  - `func (q *Queue) Shutdown(ctx context.Context) error`
  - 内部字段 `tasks chan Task` 与 `pending atomic.Int64`（同包测试使用）

- [ ] **Step 1: 改写测试**

在 `webhook/queue_test.go`：

1. `waitQueueIdle` 改为轮询 `q.pending.Load() == 0`（保留 2s 超时与失败信息）。
2. 现有 4 个用例的 Runner 改为 `func(ctx context.Context, path string) (string, error)`，`NewQueue(logDir, runner, fixedNow, Options{})`；断言与日志期望保持不变。
3. 新增：

```go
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
	q := NewQueue(t.TempDir(), func(context.Context, string) (string, error) {
		once.Do(func() { close(started) })
		<-release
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
	if err := q.Shutdown(context.Background()); err != nil {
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
```

辅助函数（放入测试文件）：

```go
func mustEnqueue(t *testing.T, q *Queue, script string) {
	t.Helper()
	if err := q.Enqueue(Task{Repo: "o/r", Logfile: "q.log", Commands: []string{script}}); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./webhook -run 'TestQueue|TestNewQueue' -count=1`
Expected: FAIL，编译错误（Runner 签名不匹配）或 `undefined: ErrQueueFull`。

- [ ] **Step 3: 实现队列核心**

`Queue` 结构：`tasks chan Task`、`mu sync.Mutex`、`closed bool`、`started bool`、`ctx context.Context`、`cancel context.CancelFunc`、`timeout time.Duration`、`logDir string`、`run Runner`、`now func() time.Time`、`pending atomic.Int64`、`wg sync.WaitGroup`。

常量：`defaultQueueCapacity = 100`、`defaultCommandTimeout = 10 * time.Minute`。`NewQueue` 对 `Capacity <= 0` 与 `CommandTimeout <= 0` 应用默认值，创建 `context.WithCancel(context.Background())`，**不立即启动 worker**。

并发关键逻辑按以下顺序实现：

```go
func (q *Queue) Enqueue(task Task) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return ErrQueueClosed
	}
	// 先计数再发送，避免 worker 极快完成导致 pending 变负
	q.pending.Add(1)
	select {
	case q.tasks <- task:
	default:
		q.pending.Add(-1)
		return ErrQueueFull
	}
	if !q.started {
		q.started = true
		q.wg.Add(1)
		go q.worker()
	}
	return nil
}

func (q *Queue) worker() {
	defer q.wg.Done()
	for task := range q.tasks {
		if q.ctx.Err() != nil {
			// 关闭预算已耗尽：记录并丢弃剩余任务，保证审计链完整
			q.appendLog(task.Logfile, "任务未执行：服务关闭")
			q.pending.Add(-1)
			continue
		}
		q.runTask(task)
		q.pending.Add(-1)
	}
}

func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.tasks)
	}
	q.mu.Unlock()
	done := make(chan struct{})
	go func() { q.wg.Wait(); close(done) }()
	select {
	case <-done:
		q.cancel()
		return nil
	case <-ctx.Done():
		q.cancel() // 中断在途命令
		<-done
		return ctx.Err()
	}
}
```

`runTask` 暂沿用现有日志文案（输出、`部署失败：%s %s`、`部署成功：%s`），Runner 调用改为 `q.run(q.ctx, abs)`；命令路径解析失败仍记日志并继续。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./webhook -count=1 && go test -race ./webhook -count=1`
Expected: PASS（`TestQueueShutdownLogsDiscardedTasks` 依赖 Step 3 的丢弃日志）。

- [ ] **Step 5: 提交**

```bash
git add webhook/queue.go webhook/queue_test.go
git commit -m "feat(webhook): 队列支持容量上限与优雅关闭"
```

---

### Task 4: 命令超时、WaitDelay 与日志目录创建

**Files:**
- Modify: `webhook/queue.go`
- Test: `webhook/queue_test.go`

**Interfaces:**
- Consumes: Task 3 的 `Options.CommandTimeout`、`Queue.ctx`、`Queue.run`。
- Produces: 未导出 `func newShellRunner() Runner`（默认 runner，`WaitDelay = 2s`）；`runTask` 三类结果日志；`appendLog` 自动创建日志文件父目录。

- [ ] **Step 1: 写失败测试**

追加到 `webhook/queue_test.go`：

```go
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
```

imports 增加 `os/exec`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./webhook -run 'TestQueueCommandTimeout|TestQueueShutdownLogsInterrupted|TestQueueCreatesLogFileSubdirectory|TestShellRunner' -count=1`
Expected: FAIL，缺少「部署超时」「部署中断」日志、子目录写入失败或 `undefined: newShellRunner`。

- [ ] **Step 3: 实现**

1. 常量 `commandWaitDelay = 2 * time.Second`；默认 Runner 改为 `newShellRunner()`：`exec.CommandContext(ctx, "sh", absPath)`，设置 `cmd.WaitDelay = commandWaitDelay`，返回 `CombinedOutput`。
2. `runTask` 每条命令创建 `ctx, cancel := context.WithTimeout(q.ctx, q.timeout)`，调用 `q.run(ctx, abs)` 后**先**记录 `timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)`，再 `cancel()`（`cancel` 会把 `ctx.Err()` 变为 `context.Canceled`，必须先取样）；按顺序判定并记录：
   - 先记 `%s执行结果：%s`（现有格式）；
   - `ctx.Err() == context.DeadlineExceeded` → `部署超时（超过 %s）：%s`（`q.timeout` 与路径）；
   - `q.ctx.Err() != nil` → `部署中断：服务关闭 %s`；
   - 其他错误 → 现有 `部署失败：%s %s`；成功 → `部署成功：%s`。
   - 命令间检查 `q.ctx.Err() != nil` 时停止任务剩余命令。
3. `appendLog` 改为 `os.MkdirAll(filepath.Dir(path), 0o755)`（先算出 `path := filepath.Join(q.logDir, logfile)`）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./webhook -count=1 && go test -race ./webhook -count=1`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add webhook/queue.go webhook/queue_test.go
git commit -m "feat(webhook): 命令超时、WaitDelay 与日志目录创建"
```

---

### Task 5: Handler 接入配置快照与入队失败响应

**Files:**
- Modify: `controller.go`（`webhookEnqueuer`、`webhookConfigs`、`Webhook` handler；imports 增加 `context`）
- Test: `main_test.go`

**Interfaces:**
- Consumes: Task 1 `NewStore`/`Reload`/`Get`，Task 3 `Enqueue` 返回值与 `ErrQueueFull`/`ErrQueueClosed`。
- Produces:
  - `type webhookEnqueuer interface { Enqueue(task webhook.Task) error; Shutdown(ctx context.Context) error }`
  - 包级 `var webhookConfigs = webhook.NewStore()`
  - 入队失败映射：`ErrQueueFull` → 429；其他 → 503。

- [ ] **Step 1: 更新测试**

在 `main_test.go`：

1. `fakeWebhookEnqueuer` 增加 `err error` 字段；`Enqueue` 返回 `error`（`err` 非空时直接返回），`Shutdown(context.Context) error { return nil }`。
2. `setupWebhookTestWithConfig` 备份并重置 `webhookConfigs = webhook.NewStore()`，`t.Cleanup` 恢复。
3. 新增：

```go
func TestWebhookReturnsTooManyRequestsWhenQueueFull(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	fake.err = webhook.ErrQueueFull
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookReturnsServiceUnavailableWhenQueueClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	fake.err = webhook.ErrQueueClosed
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookKeepsLastGoodConfigWhenReloadFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	r := newRouter()
	body := `{"repository":{"full_name":"owner/repo"}}`
	headers := map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	}
	if w := postWebhook(r, body, headers); w.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", w.Code, w.Body.String())
	}
	if err := os.WriteFile(*webhookConfigPath, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := postWebhook(r, body, headers); w.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(fake.tasks) != 2 {
		t.Fatalf("tasks = %d, want 2 (snapshot must survive broken config)", len(fake.tasks))
	}
}

func TestWebhookQueuesDuplicatePushTwice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	body := `{"repository":{"full_name":"owner/repo"}}`
	headers := map[string]string{
		"Content-Type":      "application/json",
		"X-Gitea-Event":     "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	}
	for i := 0; i < 2; i++ {
		if w := postWebhook(newRouter(), body, headers); w.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
		}
	}
	if len(fake.tasks) != 2 {
		t.Fatalf("tasks = %d, want 2 (duplicate delivery is not deduplicated)", len(fake.tasks))
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test . -run 'TestWebhook(ReturnsTooMany|ReturnsServiceUnavailable|KeepsLastGood|QueuesDuplicate)' -count=1`
Expected: FAIL，编译错误（fake 未实现新接口 / `webhookConfigs` 未定义）。

- [ ] **Step 3: 实现**

`controller.go`：

1. 接口改为含返回值的 `Enqueue` 与 `Shutdown(ctx)`；包级默认队列 `webhook.NewQueue("logs", nil, nil, webhook.Options{})`。
2. 新增 `var webhookConfigs = webhook.NewStore()`。
3. handler 中配置加载段落替换为：

```go
if err := webhookConfigs.Reload(*webhookConfigPath); err != nil {
	log.Println("重载 webhook 配置失败，沿用上一份快照:", err)
}
cfg, ok := webhookConfigs.Get()
if !ok {
	log.Println("加载 webhook 配置失败:", *webhookConfigPath)
	respondError(c, http.StatusInternalServerError, localize(c, "加载 webhook 配置失败", "Failed to load webhook configuration"))
	return
}
```

4. 入队段落：

```go
if err := webhookTasks.Enqueue(webhook.Task{Repo: event.Repo, Logfile: repoConf.Logfile, Commands: repoConf.Commands}); err != nil {
	if errors.Is(err, webhook.ErrQueueFull) {
		respondError(c, http.StatusTooManyRequests, localize(c, "部署队列已满，请稍后重试", "Deploy queue is full; please retry later"))
	} else {
		respondError(c, http.StatusServiceUnavailable, localize(c, "服务正在关闭，暂不接收部署任务", "Service is shutting down; deployment tasks are not accepted"))
	}
	return
}
respondOK(c, localize(c, "已接收部署任务", "Deployment task queued"), nil)
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./... -count=1`
Expected: PASS（含既有 webhook 用例）。

- [ ] **Step 5: 提交**

```bash
git add controller.go main_test.go
git commit -m "feat(webhook): 接入配置快照与入队失败响应"
```

---

### Task 6: 进程优雅退出与启动配置校验

**Files:**
- Modify: `app.go`（imports 增加 `errors`、`os/signal`、`syscall`、`time`、`tool-gin/webhook`）
- Test: `main_test.go`

**Interfaces:**
- Consumes: Task 1 `Store`、Task 3 `Queue.Shutdown`、Task 5 `webhookTasks`/`webhookConfigs`。
- Produces:
  - flag `-webhook-timeout`（默认 `10m`）
  - `const readHeaderTimeout = 10 * time.Second`、`const shutdownTimeout = 30 * time.Second`
  - `func newHTTPServer(addr string, handler http.Handler) *http.Server`

- [ ] **Step 1: 写失败测试**

在 `main_test.go` 追加：

```go
func TestNewHTTPServerSetsReadHeaderTimeout(t *testing.T) {
	srv := newHTTPServer(":0", http.NotFoundHandler())
	if srv.Addr != ":0" {
		t.Fatalf("Addr = %q", srv.Addr)
	}
	if srv.ReadHeaderTimeout != readHeaderTimeout {
		t.Fatalf("ReadHeaderTimeout = %s, want %s", srv.ReadHeaderTimeout, readHeaderTimeout)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test . -run TestNewHTTPServerSetsReadHeaderTimeout -count=1`
Expected: FAIL，`undefined: newHTTPServer`。

- [ ] **Step 3: 实现**

`app.go`：

1. 新增 flag：

```go
var webhookTimeout = flag.Duration("webhook-timeout", 10*time.Minute, "webhook 单条部署命令超时时间")
```

2. 新增常量与 helper：

```go
const (
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 30 * time.Second
)

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: readHeaderTimeout}
}
```

3. `run()` 改为：

```go
addr := Port() // 解析 flag，必须在读取 webhookTimeout 之前
if *webhookTimeout <= 0 {
	log.Fatalf("启动参数无效: -webhook-timeout 必须 > 0（当前 %s）", *webhookTimeout)
}
webhookTasks = webhook.NewQueue("logs", nil, nil, webhook.Options{CommandTimeout: *webhookTimeout})
if err := webhookConfigs.Reload(*webhookConfigPath); err != nil {
	log.Println("加载 webhook 配置失败（收到请求时会重试）:", err)
} else if cfg, ok := webhookConfigs.Get(); ok {
	log.Println("webhook 已加载仓库:", cfg.RepoNames())
}
// 现有 reptile / OCR 初始化保持不变
srv := newHTTPServer(addr, newRouter())
errCh := make(chan error, 1)
go func() { errCh <- srv.ListenAndServe() }()
log.Printf("service starting... %s", addr)
sigCh := make(chan os.Signal, 1)
signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
select {
case err := <-errCh:
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
case sig := <-sigCh:
	log.Printf("收到信号 %s，开始优雅退出", sig)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Println("HTTP 服务关闭超时:", err)
	}
	if err := webhookTasks.Shutdown(shutdownCtx); err != nil {
		log.Println("部署任务未在期限内完成:", err)
	}
}
```

移除 `router.Run(Port())` 调用；`newRouter()` 不变。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./... -count=1 && go vet ./...`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add app.go main_test.go
git commit -m "feat(webhook): 优雅退出与启动配置校验"
```

---

### Task 7: 文档更新与全量验证

**Files:**
- Modify: `README.md`（「Webhook 自动部署」与启动参数段落）

**Interfaces:**
- Consumes: 前六个任务的行为。
- Produces: 与实现一致的 README。

- [ ] **Step 1: 更新 README**

在「Webhook 自动部署」补充：

- 配置每次请求热加载，加载失败沿用上一份快照；启动时尝试加载并打印仓库列表。
- `logfile` 默认 `webhook.log`，允许相对子目录（如 `team/deploy.log`），禁止绝对路径、盘符与 `..`。
- 每条部署命令默认 10 分钟超时，可通过 `-webhook-timeout` 调整。
- 部署队列容量 100，满时返回 429；服务关闭中返回 503。
- 收到 `SIGINT`/`SIGTERM` 后先关闭 HTTP（含在途请求），再排空部署队列，共享 30s 预算。

- [ ] **Step 2: 全量验证**

Run:

```bash
gofmt -l .
go vet ./...
go build ./...
go test -count=1 ./...
go test -race ./webhook -count=1
```

Expected: `gofmt -l .` 无输出；其余命令全部通过且不访问外网。

- [ ] **Step 3: 提交**

```bash
git add README.md
git commit -m "docs(webhook): 补充部署可靠性说明"
```
