# 合并 webhook-go 自动部署能力实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 `webhook-go` 的 Git push webhook 自动部署能力并入 tool-gin，提供 `POST /webhook` 端点与 `webhook/` 纯逻辑包。

**Architecture:** `webhook/` 纯包负责配置加载、事件/签名校验、载荷解析、串行任务队列与日志写入，不依赖 Gin；根包 `controller.go` 的 `Webhook` handler 只做参数校验、响应与入队，`app.go` 注册路由与 `-webhook-config` 参数。所有依赖（命令执行器、时钟、配置路径、队列）均可注入，测试离线运行。

**Tech Stack:** Go 1.27、Gin、标准库 `crypto/hmac`、`os/exec`、`sync`、`testing` + `httptest`。

**Spec:** `docs/superpowers/specs/2026-12-30-webhook-merge-design.md`

## Global Constraints

- 纯算法/逻辑不依赖 Gin，放 `webhook/`；handler 只做参数校验与响应，统一使用 `respondOK`/`respondError`；参数错误 400、上游/内部错误 500（另有本设计指定的 401/404/413）。
- 所有测试必须离线运行，外部依赖通过包级变量或函数参数注入，不访问外网。
- 不新增第三方依赖，全部标准库实现。
- 禁止在包级 `init` 中访问网络或启动常驻定时任务；队列 worker 只在 `Enqueue` 时启动。
- 共享可变状态加锁；签名比较使用 `hmac.Equal`。
- 注释遵循项目规范：文件注释、方法注释说明每个形参、关键分支行内注释；注释禁止引用文档章节号。
- 提交信息使用 Conventional Commits，不添加 `Co-Authored-By`。
- 每个任务结束前运行对应包的测试；最后一个任务运行 `gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`。

## Review Focus

- 非 `push` 事件即使签名正确也必须拒绝且不入队。
- `Content-Type` 带参数（如 `application/json; charset=utf-8`）或空 Content-Type（按表单解析 `payload`）必须正确识别。
- 同一仓库连续/并发入队多个任务时一个都不能丢，且按 FIFO 顺序串行执行。
- 某条命令失败后继续执行后续命令、进程不退出，并把失败写入日志。
- 非法载荷、缺失/非法配置、未知仓库、错误或格式异常的签名必须返回对应错误且不 panic、不入队。

---

### Task 1: webhook 配置加载

**Files:**
- Create: `webhook/config.go`
- Test: `webhook/config_test.go`

**Interfaces:**
- Consumes: 无
- Produces:
  - `type RepositoryConfig struct { Secret string `json:"secret"`; Logfile string `json:"logfile"`; Commands []string `json:"commands"` }`
  - `type Config struct { Repositories map[string]RepositoryConfig `json:"repositories"` }`
  - `func LoadConfig(path string) (Config, error)`：读取 JSON、校验每个仓库 `secret` 非空且 `commands` 非空，`logfile` 为空时填默认值 `"webhook.log"`。

- [ ] **Step 1: Write the failing test**

`webhook/config_test.go`：

```go
package webhook

import (
	"os"
	"path/filepath"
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./webhook/ -run TestLoadConfig -v`
Expected: FAIL（`LoadConfig` 未定义，编译失败）

- [ ] **Step 3: Implement `webhook/config.go`**

