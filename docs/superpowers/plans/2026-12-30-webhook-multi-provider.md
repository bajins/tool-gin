# Webhook 多平台支持实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 `POST /webhook` 自动识别并支持 GitHub、Gitea、Gogs、Forgejo、GitLab、Gitee、Bitbucket Cloud、Bitbucket Data Center、Azure DevOps、CODING 共 10 个平台的 push webhook，并按平台完成验签。

**Architecture:** `webhook/` 包新增 `Provider` 与平台识别，`ParsePush` 统一完成载荷解码、平台识别、事件判定与仓库键提取，`VerifySignature(provider, ...)` 按平台验签；`controller.go` 的 `Webhook` handler 只负责读体、调用新 API、统一响应与入队。全流程单端点、无新增依赖、测试离线。

**Tech Stack:** Go 1.27、标准库（`crypto/hmac`、`crypto/sha1`、`crypto/sha256`、`crypto/subtle`、`encoding/base64`、`net/http`、`testing`）。

**Spec:** `docs/superpowers/specs/2026-12-30-webhook-multi-provider-design.md`

## Global Constraints

- 单端点 `POST /webhook`；状态码：参数/平台/事件/载荷错误 400、签名失败 401、仓库未配置或 `provider` 不匹配 404、请求体超限 413、配置加载/内部错误 500、成功 200。
- 平台名固定为：`github`、`gitea`、`gogs`、`forgejo`、`gitlab`、`gitee`、`bitbucket`、`bitbucket-server`、`azuredevops`、`coding`；`provider` 可为空（自动识别），非空时必须合法且与识别结果一致。
- `secret` 必填非空；`username` 可选，仅 Azure DevOps 使用；`logfile` 缺省 `webhook.log`；`commands` 必填非空。
- 所有签名/令牌比较使用 `hmac.Equal` 或 `crypto/subtle.ConstantTimeCompare`；签名必须基于原始请求体。
- 请求体上限 10 MiB；Gitee 签名模式使用毫秒时间戳且与请求时间差不超过 1 小时。
- `webhook/` 纯包不依赖 Gin、仅标准库；handler 只做校验、响应与入队；禁止包级 `init` 启动常驻任务。
- 测试必须离线运行；配置路径、队列、时间通过包级变量或参数注入。
- 注释遵循项目规范（文件注释、方法注释说明每个形参、关键分支行内注释，禁止章节号引用）。
- 提交信息使用 Conventional Commits，不添加 `Co-Authored-By`。
- 每个任务结束运行其范围测试；最后运行 `gofmt -l .`（已知既有 CRLF 检出文件 `html2pdf/plutoprint_test.go` 除外）、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`。

## Review Focus

- Forgejo 同时携带 `X-Forgejo-*` 与 `X-Gitea-*` 时优先自身头；自身签名错误不得回退到兼容头。
- Gitee 签名模式的毫秒时间戳、±1 小时窗口、原始与 URL 编码 Base64 token 的判定；密码模式必须也可用。
- Azure DevOps Basic Auth：密码必验、`username` 配置后必验、畸形/缺失头拒绝。
- 平台识别歧义：`X-Event-Key` 的 `repo:push` / `repo:refs_changed`、无事件头时的 `eventType`、未知平台返回 400。
- 跨平台请求头混用或 `provider` 配置不匹配时不得通过验签/不得入队。
- 非 push 事件（GitLab `Tag Push Hook`、Gitee ping、GitHub ping、Bitbucket 其他事件、ADO 其他 `eventType`）一律 400。

---

### Task 1: Provider 模型与配置校验

**Files:**
- Create: `webhook/provider.go`
- Modify: `webhook/config.go`
- Test: `webhook/provider_test.go`
- Test: `webhook/config_test.go`

**Interfaces:**
- Consumes: 现有 `headerFirstValue(header http.Header, name string) string`（`webhook/verify.go`）。
- Produces:
  - `type Provider string` 及常量：`ProviderGitHub`、`ProviderGitea`、`ProviderGogs`、`ProviderForgejo`、`ProviderGitLab`、`ProviderGitee`、`ProviderBitbucket`、`ProviderBitbucketServer`、`ProviderAzureDevOps`、`ProviderCoding`（值分别为 `github`、`gitea`、`gogs`、`forgejo`、`gitlab`、`gitee`、`bitbucket`、`bitbucket-server`、`azuredevops`、`coding`）。
  - `var ErrNotPush = errors.New("webhook: event is not push")`
  - `var ErrUnknownProvider = errors.New("webhook: unknown provider")`
  - `func parseProvider(name string) (Provider, bool)`：空名返回 `("", true)`；合法名返回值；非法名返回 `("", false)`。
  - `func detectProvider(header http.Header, payload map[string]any) (Provider, error)`：
    1. 按顺序检查头存在性 `X-Forgejo-Event` → `X-Gitea-Event` → `X-Gogs-Event` → `X-GitHub-Event` → `X-Gitlab-Event` → `X-Gitee-Event` → `X-Coding-Event`，命中返回对应 Provider（不判断事件值）；
    2. 否则 `X-Event-Key` 为 `repo:push` 返回 `ProviderBitbucket`，为 `repo:refs_changed` 返回 `ProviderBitbucketServer`，其他非空值返回 `ErrNotPush`；
    3. 否则 `payload["eventType"]` 为非空字符串时返回 `ProviderAzureDevOps`；
    4. 否则返回 `ErrUnknownProvider`。
  - `RepositoryConfig` 新增字段：`Provider string `json:"provider"``、`Username string `json:"username"``。
  - `LoadConfig` 对非空 `Provider` 调用 `parseProvider` 校验，非法值返回 `repository %q: unsupported provider %q` 错误。

- [ ] **Step 1: Write the failing tests**

`webhook/provider_test.go`：

```go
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
		{"azure devops", http.Header{}, map[string]any{"eventType": "git.push"}, ProviderAzureDevOps, nil},
		{"unknown", http.Header{}, map[string]any{}, "", ErrUnknownProvider},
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
```

在 `webhook/config_test.go` 追加：

```go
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./webhook/ -run "TestParseProvider|TestDetectProvider|TestLoadConfigProvider|TestLoadConfigRejectsUnknownProvider" -v`
Expected: FAIL（`Provider`、`parseProvider`、`detectProvider` 未定义，配置字段不存在）

- [ ] **Step 3: Implement `webhook/provider.go` 与配置字段**

按 Interfaces 实现；`detectProvider` 用 `headerFirstValue` 读取头，`payload` 可能为 nil。`provider.go` 文件注释说明识别优先级与两个哨兵错误。`config.go` 的结构体字段注释分别说明 `Provider`（可空，平台强制匹配）与 `Username`（仅 Azure DevOps Basic Auth 用户名）。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./webhook/ -run "TestParseProvider|TestDetectProvider|TestLoadConfig" -v`
Expected: PASS（含原有配置测试）

