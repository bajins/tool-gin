# Markdown 编辑器集成与全站国际化设计

## 背景与意图

将 `E:\projects\showdownjs-demo`（基于 Showdown 的 Markdown 实时编辑器）集成进 tool-gin，新增 `/markdown` 工具页，
并为全站页面提供中英文切换能力。

demo 当前基于 AngularJS 1.8、Foundation 5、Font Awesome 与多个 CDN 资源；有效功能包括实时编辑预览、Showdown
选项面板、分享链接、阅读模式、新标签页预览与客户端 html2pdf 导出（含标题书签）。版本下拉依赖 GitHub API 且
实际不切换脚本版本，pdfmake/jsPDF 相关代码与约 47MB 字体已注释未启用，默认文档依赖 GitHub 拉取，均不迁移。

已确认的三个方向：

1. 用原生 JS 重写 Markdown 页面，沿用站点 Pure CSS 与现有页面风格，不引入 AngularJS 等旧框架。
2. 国际化覆盖全站页面（首页、nginx-format、wp、ocr 与新增 markdown 页），并覆盖后端返回给用户的提示文案。
3. Markdown 导出保留客户端 Html2pdf 方式；WeasyPrint 按钮改为调用现有 Go 后端 PDF 能力（`POST /generate-pdf`）。

## 范围

- 新增 `GET /markdown` 页面与首页入口链接。
- 新增共享前端国际化脚本与后端请求语言解析/文案本地化。
- 现有 HTML 页面（`index.html`、`nginx-format.html`、`html2pdf.html`、`ocr.html`）接入中英文切换。
- 后端用户可见响应消息（JSON 与 `/wp` 表单错误）按请求语言返回中文或英文。
- Markdown 页面保留：实时预览、Showdown 选项面板、分享链接、阅读模式、新标签页预览、Html2pdf 导出、
  WeasyPrint 后端导出、默认示例文档、标题书签。
- 本地内嵌前端依赖（Showdown、html2pdf.js、DOMPurify），不依赖 CDN。

## 非目标

- 不迁移 demo 的版本下拉与 GitHub API 请求、`semver.js`。
- 不迁移已注释的 pdfmake/jsPDF 代码及两份约 23MB 的思源黑体字体文件。
- 不引入 AngularJS、Foundation、Font Awesome、Google Fonts 等 demo 外部依赖。
- 不改变现有工具的业务逻辑、抓取目标、接口路径与响应结构。
- 不翻译后端日志、内部哨兵错误文本与 Markdown 用户输入内容。
- 不做服务端 Markdown 渲染，不新增 Markdown 专用后端路由（后端 PDF 复用 `/generate-pdf`）。

## 方案选择

- **集成方式**：原生 JS 重写（采用）。相比原样迁移 AngularJS，页面与站点风格一致、依赖可控、便于国际化和
  后续维护；代价是需要重写页面交互逻辑。
- **国际化**：共享轻量 `i18n.js` 字典 + `data-i18n` 属性 + 事件通知；后端用 `localize` 辅助函数按请求语言
  选择文案。相比引入 i18n 框架或模板多语言渲染，改动小、无构建步骤，适配现有静态页面与内联脚本。
- **PDF 导出**：客户端保留 html2pdf.js（采用，保留书签能力，输出图片型 PDF）；WeasyPrint 按钮改为提交预览
  内容到 `POST /generate-pdf`（采用，复用 folio 引擎与内嵌中文字体，输出文字型 PDF）。folio 当前不支持
  PDF 书签，因此后端导出不含书签。

## 设计

### 1. 前端国际化机制

新增 `static/js/i18n.js`（经典脚本，暴露 `window.I18n`），所有 HTML 页面在 `<head>` 中引入。

- **语言判定**：`localStorage["tool-gin:lang"]` 已存值优先；否则 URL 参数 `?lang=zh|en`（命中后写回
  localStorage）；否则按 `navigator.language` 以 `zh` 开头取中文，其余取英文。
