# MobaXterm 与 Charles 注册码生成 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将源页面 `MobaXtermKeygen.html` 与 `CharlesKeygen.html` 的能力并入现有 `/getKey` 与首页表单：MobaXterm 支持自定义授权类型/用户名/用户数/版本，新增 Charles 注册码生成，全部 Go 原生实现、离线测试。

**Architecture:** `keygen` 包新增 MobaXterm 参数化生成与 Charles RC5 算法；`controller.go` 的 `GetKey` 按公司分派到 `getMobatekKey` / `getCharlesKey`；首页表单按公司动态切换字段，结果复用现有 layer 弹窗与 blob 下载。

**Tech Stack:** Go 1.27、Gin、Pure CSS、jQuery、现有 i18n.js。

**Spec:** `docs/superpowers/specs/2026-12-30-moba-charles-keygen-design.md`

## Global Constraints

- 所有测试离线运行，不访问外网。
- 统一响应使用 `respondOK` / `respondError`；参数错误 400，内部错误 500，文案用 `localize` 中英文。
- 纯算法不依赖 Gin；错误用哨兵错误 + `errors.Is`，不使用 panic 控制流程。
- 修改接口字段时同步修改 `static/js/index.js`。
- 注释中禁止引用文档章节号；方法注释需解释每个形参。
- 用户未要求提交，不创建 Git 提交。

## Review Focus

- 非 BMP 字符（emoji）用户名：Go 按标准 UTF-8 编码，与源 JS 的死分支不同，需测试固定结果。
- Unicode 空白替换：U+00A0/U+1680/U+180E/U+2000/U+200A/U+202F/U+205F/U+3000 → 空格，黄金样本覆盖 U+00A0 与 U+3000。
- 表单字段「存在但为空」与「缺省」：Moba 缺省字段沿用旧默认（1/woytu/1），显式空 `username=` 返回 400。
- Charles 弹窗拼接用户名需 HTML 转义（`escapeHtml`），防止 XSS。
- 版本号边界：`21`（无小数点）与 `21.0` 均可用；前端拒绝 `21.`、`0`、`21.10`，后端沿用 `parseMobaVersion` 规则。

---

### Task 1: MobaXterm keygen 参数化

**Files:**
- Modify: `keygen/moba.go:101-132`
- Test: `keygen/moba_test.go`

**Interfaces:**
- Produces:
  - `type MobaLicenseType int`
  - `const MobaLicenseProfessional MobaLicenseType = 1`、`MobaLicenseEducational = 3`、`MobaLicensePersonal = 4`
  - `type MobaLicenseOptions struct { Type MobaLicenseType; UserName string; Count int; Major int; Minor int }`
  - `func MobaXtermLicenseWithOptions(opts MobaLicenseOptions) ([]byte, error)`
  - `func MobaXtermLicense(major, minor int) ([]byte, error)`（签名不变，默认 `Professional` / `woytu` / 1）
  - 哨兵错误：`ErrInvalidMobaLicenseType`、`ErrInvalidMobaUserName`、`ErrInvalidMobaUserCount`、`ErrInvalidMobaVersion`
  - `func mobaLicense(opts MobaLicenseOptions) string`

- [ ] **Step 1: 更新并新增测试（先失败）**

`keygen/moba_test.go`：
- `TestMobaLicenseGolden` 改为调用 `mobaLicense(MobaLicenseOptions{Type: MobaLicenseProfessional, UserName: "woytu", Count: 1, Major: 21, Minor: 0})`，期望不变 `"1#woytu|210#1#213060#0#0#0#"`。
- 新增 `TestMobaXtermLicenseCustomGolden`：表驱动，对下列参数调用 `MobaXtermLicenseWithOptions` 并读取 zip 内 `Pro.key` 比对（抽一个读取 Pro.key 的小 helper）：
  - `{Professional, "defaultUser", 1, 21, 0}` → `"2sGLt4SK9QCPdsTL6Qje5h3a5tme5tHe+h3a4tGerh3a"`
  - `{Educational, "Test", 5, 21, 0}` → `"0sGHtsDP0oXe4tWfrpXe7hnf4tGerh3a4tG"`
  - `{Personal, "Student", 10, 20, 2}` → `"zs2G80DLtYCP0oHe6tWe4tme4tne+p3a4tGerh3a"`
  - `{Professional, "abc", 100, 12, 4}` → `"2sWKqsCN5pHfrlHe4tWe6tHf+x3a4tGerh3a"`