- [ ] **Step 5: Commit**

```bash
git add webhook/provider.go webhook/provider_test.go webhook/config.go webhook/config_test.go
git commit -m "feat(webhook): 添加平台识别模型与配置字段"
```

---

### Task 2: 统一管线与 GitHub/Gitea/Gogs/Forgejo

**Files:**
- Modify: `webhook/payload.go`
- Modify: `webhook/verify.go`
- Modify: `controller.go:585-641`
- Test: `webhook/payload_test.go`
- Test: `webhook/verify_test.go`
- Test: `main_test.go`（webhook 测试段）

**Interfaces:**
- Consumes: `Provider` 常量、`parseProvider`、`detectProvider`、`ErrNotPush`、`ErrUnknownProvider`、`RepositoryConfig`（Task 1）。
- Produces:
  - `type PushEvent struct { Provider Provider; Repo string }`
  - `func ParsePush(header http.Header, contentType string, body []byte) (PushEvent, error)`：解码 JSON / 表单 `payload` → 识别平台 → 判定 push → 提取仓库键；非 push 返回 `ErrNotPush`，未知平台返回 `ErrUnknownProvider`，载荷非法或仓库键缺失返回其他错误。
  - `func VerifySignature(provider Provider, header http.Header, body []byte, config RepositoryConfig, now time.Time) bool`（替换旧的三参数 `VerifySignature`）。
  - 内部函数：`decodePayload(contentType string, body []byte) (map[string]any, error)`、`isPushEvent(provider Provider, header http.Header, payload map[string]any) bool`、`repositoryName(provider Provider, payload map[string]any) (string, error)`、`nestedString(payload map[string]any, path ...string) string`、`constantTimeEqual(a, b string) bool`。
  - 本任务支持的事件判定与仓库键：
    - GitHub/Gitea/Gogs/Forgejo：事件头值 `push`；`repository.full_name`；
    - Forgejo 事件头优先 `X-Forgejo-Event`，缺失回退 `X-Gitea-Event`。
  - 本任务支持的签名：GitHub（`X-Hub-Signature-256: sha256=` → 回退 `X-Hub-Signature: sha1=`）、Gitea/Gogs（`X-*-Signature` 纯 hex HMAC-SHA256）、Forgejo（`X-Forgejo-Signature`，缺失回退 `X-Gitea-Signature`，纯 hex HMAC-SHA256）。
  - handler 改为：读体 → `ParsePush` → `LoadConfig` → 查仓库 → `provider` 非空且不匹配返回 404 → `VerifySignature` → 入队；错误映射沿用 Global Constraints。
  - 删除旧函数 `VerifyEvent`、`ParsePushPayload`、旧签名 `VerifySignature`。

