# SVP 新增 nodebuf 来源实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 SVP 中新增基于 `config/nodebuf_session` 配置文件 Cookie 的 nodebuf 来源，完成签到、全量节点 Base64 领取，并按批次过期内存缓存。

**Architecture:** 新建 `reptile/svp_nodebuf.go`，`nodebufSource` 持有可注入依赖、内存 Cookie 与批次缓存；解析/构造逻辑为纯函数；`svp.go` 注册第 7 个来源。

**Tech Stack:** Go 1.27、resty、httptest

**Spec:** `docs/superpowers/specs/2026-12-29-svp-nodebuf-design.md`

## Global Constraints

- 测试全程离线（httptest），不访问外网。
- 不新增依赖，不使用浏览器。
- 新增函数注释说明每个形参作用；注释不引用外部文档章节号。
- 提交前 `gofmt`、`go vet ./...`、`go build ./...`、`go test -count=1 ./...` 通过。

## Review Focus

- 未配置 `config/nodebuf_session`：不发任何请求，返回空串。
- 批次缓存有效期内：不重复请求、不重复扣分。
- 批次过期：重新拉取并领取新批次；新批次已过期则不领取。
- Cookie 随响应 `Set-Cookie` 轮换；失败响应不覆盖 Cookie。
- 领取响应 `content` 为标准 Base64 时正确解码为明文节点链接。

---

### Task 1: 纯函数与解析逻辑

**Files:**
- Create: `reptile/svp_nodebuf.go`
- Test: `reptile/svp_nodebuf_test.go`

**Interfaces:**
- Produces:
  - `normalizeNodebufCookie(cookie string) string`
  - `parseNodebufBatchExpiry(items []nodebufNode) (time.Time, error)`
  - `buildNodebufAccessRequest(items []nodebufNode, expectedCost int, requestID string) nodebufAccessRequest`
  - `parseNodebufAccessResponse(body []byte) (string, error)`
  - `nodebufExpectedCost(price int) int`

- [ ] **Step 1: 写失败测试** 覆盖 Cookie 归一化（空白/前缀/普通值）、批次最早过期时间（正常/非法/空）、
  请求体字段与 JSON 形状、响应 Base64 解码与非法内容、默认扣分。
- [ ] **Step 2: 运行确认失败** `go test ./reptile/ -run 'TestNormalizeNodebufCookie|TestParseNodebufBatchExpiry|TestBuildNodebufAccessRequest|TestParseNodebufAccessResponse|TestNodebufExpectedCost' -v`
- [ ] **Step 3: 实现纯函数**（结构体 `nodebufNode`/`nodebufNodeRef`/`nodebufAccessRequest`/`nodebufAccessResponse`，复用 `parseSubscriptionContent`）
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交**

### Task 2: nodebufSource 抓取流程与注册

**Files:**
- Modify: `reptile/svp_nodebuf.go`
- Modify: `reptile/svp.go`
- Test: `reptile/svp_nodebuf_test.go`

**Interfaces:**
- Consumes: Task 1 纯函数
- Produces:
  - `newnodebufSource(baseURL, cookie string) *nodebufSource`
  - `(s *nodebufSource) get(ctx context.Context) (string, error)`
  - `getSvpNodebuf(ctx context.Context) (string, error)`（读取 `config/nodebuf_session`）
  - `defaultAggregator` 注册 `Source{Name: "nodebuf", Fetch: getSvpNodebuf}`

- [ ] **Step 1: 写失败测试（httptest）**：签到 GET/POST、已签到跳过 POST、签到失败不阻断领取、
  选择接口全部节点 + `prices.selection`、领取请求体、响应 Base64 解码、Cookie 请求头轮换、失败响应不覆盖 Cookie、
  批次内缓存命中不重复请求、批次过期后重新领取、已过期批次不领取、`enabled=false`/无节点、未配置 Cookie、领取接口非 2xx 报错。
- [ ] **Step 2: 运行确认失败** `go test ./reptile/ -run TestNodebufSource -v`
- [ ] **Step 3: 实现 `nodebufSource`、`checkIn`/`fetchSelection`/`claim`/Cookie 更新/内存批次缓存**
- [ ] **Step 4: 在 `svp.go` 注册来源并更新来源数量注释；同步 `svp_instance.go` 文件注释**
- [ ] **Step 5: 运行 `go test ./reptile/ -v`、`go vet`、`go build` 确认通过**
- [ ] **Step 6: 提交**
