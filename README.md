# tool-gin

基于 Go + Gin 的单二进制工具站。静态资源通过 `go:embed` 内嵌，所有工具均为 Go 原生实现，运行时不依赖 Python。

## 功能

- **激活码与授权**
  - NetSarang（Xshell、Xftp、Xmanager 等）激活码
  - MobaXterm 授权文件（支持授权类型、用户名、用户数与版本号，返回 `Custom.mxtpro`）
  - Charles 注册码生成
  - Registry Workshop 许可证
- **下载地址**
  - NetSarang 产品下载链接：通过临时邮箱提交试用申请并解析邮件，结果按天缓存并每日自动刷新
  - Navicat 下载地址
- **NGINX 配置格式化**
- **HTML to PDF**：上传 `.html` 文件，支持纸张、方向与边距设置；提供 `gopdfgo`（默认）与 `folio` 两个纯 Go 引擎，内嵌中文字体与 Emoji 字体，远程资源抓取会拦截内网地址
- **OCR 文字识别**：支持 PaddleOCR 通用文字识别、DdddOCR 验证码识别与文本区域检测
- **Markdown 编辑器**：实时编辑与预览、拖动分隔条调整宽度、导出 PDF、新标签页阅读
- **Webhook 自动部署**：`POST /webhook` 接收 GitHub、Gitea、Gogs、Forgejo、GitLab、Gitee、Bitbucket Cloud / Data Center、Azure DevOps、CODING 的 push webhook，自动识别平台、校验事件与签名后按 `config/webhook.json` 串行执行部署脚本并记录日志
- **其他**：全站中英文切换、系统信息查看

## 技术栈

- Go 1.27、Gin
- 前端：Pure CSS、jQuery、Showdown、html2pdf.js
- HTML to PDF：`gopdfgo`、`folio`
- OCR：`go-ocr`（PaddleOCR、DdddOCR，ONNX Runtime）
- 抓取：`resty`、`goquery`、`chromedp`

## 快速开始

### 下载运行

