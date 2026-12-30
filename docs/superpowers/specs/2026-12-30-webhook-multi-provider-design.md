# Webhook 多平台支持设计

## 意图

在现有 `POST /webhook` 自动部署能力上扩展支持全部主流 Git 平台，同时保持原有单端点、按仓库配置触发部署脚本的形态不变：
GitHub、Gitea、Gogs、Forgejo/Codeberg、GitLab、Gitee、Bitbucket Cloud、Bitbucket Data Center（Server）、Azure DevOps、CODING。

## 方案对比

| 方案 | 做法 | 取舍 |
|---|---|---|
| A（推荐）单端点 + 自动识别 | 保持 `POST /webhook`，按请求头/载荷识别平台；仓库配置新增可选 `provider` 字段用于强制校验 | 各平台只需把 webhook 指向同一 URL，配置零迁移；识别与验签逻辑集中在 `webhook/` 包 |
| B 按平台分路由 | 增加 `/webhook/github`、`/webhook/gitlab` 等 | 平台侧需改 URL；仍需为每平台实现解析与验签，收益低 |
| C 每平台独立包/处理器 | 每个平台一套 handler | 大量重复代码，配置、队列、日志需共享，过度拆分 |

选用 A。

## 配置

`config/webhook.json` 的仓库条目新增可选字段：

```json
{
  "repositories": {
    "owner/repo": {
      "provider": "github",
      "secret": "webhook 中设置的 secret",
      "username": "",
      "logfile": "repo.log",
      "commands": ["scripts/deploy.sh"]
    }
  }
}
```

- `provider` 可选，取值：`github`、`gitea`、`gogs`、`forgejo`、`gitlab`、`gitee`、`bitbucket`、`bitbucket-server`、`azuredevops`、`coding`。
  为空时自动识别；填写后必须与识别结果一致，否则按仓库未配置处理（404）。
  `LoadConfig` 校验非空 `provider` 必须在上述列表内。
- `secret` 必填非空，各平台含义：
  - HMAC 密钥：GitHub、Gitea、Gogs、Forgejo、Bitbucket Cloud、Bitbucket Data Center、CODING；
  - GitLab：`X-Gitlab-Token` 明文令牌；
  - Gitee：WebHook 密码或签名密钥（两种模式都接受）；
  - Azure DevOps：Basic Auth 密码。
- `username` 可选，仅 Azure DevOps 使用；设置后同时校验 Basic Auth 用户名，留空时只校验密码。
- 既有不含 `provider`/`username` 的配置保持可用（自动识别）。
- 仓库键（配置 map 的 key）为各平台载荷中的仓库全名，见下表。

## 平台协议

| provider | 事件判定（非 push 一律 400） | 验签（常量时间比较） | 仓库键来源 |
|---|---|---|---|
| `github` | `X-GitHub-Event == push` | `X-Hub-Signature-256: sha256=<hex>`（HMAC-SHA256），缺失时回退 `X-Hub-Signature: sha1=<hex>`（HMAC-SHA1） | `repository.full_name` |
| `gitea` | `X-Gitea-Event == push` | `X-Gitea-Signature`（纯 hex HMAC-SHA256） | `repository.full_name` |
| `gogs` | `X-Gogs-Event == push` | `X-Gogs-Signature`（纯 hex HMAC-SHA256） | `repository.full_name` |
| `forgejo` | `X-Forgejo-Event == push`（`provider: forgejo` 要求该头；仅带 Gitea 兼容头的请求会被识别为 `gitea`） | `X-Forgejo-Signature`，缺失时回退 `X-Gitea-Signature`（纯 hex HMAC-SHA256） | `repository.full_name` |
| `gitlab` | `X-Gitlab-Event == Push Hook` | `X-Gitlab-Token` 与 `secret` 常量时间等值比较 | `project.path_with_namespace` |
| `gitee` | `X-Gitee-Event == Push Hook` 且 `X-Gitee-Ping != true` | `X-Gitee-Token`：① 与 `secret` 常量时间等值（密码模式）；② 签名模式：`X-Gitee-Timestamp`（毫秒）与当前时间差 ≤1 小时，且 token 等于 `base64(HMAC-SHA256(key=secret, msg=timestamp+"\n"+secret))` 的原始或 URL 编码形式 | `repository.full_name`，缺失时回退 `namespace`（字符串或 `namespace.path`）+ `/` + `path`（或 `name`） |
| `bitbucket` | `X-Event-Key == repo:push` | `X-Hub-Signature`（缺失时 `X-Hub-Signature-256`）：`sha256=<hex>`（HMAC-SHA256） | `repository.full_name` |
| `bitbucket-server` | `X-Event-Key == repo:refs_changed` | 同上（`X-Hub-Signature` / `X-Hub-Signature-256`，`sha256=<hex>` HMAC-SHA256） | `repository.fullName`（如 `PROJECTKEY/repo-slug`） |
| `azuredevops` | 载荷 `eventType == git.push`（无事件头） | `Authorization: Basic`：解析用户名/密码，密码与 `secret` 常量时间比较；`username` 非空时用户名也需相等 | `resource.repository.project.name + "/" + resource.repository.name` |
| `coding` | `X-Coding-Event == push` | `X-Coding-Signature: sha1=<hex>`（HMAC-SHA1） | `repository.full_name`，缺失时回退 `project.path_with_namespace`、`repository.path_with_namespace` |