- [ ] **Step 1: Write the failing tests**

`webhook/payload_test.go` 重写为（保留必要的辅助）：

```go
package webhook

import (
	"errors"
	"net/http"
	"net/url"
	"testing"
)

func TestParsePushCoreProviders(t *testing.T) {
	cases := []struct {
		name        string
		header      http.Header
		contentType string
		body        string
		want        PushEvent
		wantErr     error
	}{
		{"github", http.Header{"X-GitHub-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitHub, "owner/repo"}, nil},
		{"gitea", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitea, "owner/repo"}, nil},
		{"gogs form", http.Header{"X-Gogs-Event": {"push"}}, "application/x-www-form-urlencoded", url.Values{"payload": {`{"repository":{"full_name":"owner/repo"}}`}}.Encode(), PushEvent{ProviderGogs, "owner/repo"}, nil},
		{"forgejo", http.Header{"X-Forgejo-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderForgejo, "owner/repo"}, nil},
		{"forgejo gitea fallback header", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{"full_name":"owner/repo"}}`, PushEvent{ProviderGitea, "owner/repo"}, nil},
		{"github ping", http.Header{"X-GitHub-Event": {"ping"}}, "application/json", `{}`, PushEvent{}, ErrNotPush},
		{"unknown provider", http.Header{}, "application/json", `{}`, PushEvent{}, ErrUnknownProvider},
		{"unsupported content type", http.Header{"X-Gitea-Event": {"push"}}, "text/plain", `{}`, PushEvent{}, nil},
		{"missing full_name", http.Header{"X-Gitea-Event": {"push"}}, "application/json", `{"repository":{}}`, PushEvent{}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParsePush(tc.header, tc.contentType, []byte(tc.body))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if tc.want.Repo == "" {
				if err == nil {
					t.Fatalf("expected error, got %#v", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %#v, err %v, want %#v", got, err, tc.want)
			}
		})
	}
}
```

`webhook/verify_test.go` 重写为：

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
	"time"
)

func macHex(newHash func() hash.Hash, secret, body string) string {
	mac := hmac.New(newHash, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignatureCoreProviders(t *testing.T) {
	const secret = "s3cret"
	body := []byte(`{"repository":{"full_name":"owner/repo"}}`)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cfg := RepositoryConfig{Secret: secret}
	sha256Hex := macHex(sha256.New, secret, string(body))
	sha1Hex := macHex(sha1.New, secret, string(body))
	cases := []struct {
		name     string
		provider Provider
		header   http.Header
		want     bool
	}{
		{"github sha256", ProviderGitHub, http.Header{"X-Hub-Signature-256": {"sha256=" + sha256Hex}}, true},
		{"github sha1 fallback", ProviderGitHub, http.Header{"X-Hub-Signature": {"sha1=" + sha1Hex}}, true},
		{"github sha256 precedence", ProviderGitHub, http.Header{"X-Hub-Signature-256": {"sha256=bad"}, "X-Hub-Signature": {"sha1=" + sha1Hex}}, false},
		{"gitea", ProviderGitea, http.Header{"X-Gitea-Signature": {sha256Hex}}, true},
		{"gogs", ProviderGogs, http.Header{"X-Gogs-Signature": {sha256Hex}}, true},
		{"forgejo own", ProviderForgejo, http.Header{"X-Forgejo-Signature": {sha256Hex}}, true},
		{"forgejo gitea fallback", ProviderForgejo, http.Header{"X-Gitea-Signature": {sha256Hex}}, true},
		{"forgejo own invalid no fallback", ProviderForgejo, http.Header{"X-Forgejo-Signature": {"bad"}, "X-Gitea-Signature": {sha256Hex}}, false},
		{"cross platform header", ProviderGitHub, http.Header{"X-Hub-Signature": {"sha256=" + sha256Hex}}, false},
		{"missing", ProviderGitea, http.Header{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.provider, tc.header, body, cfg, now); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
```

