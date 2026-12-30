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
- **Webhook 自动部署**：`POST /webhook` 接收 GitHub / Gitea / Gogs 的 push webhook，校验 HMAC 签名后按 `config/webhook.json` 顺序执行部署脚本并记录日志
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

### Webhook 自动部署

`POST /webhook` 接收 GitHub / Gitea / Gogs 的 push 事件，校验事件头与 HMAC 签名后，将部署任务按仓库配置串行执行并记录日志。

- 配置路径默认 `config/webhook.json`，可通过 `-webhook-config` 覆盖，示例见 `config/webhook.example.json`。
- 以仓库全名（如 `owner/repo`）为键配置 `secret`、`commands`（通过 `sh` 依次执行的脚本列表）与可选 `logfile`（默认 `webhook.log`）。
- 部署任务串行执行，日志写入 `logs/` 目录下的仓库日志文件。
- 每次请求都会重新读取配置文件，修改后无需重启服务。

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