- **语言切换**：`I18n.init()` 在 DOMContentLoaded 时执行（幂等）：
  - 按 `data-i18n*` 属性翻译静态文本与属性，更新 `<html lang>` 为 `zh-CN` 或 `en`。
  - 向 `[data-i18n-switch]` 容器或页面 `.header` 注入切换按钮（`.lang-switch`，中文界面显示 `English`，
    英文界面显示 `中文`，带本地化 `aria-label`），点击在 zh/en 间切换并持久化。
  - 同步所有 `input[name="lang"]` 隐藏域的值，供原生表单提交携带语言。
  - 若页面存在 jQuery，调用 `$.ajaxSetup` 设置 `X-Lang` 请求头。
  - 派发 `i18n:change` 事件（`detail.lang`），页面脚本监听后重绘动态文案。
- **属性约定**：
  - `data-i18n="key"`：替换 `textContent`。
  - `data-i18n-html="key"`：替换 `innerHTML`（仅用于字典内受控的含链接文案）。
  - `data-i18n-placeholder|title|aria-label|alt|content="key"`：替换对应属性（`content` 用于 meta）。
- **API**：`I18n.t(key, params)` 支持 `{name}` 插值，缺失 key 回退中文再回退 key 本身；
  `I18n.getLang()`、`I18n.setLang(lang)`。
- **字典**：`static/js/i18n.js` 内置 `zh` 与 `en` 两份字典，按页面命名空间组织：`common.*`、`index.*`、
  `nginx.*`、`html2pdf.*`、`ocr.*`、`markdown.*`、`options.*`。
- **动态文案**：页面脚本中的提示、按钮状态、状态栏、弹窗内容全部改为 `I18n.t(...)`；监听
  `i18n:change` 重绘当前动态内容（见各页面改造）。
- **样式**：`static/css/common.css` 增加 `.header { position: relative; }` 与 `.lang-switch` 样式，
  保证移动端不遮挡标题。

### 2. 后端国际化机制

新增 `i18n.go`（package main）：

- `requestLang(c *gin.Context) string`：按优先级解析语言：请求头 `X-Lang` → 查询/表单参数 `lang` →
  请求头 `Accept-Language`（以 `en` 开头判为英文）→ 默认中文；只返回 `zh` 或 `en`。
- `localize(c *gin.Context, zh, en string) string`：按 `requestLang` 返回对应文案。
- `controller.go` 中所有面向用户的 `respondOK`、`respondError`、`renderHTML2PDFError` 与
  `html2PDFOptionMessage` 文案改为 `localize(c, 中文, English)`；`respondOCRError` 同样处理。
- 原先直接回传 `err.Error()` 的分支（`GetKey` 的 NetSarang/Registry Workshop 生成失败、
  `GetNetSarangDownloadUrl` 的不支持产品）不再把内部技术错误返回给用户：为 `keygen` 补充哨兵错误
  （`ErrUnknownProduct`、`ErrInvalidLicenseCount`，保持原错误文本不变以兼容既有测试），handler 用
  `errors.Is` 映射为本地化用户文案；其余未知错误写入日志并返回本地化的通用失败提示。
- `/wp` 页面表单增加隐藏域 `<input type="hidden" name="lang" value="zh">`，由 `i18n.js` 同步；
  表单校验失败重新渲染页面时按提交语言显示错误文案。
- `static/js/utils/http.js` 在存在 `window.I18n` 时为请求附加 `X-Lang`；OCR、Markdown 的 `fetch`
  显式附带 `X-Lang`。
- 现有测试未携带语言参数时仍返回中文，保持原断言不变；新增英文响应测试。

### 3. Markdown 页面

- **路由与页面**：`app.go` 注册 `GET /markdown` → `MarkdownIndex` 渲染 `static/html/markdown.html`；
  首页工具链接区新增 `/markdown` 入口（文案中英切换）。