- 新增 `TestMobaXtermLicenseRejectsInvalidOptions`：表驱动断言 `errors.Is`：
  - `Type: 2` → `ErrInvalidMobaLicenseType`
  - `UserName: ""`、`"Test1"`、`"用户"`、`"a b"` → `ErrInvalidMobaUserName`
  - `Count: 0`、`Count: -1` → `ErrInvalidMobaUserCount`
  - `Major: -1`、`Minor: -1` → `ErrInvalidMobaVersion`
  （其余字段取合法默认：`Professional`、`"Test"`、`1`、`21`、`0`。）

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./keygen -run 'Moba' -v`
Expected: 编译失败（`mobaLicense` 签名与 `MobaXtermLicenseWithOptions` 未定义）。

- [ ] **Step 3: 实现**

`keygen/moba.go`：
- 增加 `import "errors"`。
- 定义 `MobaLicenseType`、三个常量、`MobaLicenseOptions` 与四个哨兵错误。
- `validateMobaOptions(opts MobaLicenseOptions) error`：类型仅 1/3/4；用户名非空且逐字节仅 ASCII 字母；`Count >= 1`；`Major >= 0 && Minor >= 0`；错误用 `fmt.Errorf("%w: ...", ErrXxx)` 包装。
- `mobaLicense(opts)` 用 `fmt.Sprintf("%d#%s|%d%d#%d#%d3%d6%d#%d#%d#%d#", opts.Type, opts.UserName, opts.Major, opts.Minor, opts.Count, opts.Major, opts.Minor, opts.Minor, 0, 0, 0)`。
- `MobaXtermLicenseWithOptions`：校验 → `variantBase64Encode(encryptBytes(0x787, []byte(mobaLicense(opts))))` → 原样构造 Store 方式的 `Pro.key` zip。
- `MobaXtermLicense(major, minor)` 改为调用 `MobaXtermLicenseWithOptions(MobaLicenseOptions{Type: MobaLicenseProfessional, UserName: "woytu", Count: 1, Major: major, Minor: minor})`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./keygen -run 'Moba|VariantBase64' -v`
Expected: PASS。

---

### Task 2: Charles RC5 算法与黄金样本

**Files:**
- Create: `keygen/charles.go`
- Create: `keygen/charles_test.go`
- Create: `keygen/testdata/charles_golden.json`

**Interfaces:**
- Produces:
  - `func CharlesKey(name string) (string, error)`：随机后缀 100–9999（`crypto/rand`），返回 18 位小写十六进制。
  - 内部：`charlesKey(name string, suffix int) string`、`charlesCalcPrefix(name string) uint32`、`charlesXor(n uint64) byte`、`newCharlesRC5(key uint64) *charlesRC5`（`encrypt(uint64) uint64`、`decrypt(uint64) uint64`）。

- [ ] **Step 1: 冻结黄金样本**

`keygen/testdata/charles_golden.json`（由源 HTML 的 JS 固定随机后缀生成，逐字节比对）：

```json
[
  {"name": "test", "suffix": 100, "key": "b1a3044d94a885f285"},
  {"name": "test", "suffix": 9999, "key": "fdf1cfc7e1be3bee41"},
  {"name": "woytu", "suffix": 1234, "key": "82fdf670c53f9bf726"},
  {"name": "bajins", "suffix": 5555, "key": "7861381a0767c07bca"},
  {"name": "Charles", "suffix": 100, "key": "2f3d2981f642fb5220"},
  {"name": "用户", "suffix": 4321, "key": "63cf4c907e443a8e49"},
  {"name": "Zhang San", "suffix": 8888, "key": "83bea9b2745647210a"},
  {"name": "  test\u00a0x\u3000y ", "suffix": 300, "key": "9b81c4a353d41e2d2c"},
  {"name": "a", "suffix": 100, "key": "db5a4300c921db6fbf"}
]
```

