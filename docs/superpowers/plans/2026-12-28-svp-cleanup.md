# SVP 抓取模块清理实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 删除 SVP 抓取模块的死代码与冗余，修复 5 个崩溃缺陷，正常抓取行为逐字节不变。

**Architecture:** 先用离线纯函数测试锁定现有行为，再按文件逐个清理；每个任务结束跑离线测试与构建，最后全量验证。

**Tech Stack:** Go 1.27、resty v2、goquery、chromedp

**Spec:** `docs/superpowers/specs/2026-12-28-svp-cleanup-design.md`

## Global Constraints

- 不改变正常抓取路径的输入输出；仅崩溃路径与并发首次刷新路径允许行为变化
- 不新增第三方依赖；panic + recover 错误模型保持不变
- 保留 `FetchProtocolPattern` 与 `reptile_test.go` 中对应测试
- 注释使用中文；不得在注释中引用文档章节号
- 不执行 git commit（由用户确认后提交）

## Review Focus

- 并发首次请求 `GetSvpAll`（缓存为空且刷新进行中）：第二个请求应返回空串，不得 panic
- init 阶段 GitHub 请求失败或限流：服务应正常启动，UA 回退为 `utils.UserAgent`，不得 panic
- 页面无"最后更新时间"文本：`isLatestTime` 应返回 true 正常抓取
- Cloudflare 邮箱解码失败：`processSvpLinks` 应保留原标签，不得中断解析
- `getSvpYouneed` 多链接并发：每个 goroutine 使用独立 resty Request，不得共享

---

### Task 1: 纯函数行为锁定测试

**Files:**
- Create: `reptile/svp_cleanup_test.go`
- Test: `reptile/svp_cleanup_test.go`

**Interfaces:**
- Consumes: `decodeCfEmail(encodedString string) (string, error)`、`processSvpLinks(text string) (string, error)`、`isLatestTime(tp int, text string) bool`、`extractLinksFromSection(content, sectionName string) []string`、`youneedTodayLinks() []string`、包级 `smTime sync.Map`
- Produces: 五个离线测试函数，后续任务作为回归安全网

- [x] **Step 1: 编写行为锁定测试**

```go
package reptile

import (
	"strings"
	"testing"
	"time"
)

func TestDecodeCfEmail(t *testing.T) {
	tests := []struct {
		name    string
		encoded string
		want    string
		wantErr bool
	}{
		{name: "should decode valid encoded email", encoded: "016063", want: "ab"},
		{name: "should fail when encoded string is shorter than key", encoded: "0", wantErr: true},
		{name: "should fail when key is not hex", encoded: "zz00", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeCfEmail(tt.encoded)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestProcessSvpLinks(t *testing.T) {
	t.Run("should replace protected link with decoded email", func(t *testing.T) {
		in := `<p><a href="#" data-cfemail="016063">contact</a></p>`
		got, err := processSvpLinks(in)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "<p>ab</p>" {
			t.Fatalf("got %q, want %q", got, "<p>ab</p>")
		}
	})
	t.Run("should keep original tag when decode fails", func(t *testing.T) {
		in := `<a href="#" data-cfemail="0">x</a>`
		got, err := processSvpLinks(in)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != in {
			t.Fatalf("got %q, want original %q", got, in)
		}
	})
}

func TestIsLatestTime(t *testing.T) {
	t.Run("should return true when no timestamp present", func(t *testing.T) {
		smTime.Delete(9001)
		if !isLatestTime(9001, "no time here") {
			t.Fatal("expected true when timestamp is absent")
		}
	})
	t.Run("should return true on first sight of a timestamp", func(t *testing.T) {
		smTime.Delete(9002)
		if !isLatestTime(9002, "最后更新时间: 2025-01-01 00:00:00") {
			t.Fatal("expected true on first sight")
		}
	})
	t.Run("should return false for the same timestamp", func(t *testing.T) {
		smTime.Delete(9003)
		const text = "最后更新时间: 2025-01-01 00:00:00"
		isLatestTime(9003, text)
		if isLatestTime(9003, text) {
			t.Fatal("expected false for unchanged timestamp")
		}
	})
	t.Run("should return true for a newer timestamp", func(t *testing.T) {
		smTime.Delete(9004)
		isLatestTime(9004, "最后更新时间: 2025-01-01 00:00:00")
		if !isLatestTime(9004, "最后更新时间: 2025-01-02 00:00:00") {
			t.Fatal("expected true for newer timestamp")
		}
	})
}

func TestExtractLinksFromSection(t *testing.T) {
	content := "## 免费V2ray节点订阅链接\nhttps://example.com/a\nhttps://example.com/b\n## 其他\nhttps://example.com/c"
	links := extractLinksFromSection(content, "免费V2ray节点订阅链接")
	want := []string{"https://example.com/a", "https://example.com/b"}
	if len(links) != len(want) {
		t.Fatalf("got %d links, want %d: %v", len(links), len(want), links)
	}
	for i := range want {
		if links[i] != want[i] {
			t.Fatalf("links[%d] = %q, want %q", i, links[i], want[i])
		}
	}
}

func TestYouneedTodayLinks(t *testing.T) {
	links := youneedTodayLinks()
	if len(links) != 5 {
		t.Fatalf("got %d links, want 5", len(links))
	}
	date := time.Now().Format("20060102")
	for _, link := range links {
		if !strings.Contains(link, date) {
			t.Fatalf("link %q does not contain today's date %s", link, date)
		}
	}
}
```