- **页面结构**：
  - 站点 `.header`：标题、副标题与自动注入的语言切换按钮。
  - 工具栏：选项、获取链接、阅读模式、新标签页预览、Html2pdf、WeasyPrint 按钮。
  - 工作区：左侧 `textarea#editor`，右侧 `article#preview.markdown-body`；窄屏纵向堆叠。
  - 侧滑选项面板（`.options-panel`）：展示 Showdown 布尔/整数/文本选项，选项名保留技术键名并附本地化
    说明（已知选项），修改后即时生效并写入 `localStorage["tool-gin:markdown-options"]`。
  - 分享链接弹窗：展示 `origin + pathname + "#!/" + encodeURIComponent(markdown)`，带本地化长度提示。
  - 阅读模式：隐藏编辑器、工具栏与选项面板，预览占满宽度；右上角悬浮/聚焦可显示退出按钮。
  - 轻提示（toast）用于导出失败、复制等反馈。
- **Markdown 渲染**：
  - 使用本地 Showdown 2.1.0，按 demo 默认值初始化选项（`omitExtraWLInCodeBlocks`、`parseImgDimensions`、
    `simplifiedAutoLink`、`literalMidWordUnderscores`、`strikethrough`、`tables`、`ghCodeBlocks`、
    `tasklists`、`smoothLivePreview`、`ghCompatibleHeaderId`、`headerLevelStart: 3` 等），再合并
    localStorage 中保存的值；不暴露 `sanitize` 选项。
  - 渲染结果经 DOMPurify 3.5.2 清洗后写入预览区，防止通过分享链接注入脚本（`sanitize: false` 仅用于
    Showdown 原始输出，清洗由 DOMPurify 完成）。
  - 输入事件按帧/短防抖更新预览。
- **默认文档**：`static/md/sample-zh.md` 与 `static/md/sample-en.md` 本地内嵌；无 hash 时按当前语言加载
  对应示例。用户未修改内容时切换语言自动替换示例，修改后保留用户内容。
- **分享链接**：页面加载时解析 `#!` 后的 URL 编码文本作为初始内容；点击“获取链接”生成并弹窗展示。
- **新标签页预览**：由预览内容 + 内联预览样式拼出独立 HTML，经 Blob URL 在新标签页打开，延迟释放 URL。
- **Html2pdf 导出（客户端，保持原行为）**：
  - 使用本地 `html2pdf.bundle.min.js` 0.14.0；沿用 demo 参数：`margin: 1`、`filename`、
    `image: {type: 'jpeg', quality: 0.98}`、`html2canvas: {scale: 3}`、
    `jsPDF: {unit: 'in', format: 'letter', orientation: 'portrait'}`、`enableLinks: true`。
  - 将预览内容放入独立导出容器（内联预览样式、白底、固定宽度）渲染，避免整页 UI 进入 PDF。
  - 导出后读取 `pdf.outline`，按 `h1`–`h5` 层级与估算页码生成书签，然后在新标签页打开结果。
- **WeasyPrint 导出（后端）**：
  - 由预览内容与简单内联排版样式（含 `body` 内边距）构造独立 HTML，`fetch POST /generate-pdf`，
    请求头 `Content-Type: text/html; charset=utf-8` 与 `X-Lang`。
  - 成功返回 PDF Blob 后触发下载 `markdown.pdf`；失败解析 JSON `message` 并通过 toast 提示。
- **移除项**：版本下拉与 GitHub API、WeasyPrint 外链、pdfmake/jsPDF 代码与字体、AngularJS/Foundation/
  Font Awesome/Google Fonts、`semver.js`、cookie 存储。

### 4. 现有页面接入国际化

- `static/html/index.html`：标题、说明、操作区、注意事项、表单标签、按钮、页脚加入 `data-i18n*`；
  新增 `/markdown` 链接。