- [ ] **Step 2: 写测试（先失败）**

`keygen/charles_test.go`：
- `TestCharlesKeyGolden`：读取 `testdata/charles_golden.json`，对每条断言 `charlesKey(tc.Name, tc.Suffix) == tc.Key`。
- `TestCharlesKeyNonBMPUsesStandardUTF8`：`charlesKey("😀", 500) == "67e81cd4f3583bc9c9"`、`charlesKey("a😀b", 777) == "2d34a8eea584065e80"`（注释说明源 JS 的 4 字节分支不可达，Go 按标准 UTF-8）。
- `TestCharlesCalcPrefix`：`charlesCalcPrefix("test") == 2009299296`、`int32(charlesCalcPrefix("用户")) == -1653116302`。
- `TestCharlesRC5RoundTrip`：对 `0`、`1`、`0xffffffffffffffff`、`0x0123456789abcdef` 断言 `decrypt(encrypt(v)) == v`。
- `TestCharlesKeyFormat`：`CharlesKey("test")` 返回 `^[0-9a-f]{18}$`。

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./keygen -run 'Charles' -v`
Expected: 编译失败（`charlesKey` 未定义）。

- [ ] **Step 4: 实现 `keygen/charles.go`**

常量：`charlesRC5KeyName uint64 = 0x7a21c951691cd470`、`charlesRC5KeyKey uint64 = 0xb4f0e0ccec0eafad`、`charlesNamePrefix uint32 = 0x54882f8a`、`charlesRounds = 12`。

RC5-32/12（`uint32` 运算，`math/bits.RotateLeft32`）：
- 密钥表 `s [26]uint32`：`l := [2]uint32{uint32(key), uint32(key >> 32)}`；`s[0] = 0xb7e15163`，`s[i] = s[i-1] + 0x9e3779b9`；混合循环 `3*t`（`t=26`）次：`a = rotl(s[i]+a+b, 3); s[i] = a; b = rotl(l[j]+a+b, int(a+b)); l[j] = b; i=(i+1)%t; j=(j+1)%2`。
- `encrypt(in uint64) uint64`：`a := uint32(in)+s[0]; b := uint32(in>>32)+s[1]`；`i=1..12`：`a = rotl(a^b, int(b)) + s[2i]; b = rotl(b^a, int(a)) + s[2i+1]`；返回 `uint64(a) | uint64(b)<<32`。
- `decrypt(in uint64) uint64`：`a := uint32(in); b := uint32(in>>32)`；`i=12..1`：`b = rotl(b-s[2i+1], -int(a)) ^ a; a = rotl(a-s[2i], -int(b)) ^ b`；`b -= s[1]; a -= s[0]`；返回 `uint64(a) | uint64(b)<<32`。

`charlesCalcPrefix(name string) uint32`：
1. 用 `strings.NewReplacer` 把 `\u00a0`、`\u1680`、`\u180e`、`\u2000`、`\u200a`、`\u202f`、`\u205f`、`\u3000` 替换为 ASCII 空格，再取标准 UTF-8 字节 `b`。
2. `n := len(b)+4`；`padded := n + (8-n%8)%8`；`in := make([]byte, padded)`；`binary.BigEndian.PutUint32(in, uint32(len(b)))`；`copy(in[4:], b)`。
3. 用 `newCharlesRC5(charlesRC5KeyName)` 按 8 字节大端块加密每个块，得到 `padded` 字节输出。
4. 折叠：`v uint32` 从 0 起，按输出字节顺序执行 `v = bits.RotateLeft32(v ^ uint32(int32(int8(byte))), 3)`——**必须按有符号字节符号扩展高 24 位**（源 JS 的 `intForceToByte` 对 ≥0x80 的字节返回负数，异或时符号扩展），返回 `v`。

`charlesXor(n uint64) byte`：8 个字节异或（`shift := 56; shift >= 0; shift -= 8`）。

`charlesKey(name string, suffix int) string`：
- `prefix := uint64(charlesCalcPrefix(name)^charlesNamePrefix) << 32`
- `prefix |= uint64(0x01000000 | (suffix & 0xffffff))`（源 JS 的 `suffix>>16` 分支在 suffix∈[100,10000) 恒走默认分支，直接按默认处理并在注释说明）
- `out := newCharlesRC5(charlesRC5KeyKey).decrypt(prefix)`
- 返回 `fmt.Sprintf("%02x%016x", charlesXor(prefix), out)`

`CharlesKey(name string) (string, error)`：`crypto/rand.Int(rand.Reader, big.NewInt(9900))` 取 `[0,9900)`，加 100 得后缀；错误用 `fmt.Errorf` 包装返回。

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./keygen -run 'Charles' -v`
Expected: PASS。