`main_test.go`：把 `setupWebhookTest` 改为调用新增的 `setupWebhookTestWithConfig(t, content string)`；新增 Forgejo 成功用例；新增 `TestWebhookRejectsUnknownProvider`（无任何事件头、body `{}` → 400）与 `TestWebhookRejectsProviderMismatch`（配置 `"provider":"github"`，用 Gitea 头与合法签名请求同一仓库 → 404 且不入队）。现有 Gitea/GitHub/Gogs 成功与拒绝用例保持不变。

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./webhook/ . -run "TestParsePushCoreProviders|TestVerifySignatureCoreProviders|TestWebhook" -v`
Expected: FAIL（`ParsePush`、新签名未定义；旧测试引用被删除的函数导致编译失败）

- [ ] **Step 3: Implement payload/verify 重构与 handler 接入**

- `payload.go`：实现 `PushEvent`、`ParsePush`（顺序：`decodePayload` → `detectProvider` → `isPushEvent` → `repositoryName`）、`decodePayload`（沿用原 Content-Type 规则：`application/json` 直接解析、空或表单取 `payload`、其他报错；解码目标 `map[string]any`）、`isPushEvent`（本任务四平台：GitHub/Gitea/Gogs `... == "push"`，Forgejo 先 `X-Forgejo-Event` 后 `X-Gitea-Event`）、`repositoryName`（本任务 `repository.full_name`）、`nestedString`（按路径逐层取字符串）。
- `verify.go`：删除旧 `VerifyEvent`；`VerifySignature` 改为新签名，switch provider：GitHub/Gitea/Gogs/Forgejo 按上文；其他 provider 暂返回 false；新增 `constantTimeEqual`（`subtle.ConstantTimeCompare`）。保留 `headerFirstValue`、`cutSignature`、`verifyPlainSignature`。
- `controller.go`：按 Interfaces 改写 `Webhook`；删除旧事件预检；`ParsePush` 错误按 `errors.Is(err, webhook.ErrNotPush)` → 400「不支持的事件类型」、`ErrUnknownProvider` → 400「不支持的 webhook 平台」、其他 → 400「载荷解析失败」；provider 不匹配复用 404「仓库未配置」；验签传 `time.Now()`。
- 更新文件注释与 handler 注释，说明支持平台与处理顺序。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./webhook/ . -run "TestParsePush|TestVerifySignature|TestWebhook" -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add webhook/payload.go webhook/verify.go webhook/payload_test.go webhook/verify_test.go controller.go main_test.go
git commit -m "feat(webhook): 统一多平台解析管线并支持 GitHub/Gitea/Gogs/Forgejo"
```

---

### Task 3: GitLab、Gitee、Bitbucket Cloud、Bitbucket Data Center

**Files:**
- Modify: `webhook/payload.go`
- Modify: `webhook/verify.go`
- Test: `webhook/payload_test.go`
- Test: `webhook/verify_test.go`
- Test: `main_test.go`