- [x] **Step 2: 运行测试确认锁定现状通过**

Run: `go test ./reptile/ -run 'TestDecodeCfEmail|TestProcessSvpLinks|TestIsLatestTime|TestExtractLinksFromSection|TestYouneedTodayLinks' -v`
Expected: 全部 PASS

---

### Task 2: svp_mail_decode.go 清理

**Files:**
- Modify: `reptile/svp_mail_decode.go`

**Interfaces:**
- Consumes: Task 1 的测试
- Produces: 包级正则变量 `cfEmailLinkRegex`、`lastUpdateTimeRegex`、`markdownURLRegex`；函数签名不变

- [x] **Step 1: 删除死代码**

删除 `processNode`（69-120 行）与 `DecodeCloudflareEmails`（122-145 行），同时删除 import `"golang.org/x/net/html"`。保留 `decodeCfEmail` 与 `processSvpLinks`。

- [x] **Step 2: 提升三个正则为包级变量**

在 `const` 块下方新增：

```go
var (
	// cfEmailLinkRegex 匹配带 data-cfemail 属性的完整 <a> 标签
	cfEmailLinkRegex = regexp.MustCompile(`<a [^>]*data-cfemail="([a-f0-9]+)"[^>]*>.*?</a>`)
	// lastUpdateTimeRegex 匹配页面中的"最后更新时间"文本
	lastUpdateTimeRegex = regexp.MustCompile(`最后更新时间:\s*(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})`)
	// markdownURLRegex 匹配 Markdown 行内 URL
	markdownURLRegex = regexp.MustCompile(`https?://[^\s)"\]]+`)
)
```

`processSvpLinks`、`isLatestTime`、`extractLinksFromSection` 内的局部 `regexp.MustCompile` 调用替换为对应包级变量（`extractLinksFromSection` 原局部变量名 `urlRegex` 与包级冲突，改用 `markdownURLRegex`）。

- [x] **Step 3: 修复 ParseSvpHtml 的进程退出与冗余解析**

`ParseSvpHtml` 内：
- `pre.Html()` + 二次 `goquery` 解析取 `doc.Text()` 的两段式改为 `ret := pre.Text()`
- `log.Fatalf("An error occurred: %v", err)` 改为 `log.Printf("An error occurred: %v", err)` 并 `return ""`

- [x] **Step 4: 内联 isLatestTimeSimple 并简化 youneedTodayLinks**

- 删除 `isLatestTimeSimple`，将其 `smTime` 比较逻辑直接并入 `isLatestTime` 末尾：`Load` 成功且 `parsedTime` 不晚于已存值时返回 false，否则 `Store` 并返回 true
- `youneedTodayLinks` 中 `year := fmt.Sprintf("%d", now.Year())` 改为 `strconv.Itoa(now.Year())`，`month`/`day` 保持 `fmt.Sprintf("%02d", ...)`

- [x] **Step 5: 验证**

Run: `gofmt -l reptile/svp_mail_decode.go && go vet ./reptile/ && go test ./reptile/ -run 'TestDecodeCfEmail|TestProcessSvpLinks|TestIsLatestTime|TestExtractLinksFromSection|TestYouneedTodayLinks'`
Expected: gofmt 无输出、vet 无错误、测试全部 PASS

---

### Task 3: svp.go 与 controller.go 清理

**Files:**
- Modify: `reptile/svp.go`
- Modify: `controller.go:707-728`

**Interfaces:**
- Consumes: 无
- Produces: `GetSvpAll() string`（去掉 `id` 参数）；`vnVersion` 默认值为 `utils.UserAgent`

- [x] **Step 1: 删除死代码与注释块**

删除 `RequestCounter` 结构体（23-26 行）、变量块内注释（38-44、80-92 行）、`httpsRegex` 声明（30 行）。

- [x] **Step 2: 加固 vnVersion 初始化**

`init` 中：
- 首行 `vnVersion.Store(utils.UserAgent)` 作为默认 UA
- `resty.New()` 改为 `resty.New().SetTimeout(15*time.Second)`
- 请求成功后 `data["tag_name"].(string)` 改为安全断言：`if tag, ok := data["tag_name"].(string); ok { vnVersion.Store("v2rayN/" + tag) }`
- `err != nil` 与 `StatusCode() == 200` 改为互斥分支（`else if`），避免出错时仍访问 response

- [x] **Step 3: 修复 GetSvpAll 并发 nil panic 并去参**

```go
func GetSvpAll() string {
	if t := setSvpCacheTime.Load(); t != nil && !time.Now().After(t.(time.Time).Add(expiryDuration)) {
		return svpCache.Load().(string)
	}
	if reqSync.Load() {
		if v := svpCache.Load(); v != nil {
			return v.(string)
		}
		return ""
	}
	reqSync.Store(true)
	defer reqSync.Store(false)
	// ……其余刷新逻辑不变
}
```

- [x] **Step 4: 替换 httpsRegex 判断**

`getSvpAbshareGit` 中 `if !httpsRegex.MatchString(str)` 改为 `if !strings.Contains(str, "://")`。

- [x] **Step 5: 同步简化 controller.go**

`GetSvp` 删除 `id := ctx.C.Param("id")` 及 if/else 处理块，改为 `ctx.C.String(http.StatusOK, reptile.GetSvpAll())`。

- [x] **Step 6: 验证**

Run: `gofmt -l reptile/svp.go controller.go && go vet ./reptile/ . && go build ./...`
Expected: gofmt 无输出、vet 与 build 无错误

---

### Task 4: svp_instance.go 清理

**Files:**
- Modify: `reptile/svp_instance.go`

**Interfaces:**
- Consumes: 包级 `vnVersion`（`string`）、`smTime`、`urlRegex`、`schemeReg`
- Produces: `getSvpAbshareDP1(keepAlive bool) string`（原 `active bool`）；包级 `shanghaiLoc *time.Location`

- [x] **Step 1: 删除注释与调试输出**

删除：`getSvpAbshareDP1` 内 cookie jar 注释块、cookie 收集注释块、所有 `//fmt.Printf` 注释行；`fmt.Println(caction, ckb)` 及 `ckb` 变量（保留 `caction` 与 `form.Length()` 检查）。

