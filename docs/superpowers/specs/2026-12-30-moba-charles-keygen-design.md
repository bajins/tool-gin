# MobaXterm 与 Charles 注册码生成设计

## 意图

把源页面 `MobaXtermKeygen.html` 与 `CharlesKeygen.html` 的能力并入现有工具站：扩展 `/getKey` 与首页表单，
支持自定义 MobaXterm 授权参数（类型、用户名、用户数、版本）并新增 Charles 注册码生成，
全部 Go 原生实现、离线测试。

## 范围

- 首页公司下拉新增 `charles`；`mobatek` 增加授权类型、用户名、用户数输入，版本号改为可编辑文本。
- `POST /getKey`：
  - `company=mobatek`：新增可选字段 `licenseType`（1 专业 / 3 教育 / 4 个人）、`username`、`userNum`，
    缺省沿用旧默认（1 / `woytu` / 1）保持兼容；成功仍返回 `Custom.mxtpro` zip。
  - `company=charles`：只需 `company` + `username`，返回 JSON `{"key": "<18 位十六进制>"}`。
  - 其他公司校验与行为不变。

## 关键决策

- **校验**：授权类型仅 1/3/4；MobaXterm 用户名仅 ASCII 字母（与源 HTML 一致）；用户数 ≥1；版本非负；
  Charles 用户名非空。非法参数返回 400，内部错误返回 500，文案沿用 `localize` 中英文。
- **MobaXterm 版本号**：选择 `mobatek` 时版本字段切换为文本输入（默认 `21.0`），支持任意版本号，
  不再局限于原固定下拉列表。
- **MobaXterm 算法**：`keygen/moba.go` 新增 `MobaLicenseOptions` 与 `MobaXtermLicenseWithOptions`，
  旧 `MobaXtermLicense(major, minor)` 保留为默认封装；哨兵错误区分类型、用户名、数量、版本非法。
- **Charles 算法**：`keygen/charles.go` 用 Go 原生 `uint32` 运算实现 RC5-32/12、`calcPrefix` 与 keygen；
  随机后缀取 100–9999，内部确定性函数接收后缀便于黄金测试；空白字符替换沿用源正则
  （U+00A0/U+1680/U+180E/U+2000/U+200A/U+202F/U+205F/U+3000 → 空格）；
  用户名按标准 UTF-8 编码（ASCII、中文等 BMP 字符与源 JS 完全一致；emoji 等非 BMP 字符源 JS 的 4 字节分支
  实际不可达，Go 按标准 UTF-8 处理，与 Charles 客户端 Java 侧一致）。
- **前端**：选择 `mobatek` 显示授权类型、用户名、用户数与版本输入；选择 `charles` 只显示用户名；
  其余公司保持现状。Charles 结果复用 layer 弹窗展示，用户名做 HTML 转义防 XSS。
  前端即时校验，服务端同样校验。

## 模块

- `keygen/moba.go`、`keygen/moba_test.go`
- `keygen/charles.go`、`keygen/charles_test.go`、`keygen/testdata/charles_golden.json`
- `controller.go`（`GetKey` 分支）、`main_test.go`
- `static/html/index.html`、`static/js/index.js`、`static/js/i18n.js`
- `README.md`

## 测试

- Charles 黄金样本由源 HTML 的 JS（固定随机后缀）生成并冻结到 `keygen/testdata/`，Go 逐字节比对；
  RC5 加解密互逆；空用户名报错。
- MobaXterm 自定义参数黄金向量（源 JS 生成）与各校验错误分支。
- `/getKey` 离线 handler 测试：mobatek 自定义参数与默认兼容、非法参数 400；
  charles 成功（18 位十六进制）、缺用户名、非法参数 400。
- 提交前运行 `gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`。