**Interfaces:**
- Consumes: `ParsePush`、`VerifySignature`、`repositoryName`、`isPushEvent`、`constantTimeEqual`、`headerFirstValue`、`cutSignature`、`verifyPlainSignature`、`macHex`（Task 2）。
- Produces（扩展各 switch）：
  - 事件：GitLab `X-Gitlab-Event == "Push Hook"`；Gitee `X-Gitee-Event == "Push Hook"` 且 `X-Gitee-Ping != "true"`（大小写不敏感）；Bitbucket `X-Event-Key == "repo:push"`；Bitbucket Server `X-Event-Key == "repo:refs_changed"`。
  - 仓库键：GitLab `project.path_with_namespace`；Gitee `repository.full_name`，缺失时 `namespace`（字符串或 `namespace.path`）+ `/` + `path`（或 `name`）；Bitbucket `repository.full_name`；Bitbucket Server `repository.fullName`。
  - 签名：
    - GitLab：`X-Gitlab-Token` 与 `config.Secret` 常量时间等值；
    - Gitee：`X-Gitee-Token` 先按密码模式与 `secret` 等值；否则读 `X-Gitee-Timestamp`（毫秒）要求与 `now` 相差 ≤ `time.Hour`，计算 `base64(HMAC-SHA256(key=secret, msg=timestamp+"\n"+secret))`，token 等于原始 Base64 或 `url.QueryEscape(原始 Base64)` 时通过；
    - Bitbucket / Bitbucket Server：`X-Hub-Signature`（缺失时 `X-Hub-Signature-256`）为 `sha256=<hex>` HMAC-SHA256。

- [ ] **Step 1: Write the failing tests**

在 `webhook/payload_test.go` 追加表驱动用例（`TestParsePushGitLabGiteeBitbucket`），断言：

| 用例 | 请求头 | 载荷 | 期望 |
|---|---|---|---|
| gitlab | `X-Gitlab-Event: Push Hook` | `{"project":{"path_with_namespace":"group/sub/repo"}}` | `{ProviderGitLab, "group/sub/repo"}` |
| gitlab tag | `X-Gitlab-Event: Tag Push Hook` | 同上 | `ErrNotPush` |
| gitee | `X-Gitee-Event: Push Hook` | `{"repository":{"full_name":"owner/repo"}}` | `{ProviderGitee, "owner/repo"}` |
| gitee namespace fallback | `X-Gitee-Event: Push Hook` | `{"repository":{"namespace":{"path":"owner"},"path":"repo"}}` | `{ProviderGitee, "owner/repo"}` |
| gitee ping | `X-Gitee-Event: Push Hook`、`X-Gitee-Ping: true` | 任意合法载荷 | `ErrNotPush` |
| bitbucket | `X-Event-Key: repo:push` | `{"repository":{"full_name":"workspace/repo"}}` | `{ProviderBitbucket, "workspace/repo"}` |
| bitbucket server | `X-Event-Key: repo:refs_changed` | `{"repository":{"fullName":"PROJ/repo"}}` | `{ProviderBitbucketServer, "PROJ/repo"}` |

在 `webhook/verify_test.go` 追加：