包注释说明配置结构与校验规则；实现 `LoadConfig(path string) (Config, error)`，用 `os.ReadFile` + `json.Unmarshal`，遍历 `cfg.Repositories` 校验 `strings.TrimSpace(repo.Secret) != ""`、`len(repo.Commands) > 0`，不合法返回带仓库名的错误；`repo.Logfile == ""` 时设为 `"webhook.log"` 并写回 map。

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./webhook/ -run TestLoadConfig -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add webhook/config.go webhook/config_test.go
git commit -m "feat(webhook): 添加 webhook 配置加载与校验"
```

---

### Task 2: 事件、签名校验与载荷解析

**Files:**
- Create: `webhook/verify.go`
- Create: `webhook/payload.go`
- Test: `webhook/verify_test.go`
- Test: `webhook/payload_test.go`

**Interfaces:**
- Consumes: 无
- Produces:
  - `func VerifyEvent(header http.Header, event string) bool`：依次取 `X-Gitea-Event`、`X-Gogs-Event`、`X-GitHub-Event`（前者为空才看下一个），等于 `event` 返回 true。
  - `func VerifySignature(header http.Header, body []byte, secret string) bool`：
    - `X-Hub-Signature-256` 非空 → 要求 `sha256=<hex>` 形式校验 HMAC-SHA256，失败即返回 false（不再回退）；
    - 否则 `X-Hub-Signature` 非空 → 要求 `sha1=<hex>` 形式校验 HMAC-SHA1；
    - 否则 `X-Gitea-Signature` 非空 → 纯 hex 校验 HMAC-SHA256；
    - 否则 `X-Gogs-Signature` 非空 → 纯 hex 校验 HMAC-SHA256；
    - 都没有或格式异常返回 false，比较一律用 `hmac.Equal`。
  - `func ParsePushPayload(contentType string, body []byte) (string, error)`：
    - `mime.ParseMediaType` 解析 Content-Type；类型为 `application/json` 时直接解析 body；类型为空或 `application/x-www-form-urlencoded` 时取表单字段 `payload` 再解析 JSON；其他类型返回错误；
    - 解析 `{"repository":{"full_name": "..."}}`，`full_name` 缺失/为空/类型不对返回错误；成功返回仓库 `full_name`。

- [ ] **Step 1: Write the failing tests**

`webhook/verify_test.go`（辅助函数名 `macHex`、表驱动）：

```go
package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"net/http"
	"testing"
)