## 识别与处理流程

1. 读取请求体（上限 10 MiB 不变；因 Azure DevOps 无事件头，需先读体再识别）。
2. `webhook.ParsePush(header, contentType, body) (PushEvent{Provider, Repo}, error)`：
   - 解析 JSON 或表单 `payload` 载荷（与现有规则一致）；
   - 平台识别：按请求头存在性依次判断 `X-Forgejo-Event` → `X-Gitea-Event` → `X-Gogs-Event` → `X-GitHub-Event` →
     `X-Gitlab-Event` → `X-Gitee-Event` → `X-Coding-Event` → `X-Event-Key`（`repo:push` 为 `bitbucket`，
     `repo:refs_changed` 为 `bitbucket-server`，其他值为非 push）；均无时若 JSON 含非空 `eventType` 字段判为 `azuredevops`；
   - 非 push：返回哨兵错误 `ErrNotPush`；无法识别平台或载荷非法：返回 `ErrUnknownProvider` 或其他错误；
   - 按平台字段提取仓库键并返回。
3. `LoadConfig` 后查仓库：不存在或 `provider` 非空且与识别结果不一致 → 404。
   注意：仅携带 `X-Gitea-Event` 的 Forgejo 兼容投递会识别为 `gitea`，因此配置 `provider: forgejo` 不会匹配此类请求；
   仅发 Gitea 兼容头的部署应使用 `provider: gitea` 或省略 `provider`。
4. `webhook.VerifySignature(provider, header, body, repoConfig, time.Now())` 失败 → 401。
5. 入队并返回 200（与现有响应/队列/日志不变）。

handler 错误映射：`ErrNotPush` → 400「事件类型不支持」；`ErrUnknownProvider` 或载荷非法 → 400；其余保持 404/401/413/500/200。
Gitee 时间校验使用传入的 `now`，测试可注入固定时间。

## 关键决策

- **`webhook` 包接口重构**：用 `Provider` 类型与常量、`ParseProvider`、`ParsePush`、`VerifySignature(provider, header, body, cfg, now)`
  取代旧的 `VerifyEvent`/`ParsePushPayload`/`VerifySignature(header, body, secret)`；旧函数无外部调用方，测试同步迁移。
- **`RepositoryConfig` 扩展**：新增 `Provider string`、`Username string` 字段；`LoadConfig` 校验 provider 取值。
- **签名均基于原始请求体**，全部使用 `hmac.Equal` 或 `crypto/subtle.ConstantTimeCompare`。
- **Gitee**：同时兼容密码模式与签名密钥模式；签名模式校验时间窗口（±1 小时），接受原始或 URL 编码后的 Base64 token。
- **Azure DevOps**：使用 Service Hooks Web Hook 的 Basic Auth；配置键为 `project/repo`；必须设置 `secret`。
- **不做**：GitLab 19 实验性 `webhook-signature`（Standard Webhooks）验签、非 push 事件（tag push、PR、ping）、平台分路由、管理页面。
- 现有 `config/webhook.example.json` 与 README 更新为多平台说明（平台表、各平台 secret 含义与仓库键格式）。

## 模块

- `webhook/provider.go`：`Provider` 常量、`ParseProvider`、平台识别（新增）
- `webhook/verify.go`：各平台事件与签名校验（重构）
- `webhook/payload.go`：载荷解析与各平台仓库键提取（重构）
- `webhook/config.go`：`RepositoryConfig` 新增字段与校验
- `webhook/*_test.go`：各平台识别/验签/载荷单测（更新与新增）
- `controller.go`：`Webhook` handler 改用新流程
- `main_test.go`：各平台 handler 离线测试（新增，替换/更新旧测试）
- `config/webhook.example.json`、`README.md`

## 测试

- 平台识别：每个平台头/载荷（含 Forgejo 优先级、Azure DevOps `eventType`、`X-Event-Key` 两值、未知平台、未知事件）。
- 事件判定：各平台 push 与非 push（GitLab `Tag Push Hook`、Gitee ping、GitHub ping、Bitbucket 其他事件、ADO 其他 `eventType`）。
- 验签：每个平台通过/失败/缺失/格式错误；Gitee 密码与签名模式（含时间过期、URL 编码 token）；Azure DevOps 用户名密码组合；跨平台头混用不通过。
- 载荷：各平台仓库键提取、form/JSON/charset、缺失与非法、Gitee 回退字段、ADO `project/repo` 拼接。
- handler：每个平台合法请求 200 入队；provider 不匹配 404；未知平台/非 push 400；签名失败 401；超大 413；配置缺失 500。
- 提交前运行 `gofmt -l .`（已知既有 CRLF 文件除外）、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`。