```go
func TestVerifySignatureGitLabGiteeBitbucket(t *testing.T) {
	const secret = "s3cret"
	body := []byte(`{"repository":{"full_name":"owner/repo"}}`)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cfg := RepositoryConfig{Secret: secret}
	sha256Hex := macHex(sha256.New, secret, string(body))
	giteeTimestamp := strconv.FormatInt(now.UnixMilli(), 10)
	giteeMac := hmac.New(sha256.New, []byte(secret))
	giteeMac.Write([]byte(giteeTimestamp + "\n" + secret))
	giteeSig := base64.StdEncoding.EncodeToString(giteeMac.Sum(nil))
	expiredTimestamp := strconv.FormatInt(now.Add(-2*time.Hour).UnixMilli(), 10)
	cases := []struct {
		name     string
		provider Provider
		header   http.Header
		want     bool
	}{
		{"gitlab token", ProviderGitLab, http.Header{"X-Gitlab-Token": {secret}}, true},
		{"gitlab wrong token", ProviderGitLab, http.Header{"X-Gitlab-Token": {"bad"}}, false},
		{"gitlab missing token", ProviderGitLab, http.Header{}, false},
		{"gitee password", ProviderGitee, http.Header{"X-Gitee-Token": {secret}}, true},
		{"gitee signature", ProviderGitee, http.Header{"X-Gitee-Token": {giteeSig}, "X-Gitee-Timestamp": {giteeTimestamp}}, true},
		{"gitee url escaped signature", ProviderGitee, http.Header{"X-Gitee-Token": {url.QueryEscape(giteeSig)}, "X-Gitee-Timestamp": {giteeTimestamp}}, true},
		{"gitee expired", ProviderGitee, http.Header{"X-Gitee-Token": {giteeSig}, "X-Gitee-Timestamp": {expiredTimestamp}}, false},
		{"gitee malformed timestamp", ProviderGitee, http.Header{"X-Gitee-Token": {giteeSig}, "X-Gitee-Timestamp": {"not-a-number"}}, false},
		{"bitbucket", ProviderBitbucket, http.Header{"X-Hub-Signature": {"sha256=" + sha256Hex}}, true},
		{"bitbucket server fallback header", ProviderBitbucketServer, http.Header{"X-Hub-Signature-256": {"sha256=" + sha256Hex}}, true},
		{"bitbucket wrong prefix", ProviderBitbucket, http.Header{"X-Hub-Signature": {"sha1=" + sha256Hex}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.provider, tc.header, body, cfg, now); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
```

`main_test.go` 追加 `TestWebhookAcceptsExtendedProviders`（表驱动；每个用例用 `setupWebhookTestWithConfig` 写自己的配置，`secret` 固定 `s3cret`，断言 200 且 fake 收到 1 个任务）：
- GitLab：配置键 `group/sub/repo`（`"provider":"gitlab"`），body `{"project":{"path_with_namespace":"group/sub/repo"}}`，头 `X-Gitlab-Event: Push Hook`、`X-Gitlab-Token: s3cret`；
- Gitee：配置键 `owner/repo`，body `{"repository":{"full_name":"owner/repo"}}`，头 `X-Gitee-Event: Push Hook`、`X-Gitee-Token: s3cret`；
- Bitbucket Cloud：配置键 `workspace/repo`，body `{"repository":{"full_name":"workspace/repo"}}`，头 `X-Event-Key: repo:push`、`X-Hub-Signature: sha256=<HMAC(body)>`；
- Bitbucket Server：配置键 `PROJ/repo`，body `{"repository":{"fullName":"PROJ/repo"}}`，头 `X-Event-Key: repo:refs_changed`、`X-Hub-Signature: sha256=<HMAC(body)>`。

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./webhook/ . -run "TestParsePushGitLabGiteeBitbucket|TestVerifySignatureGitLabGiteeBitbucket|TestWebhookAcceptsExtendedProviders" -v`
Expected: FAIL（这些平台当前未实现）

- [ ] **Step 3: Implement 四个平台**

按 Interfaces 扩展开关；Gitee 时间窗口常量命名为 `giteeTimestampTolerance = time.Hour`，比较用 `now.Sub(triggered)` 绝对值；`X-Gitee-Ping` 用 `strings.EqualFold` 判 `true`。仓库键提取实现 `repository.full_name` 与 Gitee 回退逻辑（`namespace` 为字符串或含 `path` 的对象；`path` 缺失用 `name`）。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./webhook/ . -run "TestParsePush|TestVerifySignature|TestWebhook" -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add webhook/payload.go webhook/verify.go webhook/payload_test.go webhook/verify_test.go main_test.go
git commit -m "feat(webhook): 支持 GitLab、Gitee 与 Bitbucket"
```

---

### Task 4: Azure DevOps 与 CODING

**Files:**
- Modify: `webhook/payload.go`
- Modify: `webhook/verify.go`
- Test: `webhook/payload_test.go`
- Test: `webhook/verify_test.go`
- Test: `main_test.go`