到 [releases](https://github.com/woytu/tool-gin/releases) 下载对应平台压缩包，解压后运行：

```bash
# Windows
tool-gin_windows_amd64.exe

# Linux
nohup ./tool-gin_linux_amd64 -p 5000 >/dev/null 2>&1 &
```

默认监听 `8000` 端口，可通过 `-p` 指定端口。

### 源码构建

```bash
go build -o tool-gin .
./tool-gin -p 8000
```

批量交叉编译到 `build/` 目录：

```bash
bash go_pack_embed.sh
```

### 运行依赖

- **OCR 资源**：启动时检查 `config/ocr/`，缺失的模型与 ONNX Runtime 动态库自动从 HuggingFace 下载，失败时回退 ModelScope。下载失败不阻止服务启动，OCR 请求会提示模型未就绪。
- **Chrome / Chromium**：仅浏览器兜底需要，其余功能不依赖 Chrome。

## Webhook 自动部署

`POST /webhook` 接收 GitHub、Gitea、Gogs、Forgejo、GitLab、Gitee、Bitbucket Cloud / Data Center、Azure DevOps 与 CODING 的 push 事件，自动识别平台并校验事件与签名后，将部署任务按仓库配置串行执行并记录日志。

- 配置路径默认 `config/webhook.json`，可通过 `-webhook-config` 覆盖，示例见 `config/webhook.example.json`；每次请求都会热加载配置，加载或校验失败时沿用上一份快照，修改后无需重启服务；启动时尝试加载并打印仓库列表，失败不阻止启动，收到请求时会重试。
- 按仓库键（见下表）配置：`secret` 必填，`commands` 为通过 `sh` 依次执行的脚本列表，可选 `logfile`（默认 `webhook.log`，允许 `team/deploy.log` 这类相对子目录，禁止绝对路径、盘符与 `..`）。
- 日志写入工作目录下 `logs/` 目录中的仓库日志文件。
- 每条部署命令默认 10 分钟超时，可通过 `-webhook-timeout` 调整。
- 部署队列容量 100，满时返回 429；服务关闭中返回 503。
- 收到 `SIGINT`/`SIGTERM` 后先关闭 HTTP（含在途请求），再排空部署队列，两者共享 30s 预算。
- 支持 JSON 请求体与表单 `payload` 字段（Gitea/Gogs 默认表单投递）。

### 平台支持

| provider | 事件判定（非 push 返回 400） | 验签 | 仓库键 |
|---|---|---|---|
| `github` | `X-GitHub-Event: push` | `X-Hub-Signature-256`（HMAC-SHA256），缺失时回退 `X-Hub-Signature`（HMAC-SHA1） | `repository.full_name` |
| `gitea` | `X-Gitea-Event: push` | `X-Gitea-Signature`（HMAC-SHA256 hex） | `repository.full_name` |
| `gogs` | `X-Gogs-Event: push` | `X-Gogs-Signature`（HMAC-SHA256 hex） | `repository.full_name` |
| `forgejo` | `X-Forgejo-Event: push`（`provider: forgejo` 必须携带该头） | `X-Forgejo-Signature`，缺失时回退 `X-Gitea-Signature`（HMAC-SHA256 hex） | `repository.full_name` |
| `gitlab` | `X-Gitlab-Event: Push Hook` | `X-Gitlab-Token` 与 `secret` 等值比较 | `project.path_with_namespace` |
| `gitee` | `X-Gitee-Event: Push Hook`（排除 ping） | `X-Gitee-Token`：密码等值或 HMAC-SHA256 签名（时间戳 ±1 小时） | `repository.full_name`，缺失时回退 `namespace`（或 `namespace.path`）+ `/` + `path`（缺失用 `name`） |
| `bitbucket` | `X-Event-Key: repo:push` | `X-Hub-Signature`（HMAC-SHA256），缺失时 `X-Hub-Signature-256` | `repository.full_name` |
| `bitbucket-server` | `X-Event-Key: repo:refs_changed` | 同上 | `repository.fullName`（`PROJECT/repo`） |
| `azuredevops` | 载荷 `eventType: git.push` | `Authorization: Basic`：密码与 `secret` 等值比较，`username` 非空时用户名也需一致 | `project/repo`（`resource.repository.project.name` + `/` + `resource.repository.name`） |
| `coding` | `X-Coding-Event: push` | `X-Coding-Signature`（HMAC-SHA1） | `repository.full_name`，缺失时回退 `project.path_with_namespace`、`repository.path_with_namespace` |

### 配置说明

- `provider` 可选：省略时自动识别，填写后必须与识别结果一致，否则按仓库未配置返回 404。
- Forgejo 平台匹配：平台识别仅在请求携带 `X-Forgejo-Event` 时才判定为 `forgejo`，只携带 `X-Gitea-Event` 的请求会被识别为 `gitea`；因此配置 `provider: forgejo` 的仓库需确保对方发送 `X-Forgejo-Event: push`，仅发送 Gitea 兼容头的部署请配置 `provider: gitea` 或省略 `provider`。
- `secret` 必填非空，各平台含义不同：
  - HMAC 密钥：GitHub、Gitea、Gogs、Forgejo、Bitbucket Cloud / Data Center、CODING；
  - GitLab：Secret token，请求头 `X-Gitlab-Token` 明文携带并与 `secret` 等值比较；
  - Gitee：WebHook 密码或签名密钥，两种模式均支持；
  - Azure DevOps：Basic Auth 密码。
- `username` 仅 Azure DevOps 使用：设置后同时校验 Basic Auth 用户名，留空时只校验密码。
- 平台侧配置注意：Azure DevOps 需在服务钩子中配置 Basic Auth；GitLab 使用 Secret token；Bitbucket 需设置 secret 才会发送签名头；Gitee 可配置密码或签名密钥。

## 项目结构

```
.
├── main.go / app.go / controller.go / result.go / i18n.go  启动、路由、处理器、统一响应与国际化
├── keygen/       激活码与授权算法（NetSarang、MobaXterm、Charles、Registry Workshop）
├── nginxfmt/     NGINX 配置格式化
├── reptile/      NetSarang 下载服务与 ChromeDP 辅助
├── tempmail/     temp-mail.io 临时邮箱客户端
├── html2pdf/     HTML 转 PDF 引擎与内嵌字体
├── ocr/          OCR 引擎封装与模型资源管理
├── webhook/      Webhook 配置、签名校验、载荷解析与串行部署队列
├── utils/        通用基础函数
├── static/       前端页面、脚本与样式（go:embed 内嵌）
├── config/ocr/   OCR 模型与动态库（首次启动自动下载）
└── docs/         设计文档与实现计划
```

## 开发与测试

本地调试运行：

```bash
go run . -p 8123
```

提交前运行：

```bash
gofmt -l .
go vet ./...
go build ./...
go test -count=1 ./...
```

测试全部离线运行，不访问外网。`./plutoprint_test.sh` 为 PlutoPrint 测试集入口，运行时下载 PlutoBook CLI 渲染样本 PDF，仅用于本地对照，不参与正式编译与发布。

## 相关分支

旧版压缩打包方式见 [zi-pack](https://github.com/woytu/tool-gin/tree/zip-pack) 分支。
