# HTML to PDF 设计（移植 html2pdf_flask）

## 意图

把 `E:\projects\scripts_python\html2pdf_flask`（Flask + WeasyPrint/xhtml2pdf/plutoprint）移植进 tool-gin，
主页面 `/wp` 入口可用，全部由 Go 原生实现，单二进制内嵌资源，不依赖 Python 与 Chrome。

## 范围

- `GET /wp`：HTML to PDF 页面（文件上传、纸张、方向、四个毫米边距）。
- `POST /wp`：multipart 表单转换，返回 `application/pdf` 附件 `converted_document.pdf`。
- `POST /generate-pdf`：保留原 API，请求体为原始 HTML，A4 纵向零边距，返回 `generated_report.pdf`。
- 转换引擎统一为 `github.com/carlos7ags/folio`（纯 Go 进程内渲染），不再提供引擎选择。

## 关键决策

- **双引擎并存，默认 gopdfgo**：
  - `gopdfgo v0.2.1`（默认）：WeasyPrint 布局模型移植，中文/粗体/分页与 emoji 还原最接近浏览器；
    资源加载通过自定义 `Resolver` 抓取公网 http(s) 并逐次解析校验目标 IP，拦截回环、内网、
    链路本地、CGNAT 等地址，单资源上限 16MB，超时 10s。
  - `folio v0.11.1`（可选）：内置 `MaxElements`、`MaxDepth`、`MaxTotalAssetBytes` 与
    `DenyInternalHosts` 内网拦截。
- **页面参数**：沿用原实现，把表单参数生成 `@page { size: {page_size} {orientation}; margin-*: {n}mm; }`
  并插入 `</head>` 之前，使表单设置优先于用户 HTML 自带的 `@page`。
- **中文与 Emoji**：`go:embed` Noto Sans SC 与 Noto Emoji 的 TrueType 静态字重 400 实例（OFL-1.1），
  启动后解析一次，通过 `html.Options.FallbackFonts` 依次回退；不扫描系统字体，保证输出与宿主环境无关。
  - folio v0.11.1 嵌入 CFF/OTF 字体时字形不可见，必须使用 TrueType。
  - Noto Sans SC 移除了康熙部首区段（U+2E80–U+2FFF）的 cmap 映射，避免 folio 反向映射把常用汉字
    提取成部首；渲染前用 NFKC 把输入中的部首字符（如从 PDF/OCR 粘贴的 ⽹）规范化为常用汉字。
- **远程资源**：`AllowRemoteFetch: true`，`URLPolicy` 留空使用内置内网拦截，HTTP 客户端 10s 超时；
  本地文件引用默认拒绝（`BaseFS` 为空）。
- **输入限制**：上传/API 请求体上限 20MB，仅接受 `.html`（大小写不敏感）与合法 UTF-8；
  转换总超时 30s；`MaxElements`、`MaxDepth`、`MaxTotalAssetBytes` 设上限。
- **folio 兼容处理**（`Convert` 前置步骤）：
  - `SanitizeHTML` 移除含 folio 不支持的 `::pseudo-element` 的 CSS 规则，避免其被 folio 当通配符把
    颜色等属性泄漏到整篇文档。
  - 注入的样式附带 `html, body { height: auto !important; }`，避免根元素 `height:100%` 时 folio
    只输出一页并裁剪后续内容。
- **错误响应**：`/wp` 表单错误重新渲染页面并展示提示（保留已选参数），状态码 400/500；
  `/generate-pdf` 出错按项目约定返回 `respondError` JSON。

## 模块

- `html2pdf/`：`ParseOptions`、`Options.PageCSS`、`InjectStyle`、`SanitizeHTML`、`normalizeCJKRadicals`、
  `Convert` 与哨兵错误；`gopdfgo.go` 为默认引擎与远程资源校验，`folio.go` 为可选引擎及其兼容处理。
- `static/html/html2pdf.html` 与 `static/js/i18n.js`：页面增加转换引擎单选（gopdfgo 默认 / folio）。
- `controller.go`：`HTMLToPDFIndex`、`HTMLToPDF`、`GeneratePDF`，包级 `htmlToPDFConvert` 便于离线测试注入。
- `app.go`：注册 `/wp` GET/POST、`/generate-pdf` POST（API 固定使用默认引擎 gopdfgo）。

## 测试

全部离线：`html2pdf` 测参数校验、`@page` CSS 生成、样式注入、真实本地转换产出 PDF；
handler 用 `httptest` + `newRouter()` + 桩转换函数覆盖成功、参数错误、文件错误、转换失败。