- `static/html/nginx-format.html`：标题、在线/离线、缩进值/方式、配置代码、按钮与页脚接入。
- `static/html/html2pdf.html`：标题、表单标签、按钮、错误提示区与页脚接入；表单加 `lang` 隐藏域；
  `disableSubmit` 的“转换中…”使用 `I18n.t`。
- `static/html/ocr.html`：全部静态文案接入；内联脚本所有提示与状态文案改用 `I18n.t`，监听
  `i18n:change` 重绘当前识别结果、状态提示、文件来源、按钮状态与可重译的本地错误；`fetch` 附带 `X-Lang`。
- `static/js/index.js`：所有 `layer` 提示、弹窗标签、兜底错误与动态版本标签改用 `I18n.t`；监听
  `i18n:change` 更新当前公司对应的版本/许可证数量标签。
- `static/js/detection.js`：IE 提示文案改用 `I18n.t`。
- `static/js/utils/http.js`：附加 `X-Lang` 请求头。
- 各页面 `<body>` 增加 `data-page` 标识，便于脚本识别与测试断言。

### 5. 静态资源与依赖

本地内嵌到 `static/js/vendor/`，附对应许可证文件：

- Showdown 2.1.0（MIT）：`showdown.min.js`
- html2pdf.js 0.14.0（MIT）：`html2pdf.bundle.min.js`
- DOMPurify 3.5.2（MPL-2.0 OR Apache-2.0）：`purify.min.js`

示例文档：`static/md/sample-zh.md`、`static/md/sample-en.md`。

### 6. 文件清单

新增：

- `docs/superpowers/specs/2026-12-29-markdown-i18n-design.md`
- `i18n.go`、`i18n_test.go`
- `static/html/markdown.html`
- `static/css/markdown.css`
- `static/js/i18n.js`、`static/js/markdown.js`
- `static/js/vendor/showdown.min.js`、`html2pdf.bundle.min.js`、`purify.min.js` 及许可证
- `static/md/sample-zh.md`、`static/md/sample-en.md`

修改：

- `app.go`（新增路由）、`controller.go`（MarkdownIndex、文案本地化）、`main_test.go`（页面与英文文案测试）
- `keygen/netsarang.go`、`keygen/registryworkshop.go`（补充哨兵错误，错误文本不变）
- `static/html/index.html`、`nginx-format.html`、`html2pdf.html`、`ocr.html`
- `static/js/index.js`、`detection.js`、`utils/http.js`
- `static/css/common.css`

## 测试与验证

- 后端单元测试：
  - `requestLang` 各来源优先级与非法值回退。
  - `/getKey`、`/nginx-format`、`/ocr`、`/generate-pdf` 在 `X-Lang: en` 下返回英文消息，默认仍为中文。
  - `/wp` 表单错误在 `lang=en` 时渲染英文错误，默认中文。
  - 页面测试：首页含 `/markdown` 链接；`/markdown` 页面含编辑器、预览、工具栏与本地依赖脚本；
    各页面含 `i18n.js`、`data-i18n` 属性与语言切换挂载点；静态依赖资源可通过路由访问。
- 现有全部测试保持通过（默认中文不改变既有断言）。
- 手工冒烟：启动服务，用浏览器验证全站中英切换、表单提交语言、Markdown 实时预览、选项持久化、
  分享链接、阅读模式、新标签页预览、Html2pdf 与 WeasyPrint 导出。
- 提交前运行：`gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`。

## 风险与权衡

- html2pdf.js 打包约 950KB，会增大二进制体积，但换取离线可用与原有书签导出能力。
- 后端 folio 对复杂 CSS 支持有限，WeasyPrint 导出使用简化内联样式，排版与预览不会逐像素一致。
- DOMPurify 会过滤预览中的脚本与事件属性，属于必要的 XSS 防护，不视为功能缺失。
- 语言切换只重译界面与本地提示；已返回的英文/中文服务端错误消息在切换语言后不会自动重译，下次请求生效。