- [x] **Step 2: 重命名参数并简化 base64 检查**

- `getSvpAbshareDP1(active bool)` 改为 `getSvpAbshareDP1(keepAlive bool)`，`if active { return "" }` 改为 `if keepAlive { return "" }`
- `getSvpAbshareGit` 中删除 `if len(urlStr)%4 != 0 { return }`（`base64.StdEncoding.DecodeString` 自带校验）

- [x] **Step 3: 修复 resty Request 并发共享**

`getSvpYouneed` 中删除 `cri := client.R()`，goroutine 内 `cri.Get(text)` 改为 `client.R().Get(text)`。

- [x] **Step 4: 提升时区初始化**

文件顶部新增：

```go
// shanghaiLoc 东八区时区，环境缺少 tzdata 时回退为固定偏移
var shanghaiLoc = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*60*60)
	}
	return loc
}()
```

`getSvpYouneed` 中 `time.LoadLocation("Asia/Shanghai")`、`today` 两分支替换为 `today := time.Now().In(shanghaiLoc)`。

- [x] **Step 5: 验证**

Run: `gofmt -l reptile/svp_instance.go && go vet ./reptile/ && go build ./... && go test ./reptile/ -run 'TestDecodeCfEmail|TestProcessSvpLinks|TestIsLatestTime|TestExtractLinksFromSection|TestYouneedTodayLinks'`
Expected: 全部通过

---

### Task 5: 全量验证与差异审阅

**Files:**
- Review: `git diff reptile/svp.go reptile/svp_instance.go reptile/svp_mail_decode.go controller.go`

- [x] **Step 1: 全量静态检查与构建**

Run: `gofmt -l reptile/ controller.go && go vet ./... && go build ./...`
Expected: gofmt 无输出、vet 与 build 无错误

- [x] **Step 2: 运行全部离线测试**

Run: `go test ./reptile/ -run 'TestDecodeCfEmail|TestProcessSvpLinks|TestIsLatestTime|TestExtractLinksFromSection|TestYouneedTodayLinks' -v`
Expected: 全部 PASS

- [x] **Step 3: 审阅 diff 确认行为边界**

Run: `git diff --stat && git diff reptile/svp.go reptile/svp_instance.go reptile/svp_mail_decode.go controller.go`
Expected: 逐项确认——正常抓取路径（请求参数、URL、正则语义、结果合并）无变化；仅设计允许的崩溃路径与并发首刷路径改变；无残留注释代码与调试输出