**Interfaces:**
- Consumes: 同 Task 3。
- Produces（扩展各 switch）：
  - Azure DevOps：事件 `payload["eventType"] == "git.push"`；仓库键 `resource.repository.project.name + "/" + resource.repository.name`（任一为空返回错误）；验签读 `Authorization: Basic <base64(user:pass)>`，方案名大小写不敏感，解码后按首个 `:` 切分，密码与 `config.Secret` 常量时间比较，`config.Username` 非空时用户名也常量时间比较；缺失/畸形返回 false。
  - CODING：事件 `X-Coding-Event == "push"`；仓库键 `repository.full_name`，缺失回退 `project.path_with_namespace`、`repository.path_with_namespace`；验签 `X-Coding-Signature: sha1=<hex>` HMAC-SHA1。

- [ ] **Step 1: Write the failing tests**

`webhook/payload_test.go` 追加表驱动（`TestParsePushAzureDevOpsCoding`）：

| 用例 | 请求头 | 载荷 | 期望 |
|---|---|---|---|
| azure devops | 无 | `{"eventType":"git.push","resource":{"repository":{"name":"repo","project":{"name":"project"}}}}` | `{ProviderAzureDevOps, "project/repo"}` |
| azure devops other event | 无 | `{"eventType":"git.pullrequest.created","resource":{"repository":{"name":"repo","project":{"name":"project"}}}}` | `ErrNotPush` |
| azure devops missing project | 无 | `{"eventType":"git.push","resource":{"repository":{"name":"repo"}}}` | 普通错误 |
| coding | `X-Coding-Event: push` | `{"repository":{"full_name":"owner/repo"}}` | `{ProviderCoding, "owner/repo"}` |
| coding fallback | `X-Coding-Event: push` | `{"project":{"path_with_namespace":"owner/repo"}}` | `{ProviderCoding, "owner/repo"}` |
| coding other event | `X-Coding-Event: merge_request` | 任意 | `ErrNotPush` |

`webhook/verify_test.go` 追加：

```go
func TestVerifySignatureAzureDevOpsCoding(t *testing.T) {
	const secret = "s3cret"
	body := []byte(`{"eventType":"git.push"}`)
	now := time.Now()
	basic := func(user, pass string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}
	cases := []struct {
		name   string
		provider Provider
		header http.Header
		cfg    RepositoryConfig
		want   bool
	}{
		{"azure devops password only", ProviderAzureDevOps, http.Header{"Authorization": {basic("anyone", secret)}}, RepositoryConfig{Secret: secret}, true},
		{"azure devops username match", ProviderAzureDevOps, http.Header{"Authorization": {basic("deploy", secret)}}, RepositoryConfig{Secret: secret, Username: "deploy"}, true},
		{"azure devops username mismatch", ProviderAzureDevOps, http.Header{"Authorization": {basic("other", secret)}}, RepositoryConfig{Secret: secret, Username: "deploy"}, false},
		{"azure devops wrong password", ProviderAzureDevOps, http.Header{"Authorization": {basic("deploy", "bad")}}, RepositoryConfig{Secret: secret, Username: "deploy"}, false},
		{"azure devops malformed", ProviderAzureDevOps, http.Header{"Authorization": {"Basic not-base64"}}, RepositoryConfig{Secret: secret}, false},
		{"azure devops missing", ProviderAzureDevOps, http.Header{}, RepositoryConfig{Secret: secret}, false},
		{"coding sha1", ProviderCoding, http.Header{"X-Coding-Signature": {"sha1=" + macHex(sha1.New, secret, string(body))}}, RepositoryConfig{Secret: secret}, true},
		{"coding wrong signature", ProviderCoding, http.Header{"X-Coding-Signature": {"sha1=bad"}}, RepositoryConfig{Secret: secret}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifySignature(tc.provider, tc.header, body, tc.cfg, now); got != tc.want {
				t.Fatalf("VerifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
```