---

### Task 3: `/getKey` 支持 MobaXterm 扩展参数与 Charles

**Files:**
- Modify: `controller.go:76-147`
- Test: `main_test.go`

**Interfaces:**
- Consumes: Task 1 的 `MobaLicenseOptions`、`MobaXtermLicenseWithOptions`、哨兵错误；Task 2 的 `CharlesKey`。
- Produces:
  - `func getMobatekKey(c *gin.Context, version string)`
  - `func getCharlesKey(c *gin.Context)`
  - `POST /getKey` 表单字段：`company`、`app`、`version`、`licenseType`、`username`、`userNum`。

- [ ] **Step 1: 写 handler 测试（先失败）**

`main_test.go` 新增：
- `TestGetKeyMobatekCustomOptions`：表单 `company=mobatek, app=MobaXterm, version=21.0, licenseType=3, username=Test, userNum=5` → 200，zip 内 `Pro.key == "0sGHtsDP0oXe4tWfrpXe7hnf4tGerh3a4tG"`。
- `TestGetKeyMobatekVersionWithoutMinor`：`version=21` + 默认其余字段 → 200，`Pro.key == "2s2PnEDP9Qje5h3a5tme5tHe+h3a4tGerh3a"`。
- `TestGetKeyMobatekInvalidOptions`：表驱动 400：
  - `licenseType=2`、`licenseType=abc`
  - `username=`（显式空值）、`username=Test1`、`username=用户`
  - `userNum=0`、`userNum=-1`、`userNum=abc`
  （每次带 `company=mobatek, app=MobaXterm, version=21.0`，只覆盖待测字段。）
- `TestGetKeyCharles`：`company=charles, username=test`（不带 app/version）→ 200，`data.key` 匹配 `^[0-9a-f]{18}$`。
- `TestGetKeyCharlesMissingUsername`：`company=charles`、`company=charles&username=` → 400。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test . -run 'TestGetKey' -v`
Expected: 新增测试失败（自定义参数不生效 / charles 返回 400）。

- [ ] **Step 3: 实现**

`controller.go`：
- `GetKey` 开头只校验 `company`；`company == "charles"` 时调用 `getCharlesKey(c)` 并返回；其余公司再校验 `app`、`version`（保持原有提示文案），`case "mobatek": getMobatekKey(c, version)`。
- `getMobatekKey`：
  - `parseMobaVersion(version)` 失败 → 400 “版本不正确 / Invalid version”。
  - 默认 `opts := keygen.MobaLicenseOptions{Type: keygen.MobaLicenseProfessional, UserName: "woytu", Count: 1, Major: major, Minor: minor}`。
  - `c.GetPostForm("licenseType")` 存在时 `strconv.Atoi`（失败 → 400 “授权类型不正确 / Invalid license type”），赋给 `opts.Type`；`c.GetPostForm("username")` 存在时赋值 `opts.UserName`；`c.GetPostForm("userNum")` 存在时 `strconv.Atoi`（失败 → 400 “用户数不正确 / Invalid user count”），赋给 `opts.Count`。
  - 调用 `keygen.MobaXtermLicenseWithOptions(opts)`；`errors.Is` 映射：类型 → “授权类型不正确 / Invalid license type”，用户名 → “用户名只能使用字母 / Username can only contain letters”，数量 → “用户数不正确 / Invalid user count”，版本 → “版本不正确 / Invalid version”；其余记录日志并 500 “系统错误！/ Internal server error”。
  - 成功按原逻辑设置 `Content-Disposition: attachment; filename="Custom.mxtpro"` 并 `c.Data(200, "application/octet-stream", data)`。
- `getCharlesKey`：`username := c.PostForm("username")`；空 → 400 “请填写用户名 / Please enter a username”；`keygen.CharlesKey(username)` 出错 → 记录日志并 500 “生成激活码失败 / Failed to generate key”；成功 `respondOK(c, localize(c, "获取key成功", "Key generated successfully"), gin.H{"key": key})`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test . -run 'TestGetKey' -v`
Expected: PASS（含原有 netsarang/torchsoft/mobatek/未知公司/参数错误用例）。

