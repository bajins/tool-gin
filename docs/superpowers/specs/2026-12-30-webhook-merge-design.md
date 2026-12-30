# 合并 webhook-go 自动部署能力设计

## 意图

把 `webhook-go` 的 Git push webhook 自动部署能力并入 tool-gin，用一个二进制替代原独立服务，
并按 tool-gin 约定重新组织：Gin 路由、纯逻辑独立包、统一响应、离线测试。

## 范围

- 新增 `POST /webhook`：接收 GitHub / Gitea / Gogs 的 push webhook，校验后按配置顺序执行部署脚本。
- 新增纯逻辑包 `webhook/`：配置加载、事件与签名校验、载荷解析、任务队列、日志写入。
- 配置文件 `config/webhook.json`（提交示例 `config/webhook.example.json`），路径可由 `-webhook-config` 覆盖。
- 不迁移 `webhook-go/utils` 中与 webhook 无关的 HTTP 封装、GBK 转换等函数；不做管理页面。

## 配置

```json
{
  "repositories": {
    "owner/repo": {
      "secret": "webhook 中设置的 secret",
      "logfile": "repo.log",
      "commands": ["scripts/deploy.sh"]
    }
  }
}
```

- 键为仓库 `full_name`；`secret` 必填非空、`commands` 必填非空，`logfile` 可省略，默认 `webhook.log`。
- 日志写入 `logs/` 目录（相对工作目录），行格式 `[2006-01-02 15:04:05]内容`。
- 每次请求重新读取配置，改配置无需重启；读取或解析失败返回 500 并记录日志。

## 路由与请求处理（`POST /webhook`）

1. 事件校验：依次读取 `X-Gitea-Event`、`X-Gogs-Event`、`X-GitHub-Event`，必须等于 `push`，否则 400。
2. 请求体读取（上限 10 MiB），按 Content-Type 解析：
   - `application/json`：直接解析 JSON；
   - `application/x-www-form-urlencoded` 或空 Content-Type：取表单字段 `payload` 解析 JSON（兼容旧版 Gitea）；
   - 其他类型或 JSON 非法：400。
3. 取 `repository.full_name`，空或缺失返回 400；配置中无此仓库返回 404。
4. 签名校验，失败返回 401：
   - GitHub：优先 `X-Hub-Signature-256`（`sha256=<hex>`），否则 `X-Hub-Signature`（`sha1=<hex>`）；
   - Gitea：`X-Gitea-Signature`（hex HMAC-SHA256）；
   - Gogs：`X-Gogs-Signature`（hex HMAC-SHA256）；
   - 一律使用 `hmac.Equal` 常量时间比较。
5. 校验通过后把仓库配置快照（仓库名、logfile、commands）入队，返回 200（`respondOK`）。

相对原实现的修正：错误统一用 `respondError` 与对应 HTTP 状态码，不再一律 200；
非法载荷不再 panic；`Content-Type` 带 charset 参数也能正确识别。

## 任务队列（`webhook/queue.go`）

- 使用互斥锁保护 FIFO 队列与运行标记，单个 worker 协程串行消费，排队任务不会被丢弃
  （原实现 `queue[:0]` 会丢失排队任务）。
- 每条任务按 `commands` 顺序执行 `sh <脚本绝对路径>`；失败把错误写入该仓库日志并继续执行后续命令，
  不再 `log.Fatal` 退出进程。
- 命令执行器、时间来源、日志目录可注入或使用临时目录，便于离线测试。

## 模块

- `webhook/config.go`、`webhook/verify.go`、`webhook/queue.go`（及对应 `_test.go`）
- `controller.go`（`Webhook` handler）、`app.go`（路由、`-webhook-config` 参数、队列初始化）
- `config/webhook.example.json`、`.gitignore`（忽略 `config/webhook.json` 与 `logs/`）
- `main_test.go`（handler 离线测试）
- `README.md`

## 测试

- `webhook` 包：三种平台签名通过/失败/缺失/格式错误；事件头优先级；JSON 与表单载荷解析及各类非法载荷；
  配置加载与默认 logfile；队列串行顺序、失败后继续、并发入队不丢任务；日志文件内容。
- handler 测试：`httptest` + `newRouter()`，用假队列验证 200 入队，400/401/404/500 各分支。
- 提交前运行 `gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`。