`main_test.go` 追加：
- Azure DevOps 成功用例：配置键 `project/repo`（`"provider":"azuredevops","username":"deploy"`），body `{"eventType":"git.push","resource":{"repository":{"name":"repo","project":{"name":"project"}}}}`，头 `Content-Type: application/json`、`Authorization: Basic base64("deploy:s3cret")` → 200；
- CODING 成功用例：配置键 `owner/repo`，body `{"repository":{"full_name":"owner/repo"}}`，头 `X-Coding-Event: push`、`X-Coding-Signature: sha1=<HMAC-SHA1(body)>` → 200。
- 在 `main_test.go` 新增辅助 `func webhookSHA1Hex(secret, body string) string`（HMAC-SHA1 hex），供 CODING 用例使用。

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./webhook/ . -run "TestParsePushAzureDevOpsCoding|TestVerifySignatureAzureDevOpsCoding|TestWebhook" -v`
Expected: FAIL（Azure DevOps/CODING 分支未实现）

- [ ] **Step 3: Implement 两个平台**

按 Interfaces 扩展；`repositoryName` 的 ADO 分支用 `nestedString` 取项目名与仓库名后拼接；Basic Auth 解析提取为 `verifyAzureDevOpsAuth(header http.Header, config RepositoryConfig) bool`，CODING 使用 `cutSignature(sig, "sha1")` + `verifyPlainSignature`。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./webhook/ . -run "TestParsePush|TestVerifySignature|TestWebhook" -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add webhook/payload.go webhook/verify.go webhook/payload_test.go webhook/verify_test.go main_test.go
git commit -m "feat(webhook): 支持 Azure DevOps 与 CODING"
```

---

### Task 5: 示例配置、README 与全量验证

**Files:**
- Modify: `config/webhook.example.json`
- Modify: `README.md`
- Modify: `docs/superpowers/specs/2026-12-30-webhook-multi-provider-design.md`（随实现提交，无需改动内容）
- Modify: `docs/superpowers/plans/2026-12-30-webhook-multi-provider.md`（随实现提交）

**Interfaces:**
- Consumes: 前四个任务的全部平台能力。
- Produces: 无。

- [ ] **Step 1: 更新示例配置**

`config/webhook.example.json` 改为包含 `provider` 与 `username` 字段的示例：

```json
{
  "repositories": {
    "owner/repo": {
      "provider": "github",
      "username": "",
      "secret": "webhook 中设置的 secret",
      "logfile": "repo.log",
      "commands": [
        "scripts/deploy.sh"
      ]
    }
  }
}
```

- [ ] **Step 2: 更新 README**

将「Webhook 自动部署」提升为 `##` 级小节并补充：

- 功能列表条目由 GitHub / Gitea / Gogs 改为「GitHub、Gitea、Gogs、Forgejo、GitLab、Gitee、Bitbucket Cloud / Data Center、Azure DevOps、CODING」。
- 平台表：provider、事件判定、验签方式、仓库键格式（从设计文档「平台协议」表压缩为 README 可读版本）。
- 配置说明：`provider` 可省略并在填写时必须匹配；`secret` 在不同平台的含义（HMAC 密钥 / GitLab token / Gitee 密码或签名密钥 / Azure DevOps Basic Auth 密码）；`username` 仅 Azure DevOps；日志位于工作目录下 `logs/`。
- Azure DevOps 需在服务钩子中配置 Basic Auth；GitLab 使用 Secret token；Bitbucket 需设置 secret 才会发送签名头；Gitee 可配置密码或签名密钥。

- [ ] **Step 3: 运行全量验证**

Run:
```bash
gofmt -l .
go vet ./...
go build ./...
go test -count=1 ./...
```
Expected: `gofmt -l .` 仅输出既有 CRLF 检出文件 `html2pdf/plutoprint_test.go`（本计划未改动）；其余命令成功，测试全部通过且离线。

- [ ] **Step 4: Commit**

```bash
git add README.md config/webhook.example.json
git commit -m "docs(webhook): 补充多平台支持说明"
```

- [ ] **Step 5: 提交设计文档与实现计划**

```bash
git add docs/superpowers/specs/2026-12-30-webhook-multi-provider-design.md docs/superpowers/plans/2026-12-30-webhook-multi-provider.md
git commit -m "docs(webhook): 添加多平台支持设计文档与实现计划"
```