---

### Task 4: 首页表单、前端脚本与 i18n

**Files:**
- Modify: `static/html/index.html:130-161`
- Modify: `static/js/index.js:83-144`、`static/js/index.js:152-223`、`static/js/index.js:443-450`
- Modify: `static/js/i18n.js`（zh 约 23-53 行、en 约 211 行起）
- Test: `main_test.go`

**Interfaces:**
- Consumes: Task 3 的 `/getKey` 字段。
- Produces: 首页表单元素 `#version-group`、`#moba-version-group`、`#moba-version`、`#license-type-group`、`#license-type`、`#username-group`、`#username`、`#user-num-group`、`#user-num`；i18n key `index.licenseType`、`index.licenseProfessional`、`index.licenseEducational`、`index.licensePersonal`、`index.username`、`index.usernamePlaceholder`、`index.userNum`、`index.popupUsername`、`index.usernameRequired`、`index.usernameInvalid`、`index.versionRequired`、`index.versionInvalid`、`index.userNumInvalid`。

- [ ] **Step 1: 写页面断言测试（先失败）**

`main_test.go` 新增 `TestIndexPageMobaCharlesFields`：GET `/` 200，body 包含：
`<option value="charles">Charles</option>`、`id="moba-version"`、`id="license-type"`、`id="username"`、`id="user-num"`、`data-i18n="index.licenseType"`、`data-i18n="index.username"`、`data-i18n="index.userNum"`；
并 GET `/static/js/index.js` 200，body 包含 `escapeHtml(data.username)` 与 `licenseType`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test . -run 'TestIndexPageMobaCharlesFields' -v`
Expected: FAIL（页面缺少新字段）。

- [ ] **Step 3: 修改 `static/html/index.html`**

- 公司下拉末尾加 `<option value="charles">Charles</option>`。
- 用 `<div id="version-group">` 包住原 `版本:` label 与 `#version` select。
- 其后依次加入（均带 `hidden`）：
  - `#moba-version-group`：label `data-i18n="index.version"` + `<input class="pure-input-1" type="text" id="moba-version" value="21.0" placeholder="21.0">`
  - `#license-type-group`：label `data-i18n="index.licenseType"` + `<select class="pure-input-1" id="license-type">`，选项 `1 专业版 / 3 教育版 / 4 个人版`（分别带 `data-i18n="index.licenseProfessional"` 等）
  - `#username-group`：label `data-i18n="index.username"` + `<input class="pure-input-1" type="text" id="username" value="defaultUser" placeholder="defaultUser" autocomplete="off">`
  - `#user-num-group`：label `data-i18n="index.userNum"` + `<input class="pure-input-1" type="number" id="user-num" min="1" step="1" value="1">`

- [ ] **Step 4: 修改 `static/js/index.js`**

