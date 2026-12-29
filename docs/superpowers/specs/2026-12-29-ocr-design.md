# OCR 文字识别设计

## 意图

引入 `github.com/getcharzp/go-ocr` 的 PaddleOCR 与 DdddOCR 能力，在 tool-gin 中新增 OCR 文字识别页面；
运行时自动检查并下载两套引擎的模型与 ONNX Runtime 动态库，保持单二进制交付、页面沿用站点 Pure CSS 样式。

## 范围

- `GET /ocr`：OCR 页面（选择引擎、选择图片或 Ctrl+V / 「粘贴图片」按钮读取剪贴板图片、本地预览、识别结果、
  文本块列表、原图叠加识别框、复制文本）。
- `POST /ocr`：multipart 字段 `image` 与可选 `engine`（`paddle` 默认、`ddddocr-captcha`、`ddddocr-detect`），
  返回 JSON `{text, items:[{box,text,score}], width, height}`。
- 首页增加 `/ocr` 入口链接。
- 启动时检查 `config/ocr/PaddleOCR/` 与 `config/ocr/DdddOCR/`，缺失资源自动下载。

## 关键决策

- **资源目录**：两套引擎各自目录，结构沿用上游仓库并各自包含动态库：
  - `config/ocr/PaddleOCR/`：`lib/onnxruntime.*` + `paddle_weights/{det.onnx,rec.onnx,dict.txt}`。
  - `config/ocr/DdddOCR/`：`lib/onnxruntime.*` + `ddddocr_weights/{common.onnx,common_det.onnx,dict.txt}`。
  - `/config/ocr/` 加入 `.gitignore`。
- **平台映射**：Windows amd64 → `lib/onnxruntime.dll`；Linux amd64/arm64 → `lib/onnxruntime_{arch}.so`；
  macOS amd64/arm64 → `lib/onnxruntime_{arch}.dylib`；其他平台返回 `ErrUnsupportedPlatform`。
- **下载源**：优先 HuggingFace（`https://huggingface.co/getcharzp/go-ocr/resolve/main`），
  失败回退 ModelScope（`https://www.modelscope.cn/models/getcharzp/go-ocr/resolve/master`）。
  连接超时 5s，避免 HuggingFace 不可达时长时间阻塞；本次启动中某源失败后，后续所有引擎的文件都直接跳过该源。
- **完整性与原子写入**：本地文件满足最小大小阈值才视为有效（dict ≥ 10KB，onnx/动态库 ≥ 5MB），
  已有效文件跳过；下载写 `<file>.part`，大小校验通过后原子改名；单文件超时 30 分钟。
- **下载时机**：`run()` 启动时同步调用 `ocr.EnsureAssets`，依次补齐 PaddleOCR 与 DdddOCR 资源；
  单个引擎失败不阻止尝试另一引擎，错误汇总记录日志，服务照常启动，OCR 请求返回“模型未就绪”。
  模型下载只在启动时进行，不在请求路径内下载。
- **引擎**：首次识别请求时懒加载对应引擎并单例复用，互斥锁保护，初始化失败不缓存以便下次重试；
  两套引擎各自固定使用自己的资源目录（go-ocr 内部 ONNX 运行时全局只初始化一次，两份动态库内容一致）。
- **识别模式**：`paddle` 检测识别全文与文本块；`ddddocr-captcha` 调用 `Classification` 返回验证码文本
  （`items` 为空）；`ddddocr-detect` 调用 `Detect` 返回文本区域框与置信度（`text` 为空、`items[].text` 为空）。
- **输入限制**：上传上限 20MB；解码前用 `image.DecodeConfig` 校验像素数不超过 3000 万；
  支持 JPEG/PNG/GIF/BMP/WEBP。空文件、非法图片、尺寸过大、未知引擎返回 400，超大返回 413。
- **结果展示**：接口返回全文 `text`（PaddleOCR 按识别顺序每行一个文本块，跳过空文本；DdddOCR 验证码为识别串）、
  明细 `items` 与图片宽高；页面用 `textContent` 填充结果防止 XSS，识别框按百分比叠加在预览图上，
  并按引擎显示对应文案（验证码无块明细、文本检测显示文本区域）。

## 模块

- `ocr/assets.go`：两套引擎资源清单与路径、平台动态库映射、`EnsureAssets`、共享失败跳过的下载与校验。
- `ocr/engine.go`：图片解码、`Recognize(ctx, engine, data)`、双引擎单例与结果转换；哨兵错误。
- `controller.go`：`OCRIndex`、`OCR`，读取 `engine` 字段，包级 `ocrRecognize` 便于离线测试注入。
- `static/html/ocr.html`：OCR 页面（引擎选择与结果展示）；`static/html/index.html`：入口链接。
- `app.go`：注册 `/ocr` GET/POST，`run()` 启动时准备全部模型。

## 测试

全部离线：`ocr` 包用 `httptest` 验证两套资源下载、跨引擎共享回退、校验与跳过，用桩引擎验证两种引擎的
结果拼装、图片校验、错误分支、未知引擎与单例重试；handler 用 `httptest` + `newRouter()` + 桩识别函数覆盖
引擎参数传递、成功、参数错误、超大上传、模型未就绪与内部错误。真实模型识别作为手动冒烟验证，不纳入 `go test`。