func macHex(newHash func() hash.Hash, secret, body string) string {
	mac := hmac.New(newHash, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyEvent(t *testing.T) {
	cases := []struct {
		name   string
		header http.Header
		want   bool
	}{
		{"gitea push", http.Header{"X-Gitea-Event": {"push"}}, true},
		{"gogs push", http.Header{"X-Gogs-Event": {"push"}}, true},
		{"github push", http.Header{"X-GitHub-Event": {"push"}}, true},
		{"gitea issues", http.Header{"X-Gitea-Event": {"issues"}}, false},
		{"gitea wins over github", http.Header{"X-Gitea-Event": {"issues"}, "X-GitHub-Event": {"push"}}, false},
		{"missing headers", http.Header{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifyEvent(tc.header, "push"); got != tc.want {
				t.Fatalf("VerifyEvent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestVerifySignature(t *testing.T) {
	const secret = "s3cret"
	const body = `{"ref":"refs/heads/master"}`
	sha256Hex := macHex(sha256.New, secret, body)
	sha1Hex := macHex(sha1.New, secret, body)
	cases := []struct {
		name   string
		header http.Header
		want   bool
	}{
		{"github sha256", http.Header{"X-Hub-Signature-256": {"sha256=" + sha256Hex}}, true},
		{"github sha1 fallback", http.Header{"X-Hub-Signature": {"sha1=" + sha1Hex}}, true},
		{"github wrong signature", http.Header{"X-Hub-Signature-256": {"sha256=" + macHex(sha256.New, "other", body)}}, false},
		{"github sha256 takes precedence", http.Header{"X-Hub-Signature-256": {"sha256=bad"}, "X-Hub-Signature": {"sha1=" + sha1Hex}}, false},
		{"github prefix mismatch", http.Header{"X-Hub-Signature-256": {"sha1=" + sha1Hex}}, false},
		{"github malformed no equals", http.Header{"X-Hub-Signature": {sha1Hex}}, false},
		{"gitea", http.Header{"X-Gitea-Signature": {sha256Hex}}, true},
		{"gogs", http.Header{"X-Gogs-Signature": {sha256Hex}}, true},
		{"gitea wrong secret", http.Header{"X-Gitea-Signature": {macHex(sha256.New, "other", body)}}, false},
		{"no headers", http.Header{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.header, []byte(body), secret); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
```

`webhook/payload_test.go`：

```go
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./webhook/ -run "TestVerify|TestParsePushPayload" -v`
Expected: FAIL（`VerifyEvent` 等未定义）

- [ ] **Step 3: Implement `webhook/verify.go` 与 `webhook/payload.go`**

`verify.go`：`VerifyEvent` 按 Gitea → Gogs → GitHub 优先取第一个非空事件头；`VerifySignature` 按上述优先顺序，用 `strings.Cut(sig, "=")` 校验 GitHub 前缀，内部统一走 `verifyPlainSignature(gotHex string, newHash func() hash.Hash, body []byte, secret string) bool`，用 `hmac.New` 计算期望 hex 并 `hmac.Equal([]byte(gotHex), []byte(expected))`。

`payload.go`：`pushPayload` 结构体含 `Repository struct{ FullName string `json:"full_name"` }`；`ParsePushPayload` 用 `mime.ParseMediaType`（空 Content-Type 不走解析直接按表单处理），分支解析后 `json.Unmarshal` 并校验 `full_name != ""`。包内错误用 `fmt.Errorf` 描述原因即可，handler 统一映射为 400。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./webhook/ -run "TestVerify|TestParsePushPayload" -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add webhook/verify.go webhook/payload.go webhook/verify_test.go webhook/payload_test.go
git commit -m "feat(webhook): 添加事件、签名校验与载荷解析"
```

---

### Task 3: 串行任务队列与日志

**Files:**
- Create: `webhook/queue.go`
- Test: `webhook/queue_test.go`

**Interfaces:**
- Consumes: 无
- Produces:
  - `type Task struct { Repo string; Logfile string; Commands []string }`
  - `type Runner func(scriptPath string) (output string, err error)`
  - `func NewQueue(logDir string, run Runner, now func() time.Time) *Queue`：`run == nil` 时默认用 `exec.Command("sh", path).CombinedOutput()`；`now == nil` 时用 `time.Now`。
  - `func (q *Queue) Enqueue(task Task)`：加锁入队，若当前无 worker 则置 `running = true` 并启动一个 goroutine 串行消费；队列空时 worker 置 `running = false` 退出。
  - 执行语义：按 `Commands` 顺序取 `filepath.Abs` 后调用 runner；每条命令都写日志到 `filepath.Join(logDir, task.Logfile)`（行格式 `[2006-01-02 15:04:05]<内容>\n`，文件追加、权限 0600，目录 0755 自动创建），内容依次为 `"<abs>执行结果：<output>"`；成功写 `"部署成功：<abs>"`，失败写 `"部署失败：<abs> <err>"` 并继续后续命令；`filepath.Abs` 失败写 `"部署失败：<err>"` 并继续。

- [ ] **Step 1: Write the failing test**

`webhook/queue_test.go`：

```go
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./webhook/ -run TestQueue -v`
Expected: FAIL（`NewQueue` 未定义）

- [ ] **Step 3: Implement `webhook/queue.go`**

按 Interfaces 实现：`Queue` 含 `mu sync.Mutex`、`pending []Task`、`running bool`、`logDir string`、`run Runner`、`now func() time.Time`；`worker` 每轮加锁取队首（取出后立即释放锁再执行，避免长命令阻塞入队）；`appendLog` 负责建目录、追加日志，I/O 失败用 `log.Println` 记录不中断队列。

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./webhook/ -run TestQueue -v`（可加 `-race` 验证并发）
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add webhook/queue.go webhook/queue_test.go
git commit -m "feat(webhook): 添加串行任务队列与文件日志"
```

---

### Task 4: handler、路由、示例配置与忽略规则

**Files:**
- Create: `config/webhook.example.json`
- Modify: `app.go`（新增 `-webhook-config` 参数变量与 `POST /webhook` 路由）
- Modify: `controller.go`（新增 `Webhook` handler 与入队 seam）
- Modify: `main_test.go`（handler 离线测试）
- Modify: `.gitignore`（忽略 `config/webhook.json` 与 `logs/`）

**Interfaces:**
- Consumes: `webhook.LoadConfig`、`webhook.VerifyEvent`、`webhook.VerifySignature`、`webhook.ParsePushPayload`、`webhook.Task`、`webhook.NewQueue`（Task 1–3）。
- Produces:
  - `app.go`：`var webhookConfigPath = flag.String("webhook-config", "config/webhook.json", "webhook 配置文件路径")`；`router.POST("/webhook", Webhook)`。
  - `controller.go`：
    - `var webhookMaxBody int64 = 10 << 20`
    - `type webhookEnqueuer interface { Enqueue(task webhook.Task) }`
    - `var webhookTasks webhookEnqueuer = webhook.NewQueue("logs", nil, nil)`
    - `func Webhook(c *gin.Context)`：事件校验（失败 400）→ `http.MaxBytesReader` 读体（`*http.MaxBytesError` 返回 413，其他读错误 400）→ `ParsePushPayload`（失败 400）→ `LoadConfig`（失败记录日志并 500）→ 查仓库（不存在 404）→ `VerifySignature`（失败 401）→ 入队并 `respondOK(c, localize(c, "已接收部署任务", "Deployment task queued"), nil)`。

- [ ] **Step 1: Write the failing tests**

在 `main_test.go` 末尾追加（import 需补 `crypto/hmac`、`crypto/sha256`、`encoding/hex`、`tool-gin/webhook`）：

```go
type fakeWebhookEnqueuer struct {
	tasks []webhook.Task
}

func (f *fakeWebhookEnqueuer) Enqueue(task webhook.Task) {
	f.tasks = append(f.tasks, task)
}

func setupWebhookTest(t *testing.T) *fakeWebhookEnqueuer {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "webhook.json")
	content := `{"repositories":{"owner/repo":{"secret":"s3cret","logfile":"repo.log","commands":["deploy.sh"]}}}`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	oldPath := *webhookConfigPath
	*webhookConfigPath = cfgPath
	oldTasks := webhookTasks
	fake := &fakeWebhookEnqueuer{}
	webhookTasks = fake
	t.Cleanup(func() {
		*webhookConfigPath = oldPath
		webhookTasks = oldTasks
	})
	return fake
}

func webhookSHA256Hex(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func postWebhook(r *gin.Engine, body string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestWebhookQueuesTaskOnValidPush(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	r := newRouter()
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(r, body, map[string]string{
		"Content-Type":     "application/json",
		"X-Gitea-Event":    "push",
		"X-Gitea-Signature": webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if len(fake.tasks) != 1 {
		t.Fatalf("tasks = %#v", fake.tasks)
	}
	task := fake.tasks[0]
	if task.Repo != "owner/repo" || task.Logfile != "repo.log" || len(task.Commands) != 1 || task.Commands[0] != "deploy.sh" {
		t.Fatalf("unexpected task: %#v", task)
	}
}

func TestWebhookAcceptsGitHubSHA256(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":       "application/json; charset=utf-8",
		"X-GitHub-Event":     "push",
		"X-Hub-Signature-256": "sha256=" + webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusOK || len(fake.tasks) != 1 {
		t.Fatalf("status = %d, tasks = %d", w.Code, len(fake.tasks))
	}
}

func TestWebhookAcceptsFormPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := setupWebhookTest(t)
	body := url.Values{"payload": {`{"repository":{"full_name":"owner/repo"}}`}}.Encode()
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":      "application/x-www-form-urlencoded",
		"X-Gogs-Event":      "push",
		"X-Gogs-Signature":  webhookSHA256Hex("s3cret", body),
	})
	if w.Code != http.StatusOK || len(fake.tasks) != 1 {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookRejectsInvalidRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"repository":{"full_name":"owner/repo"}}`
	cases := []struct {
		name       string
		body       string
		headers    map[string]string
		wantStatus int
	}{
		{
			name:       "unsupported event",
			body:       body,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "issues", "X-Gitea-Signature": webhookSHA256Hex("s3cret", body)},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid json",
			body:       `{`,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "push", "X-Gitea-Signature": webhookSHA256Hex("s3cret", `{`)},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unsupported content type",
			body:       body,
			headers:    map[string]string{"Content-Type": "text/plain", "X-Gitea-Event": "push", "X-Gitea-Signature": webhookSHA256Hex("s3cret", body)},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unknown repository",
			body:       `{"repository":{"full_name":"other/repo"}}`,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "push"},
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "bad signature",
			body:       body,
			headers:    map[string]string{"Content-Type": "application/json", "X-Gitea-Event": "push", "X-Gitea-Signature": "bad"},
			wantStatus: http.StatusUnauthorized,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := setupWebhookTest(t)
			w := postWebhook(newRouter(), tc.body, tc.headers)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s", w.Code, tc.wantStatus, w.Body.String())
			}
			if len(fake.tasks) != 0 {
				t.Fatalf("task should not be queued: %#v", fake.tasks)
			}
		})
	}
}

func TestWebhookReturnsInternalErrorWhenConfigMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupWebhookTest(t)
	*webhookConfigPath = filepath.Join(t.TempDir(), "missing.json")
	body := `{"repository":{"full_name":"owner/repo"}}`
	w := postWebhook(newRouter(), body, map[string]string{
		"Content-Type":  "application/json",
		"X-Gitea-Event": "push",
	})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestWebhookRejectsOversizedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupWebhookTest(t)
	oldMax := webhookMaxBody
	webhookMaxBody = 8
	t.Cleanup(func() { webhookMaxBody = oldMax })
	w := postWebhook(newRouter(), `0123456789`, map[string]string{
		"Content-Type":  "application/json",
		"X-Gitea-Event": "push",
	})
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test . -run TestWebhook -v`
Expected: FAIL（`webhookConfigPath`、`webhookTasks`、`Webhook` 未定义）

- [ ] **Step 3: Implement handler、路由与配置文件**

- `controller.go`：import 增加 `"tool-gin/webhook"`；按 Interfaces 实现 `webhookMaxBody`、`webhookEnqueuer`、`webhookTasks` 与 `Webhook`。配置加载错误用 `log.Println("加载 webhook 配置失败:", err)` 记录后返回 500；所有文案走 `localize`（中文/英文成对）。
- `app.go`：新增 `webhookConfigPath` flag 变量（包级变量在 `Port()` 的 `flag.Parse()` 时一并解析）；`newRouter()` 注册 `router.POST("/webhook", Webhook)`。
- 创建 `config/webhook.example.json`：

```json
{
  "repositories": {
    "owner/repo": {
      "secret": "webhook 中设置的 secret",
      "logfile": "repo.log",
      "commands": [
        "scripts/deploy.sh"
      ]
    }
  }
}
```

- `.gitignore` 追加：

```
# webhook 配置文件（含 secret）与运行日志
/config/webhook.json
/logs/
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test . -run TestWebhook -v`
Expected: PASS（全部子测试通过）

- [ ] **Step 5: Commit**

```bash
git add app.go controller.go main_test.go config/webhook.example.json .gitignore
git commit -m "feat(webhook): 接入 /webhook 路由与配置"
```

---

### Task 5: 文档更新与全量验证

**Files:**
- Modify: `README.md`

**Interfaces:**
- Consumes: 前四个任务的全部功能与路由。
- Produces: 无。

- [ ] **Step 1: 更新 `README.md`**

- 功能列表新增一条：**Webhook 自动部署**：`POST /webhook` 接收 GitHub / Gitea / Gogs 的 push webhook，校验 HMAC 签名后按 `config/webhook.json` 顺序执行部署脚本并记录日志。
- 新增「Webhook 自动部署」配置小节：配置路径默认 `config/webhook.json`（`-webhook-config` 可覆盖），示例见 `config/webhook.example.json`；日志位于 `logs/`；每次请求重新读取配置。
- 项目结构清单加入 `webhook/` 一行。

- [ ] **Step 2: 运行全量验证**

Run:
```bash
gofmt -l .
go vet ./...
go build ./...
go test -count=1 ./...
```
Expected: `gofmt -l .` 无输出；`go vet`、`go build` 成功；`go test` 全部通过且不访问外网。

- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs(readme): 补充 webhook 自动部署说明"
```