- 新增 `escapeHtml(value)`：转义 `& < > " '`。
- 新增 `syncUsernamePlaceholder()`：`company === "charles"` 时占位符为 `t("index.usernamePlaceholder")`，否则 `"defaultUser"`。
- `selectCompany()`：
  - 用 `.prop("hidden", bool)` 统一切换：`#version-group` 在 `mobatek`/`charles` 隐藏；`#moba-version-group`、`#license-type-group`、`#user-num-group` 仅 `mobatek` 显示；`#username-group` 在 `mobatek`/`charles` 显示。
  - `mobatek` 分支：`#app` 设为 `MobaXterm`；不再填充 `#version` 选项；用户名输入为空时恢复 `"defaultUser"`；隐藏下载按钮。
  - `charles` 分支：`#app` 设为 `Charles`；若用户名仍为 `"defaultUser"` 则清空；隐藏下载按钮。
  - 调用 `syncUsernamePlaceholder()`。
- `getKey()`：
  - `company == "mobatek"`：读取 `#username`、`#moba-version`、`#license-type`、`#user-num`；校验依次为：非空、`/^[a-zA-Z]+$/`、非空、`/^[1-9]\d*(\.\d)?$/`、`/^[1-9]\d*$/`，失败用 `layer.msg(t(key), {icon: 5})`；通过后走原 `http.ajax` BLOB 下载，data 增加 `licenseType`、`username`、`userNum`，`version` 取 `#moba-version`。
  - `company == "charles"`：用户名非空校验；JSON 请求 data 为 `{company, username}`；成功后弹窗用 `escapeHtml(data.username)` 展示 `index.popupUsername`（替换 version 行）。
  - 其余公司保持原逻辑。
- `i18n:change` 监听器中追加 `syncUsernamePlaceholder()`。

- [ ] **Step 5: 修改 `static/js/i18n.js`**

zh / en 各补 13 个 key：
- `index.licenseType`: `授权类型:` / `License type:`
- `index.licenseProfessional`: `专业版` / `Professional`
- `index.licenseEducational`: `教育版` / `Educational`
- `index.licensePersonal`: `个人版` / `Personal`
- `index.username`: `用户名:` / `Username:`
- `index.usernamePlaceholder`: `输入用户名` / `Enter a username`
- `index.userNum`: `用户数:` / `Users:`
- `index.popupUsername`: `用户名：` / `Username: `
- `index.usernameRequired`: `请填写用户名` / `Please enter a username`
- `index.usernameInvalid`: `用户名只能使用字母` / `Username can only contain letters`
- `index.versionRequired`: `请填写版本号` / `Please enter a version`
- `index.versionInvalid`: `版本号格式不正确` / `Invalid version format`
- `index.userNumInvalid`: `用户数必须是不小于 1 的整数` / `User count must be an integer greater than or equal to 1`

- [ ] **Step 6: 运行测试确认通过**

Run: `go test . -run 'TestIndexPage' -v`
Expected: PASS。

---

### Task 5: README 更新与全量验证

**Files:**
- Modify: `README.md`

- [ ] **Step 1: 更新 README 功能列表**

在“激活码与授权”下补充：
- MobaXterm 授权文件：支持选择授权类型、用户名、用户数与版本号（返回 `Custom.mxtpro`）
- Charles 注册码生成

- [ ] **Step 2: 全量验证**

Run:
```bash
gofmt -l .
go vet ./...
go build ./...
go test -count=1 ./...
```
Expected: `gofmt -l .` 无输出；vet/build 通过；全部测试通过。

- [ ] **Step 3: 冒烟验证**

Run: `go run . -p 8123`（后台），然后：
- `curl -s http://127.0.0.1:8123/` 包含 `id="license-type"` 与 `value="charles"`。
- `curl -s -X POST http://127.0.0.1:8123/getKey -d 'company=charles&username=test'` 返回 18 位 hex key。
- `curl -s -X POST http://127.0.0.1:8123/getKey -d 'company=mobatek&app=MobaXterm&version=21.0&licenseType=3&username=Test&userNum=5' -o /tmp/Custom.mxtpro` 且 zip 内 `Pro.key` 为 `0sGHtsDP0oXe4tWfrpXe7hnf4tGerh3a4tG`。
结束后停止进程。
