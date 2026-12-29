# tool-gin 全面整理实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将 4 个 Python 工具改为 Go 原生实现，删除不可达代码与未用依赖，重构 SVP、mailtm、路由与错误模型，并用离线测试锁定行为。

**Architecture:** 新增 `keygen` 与 `nginxfmt` 纯算法包；controller 只保留路由与参数校验；SVP 改为可注入来源的聚合器；mailtm 精简为按需轮询客户端；utils 收缩到实际使用的 HTTP、字符串与时间函数。

**Tech Stack:** Go 1.27、Gin、resty v2、goquery、chromedp、`archive/zip`、`math/big`、`net/http/httptest`。

**Spec:** `docs/superpowers/specs/2026-12-28-tool-gin-refactor-design.md`

## Global Constraints

- 不执行 git commit；所有改动留在工作区，由用户确认后统一提交。
- 不新增第三方依赖；新算法只使用标准库。
- 保留 SVP 抓取 URL、请求参数、解析规则与 ChromeDP 兜底。
- 所有测试必须离线运行，不得访问外网。
- 不修改 `go_pack_embed.sh` 与 `static/css/pure-min.css` 的本地未提交改动。
- 注释使用中文，不引用文档章节号。
- 每个任务结束运行 `gofmt -l`、`go vet ./...`、`go build ./...` 与相关测试。

## Review Focus

- NGINX 单行多分号产生的孤立 `;` 行与连续空行折叠：Go 版必须逐字节复现 Python 输出（Task 5 的 `multi`、`blank` 黄金样本）。
- NetSarang 校验和依赖 Python 对负数取模的向下取整语义：固定日期与随机段的 key 必须精确匹配 `240102-111123-999321`（Task 2）。
- MobaXterm `Pro.key` 的字节内容与 zip 条目名必须匹配黄金值（Task 3）。
- `/svp` 首次刷新进行中，第二个并发请求应返回缓存或 `ErrRefreshing`，不得 panic 或阻塞（Task 10）。
- mail.tm 的 401/403/404 必须归类为账号失效并触发一次账号重建（Task 9）。

---

### Task 1: 冻结黄金样本与基线

**Files:**
- Create: `nginxfmt/testdata/basic.conf`、`basic.expected`
- Create: `nginxfmt/testdata/multi.conf`、`multi.expected`
- Create: `nginxfmt/testdata/quotes.conf`、`quotes.expected`
- Create: `nginxfmt/testdata/variables.conf`、`variables.expected`
- Create: `nginxfmt/testdata/comments.conf`、`comments.expected`
- Create: `nginxfmt/testdata/rewrite.conf`、`rewrite.expected`
- Create: `nginxfmt/testdata/blank.conf`、`blank.expected`

**Interfaces:**
- Consumes: 当前 `pyutils/nginxfmt.py`（仅用于生成黄金样本，Task 8 删除）。
- Produces: 后续 `nginxfmt` 黄金测试使用的输入/期望文件。

- [ ] **Step 1: 创建输入样本**

```bash
mkdir -p nginxfmt/testdata
cat > nginxfmt/testdata/basic.conf <<'EOF'
server {
listen 80;
  location / {
proxy_pass http://127.0.0.1:8080;
}
}
EOF
cat > nginxfmt/testdata/multi.conf <<'EOF'
server { listen 80; server_name a b; location / { root html; index index.html; } }
EOF
cat > nginxfmt/testdata/quotes.conf <<'EOF'
server {
set $a "x;y{z}";
log_format main "$remote_addr - $request";
}
EOF
cat > nginxfmt/testdata/variables.conf <<'EOF'
http {
map $http_upgrade $connection_upgrade {
default upgrade;
'' close;
}
server { listen ${port}; }
}
EOF
cat > nginxfmt/testdata/comments.conf <<'EOF'
# top comment
server {
# inner comment
listen 80; # trailing comment
}
EOF
cat > nginxfmt/testdata/rewrite.conf <<'EOF'
server {
rewrite ^/a/(.*)$ /b/$1 last;
location / { try_files $uri $uri/ /index.html; }
}
EOF
cat > nginxfmt/testdata/blank.conf <<'EOF'


server {


listen 80;


}


EOF
```

- [ ] **Step 2: 用 Python 的格式化函数生成期望输出（LF，不含 `print` 额外空行）**

```bash
for f in basic multi quotes variables comments rewrite blank; do
  python -c "import sys;sys.path.insert(0,'pyutils');import nginxfmt;sys.stdout.buffer.write(nginxfmt.format_config_contents(sys.argv[1]).encode())" \
    "$(cat nginxfmt/testdata/$f.conf)" > "nginxfmt/testdata/$f.expected"
done
```

- [ ] **Step 3: 验证期望文件为 LF 且末尾恰有一个换行**

```bash
for f in nginxfmt/testdata/*.expected; do
  printf '%s: ' "$f"
  tail -c 2 "$f" | od -An -t x1
done
```

Expected: 每个文件末尾两字节为 `0a` 结尾的组合（如 `7d 0a` 或 `0a 0a`），且文件中不出现 `0d`。

- [ ] **Step 4: 建立基线**

Run: `go build ./... && go vet ./... && go test ./reptile -run 'TestDecodeCfEmail|TestProcessSvpLinks|TestIsLatestTime|TestExtractLinksFromSection|TestYouneedTodayLinks'`
Expected: 构建与 vet 无输出错误，五个离线测试 PASS。

---

### Task 2: keygen NetSarang 算法

**Files:**
- Create: `keygen/netsarang.go`
- Test: `keygen/netsarang_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `func NormalizeNetsarangProduct(app string) (string, bool)`
  - `func NetsarangKey(product string, version int) (string, error)`
  - 包内：`func netsarangKey(product string, version int, issueDate time.Time, randomSuffix int) (string, error)`
  - 包内：`func netsarangChecksum(pre string) int`

- [ ] **Step 1: 写失败测试**

```go
package keygen

import (
	"testing"
	"time"
)

func TestNetsarangKeyGolden(t *testing.T) {
	got, err := netsarangKey("Xshell", 6, time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), 123)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "240102-111123-999321" {
		t.Fatalf("got %q, want %q", got, "240102-111123-999321")
	}
}

func TestNetsarangKeyRejectsUnknownProduct(t *testing.T) {
	if _, err := NetsarangKey("Nope", 6); err == nil {
		t.Fatal("expected error for unknown product")
	}
}

func TestNetsarangKeyRejectsDateBeforePublish(t *testing.T) {
	_, err := netsarangKey("Xshell", 6, time.Date(2018, 1, 1, 0, 0, 0, 0, time.UTC), 1)
	if err == nil {
		t.Fatal("expected error for issue date before publish date")
	}
}

func TestNormalizeNetsarangProduct(t *testing.T) {
	cases := map[string]string{
		"xshell":      "Xshell",
		"xshellplus":  "Xshell Plus",
		"xshell plus": "Xshell Plus",
		"powersuite":  "Xmanager",
		"Xftp":        "Xftp",
	}
	for in, want := range cases {
		got, ok := NormalizeNetsarangProduct(in)
		if !ok || got != want {
			t.Fatalf("NormalizeNetsarangProduct(%q) = %q,%v; want %q,true", in, got, ok, want)
		}
	}
	if _, ok := NormalizeNetsarangProduct("unknown"); ok {
		t.Fatal("expected unknown product to be rejected")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./keygen -run TestNetsarang -v`
Expected: FAIL，提示 `netsarangKey`/`NormalizeNetsarangProduct` 未定义。

- [ ] **Step 3: 实现**

```go
func NetsarangKey(product string, version int) (string, error) {
	return netsarangKey(product, version, time.Now(), rand.Intn(1000))
}
```

实现要点：

- 产品码表：`Xmanager:0`、`Xshell:1`、`Xlpd:2`、`Xfile:3`、`Xftp:4`、`Xmanager 3D:5`、`Xmanager Enterprise:6`、`Xshell Plus:7`。
- 别名归一化（大小写不敏感）：`xshell`、`xftp`、`xlpd`、`xmanager`、`xshellplus`/`xshell plus`、`powersuite`→`Xmanager`，以及全部规范名。
- 发布日期表按 Python `ProductPublishList` 逐条移植；仅当产品与版本都匹配且发布日期晚于 `issueDate` 时报错；没有匹配项不报错（与 Python 一致）。
- 日期校验：年份 ≥ 2002；`issueDate` 不晚于今天 + 7 天。
- 拼装：`fmt.Sprintf("%02d%02d%02d-%02d%d%03d-%03d", year-2000, month, day, 0x0B, code, randomSuffix, 999)`。
- 校验和必须复刻 Python 对 `-1000` 取模的向下取整语义：

```go
// pythonFloorModNeg1000 复刻 Python 中 x % -1000 的向下取整结果，值域 (-1000, 0]。
func pythonFloorModNeg1000(x int) int {
	r := x % 1000 // Go 余数符号跟随被除数
	if r > 0 {
		r -= 1000
	}
	return r
}
```

遍历 `pre` 中非 `-`、`8`、`9` 的字符，`checkSum = pythonFloorModNeg1000((9-place)*checkSum)`，最后 `((checkSum+int(pre[9]-'0'))%1000+1000)%1000`，以 `%03d` 追加。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./keygen -run TestNetsarang -v`
Expected: PASS（含 `TestNetsarangKeyGolden`）。

---

### Task 3: keygen MobaXterm 算法

**Files:**
- Create: `keygen/moba.go`
- Test: `keygen/moba_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `func MobaXtermLicense(major, minor int) ([]byte, error)`（返回 zip 字节）
  - 包内：`func mobaLicense(major, minor int) string`
  - 包内：`func variantBase64Encode(data []byte) string`
  - 包内：`func variantBase64Decode(s string) ([]byte, error)`
  - 包内：`func encryptBytes(key int, bs []byte) []byte`

- [ ] **Step 1: 写失败测试**

```go
package keygen

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
)

func TestMobaLicenseGolden(t *testing.T) {
	if got := mobaLicense(21, 0); got != "1#woytu|210#1#213060#0#0#0#" {
		t.Fatalf("got %q", got)
	}
}

func TestMobaXtermLicenseZip(t *testing.T) {
	data, err := MobaXtermLicense(21, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != "Pro.key" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry: %v", err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read entry: %v", err)
		}
		const want = "2s2PnEDP9Qje5h3a5tme5tHe+h3a4tGerh3a"
		if string(b) != want {
			t.Fatalf("Pro.key = %q, want %q", string(b), want)
		}
		return
	}
	t.Fatal("Pro.key entry not found")
}

func TestVariantBase64RoundTrip(t *testing.T) {
	for _, in := range [][]byte{[]byte("a"), []byte("ab"), []byte("abc"), []byte("hello world")} {
		enc := variantBase64Encode(in)
		got, err := variantBase64Decode(enc)
		if err != nil {
			t.Fatalf("decode %q: %v", enc, err)
		}
		if !bytes.Equal(got, in) {
			t.Fatalf("round trip %q -> %q", in, got)
		}
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./keygen -run TestMoba -v`
Expected: FAIL，符号未定义。

- [ ] **Step 3: 实现**

- 变体 Base64 表：`ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=`；每 3 字节按小端拼成 24 位，输出 4 个字符；余 1 字节输出 2 字符，余 2 字节输出 3 字符。
- `encryptBytes`：`out[i] = bs[i] ^ ((key>>8)&0xff)`，随后 `key = int(out[i])&key | 0x482D`。
- `mobaLicense`：`fmt.Sprintf("%d#%s|%d%d#%d#%d3%d6%d#%d#%d#%d#", 1, "woytu", major, minor, 1, major, minor, minor, 0, 0, 0)`。
- `MobaXtermLicense`：校验 `major/minor >= 0`；`license := mobaLicense`；`proKey := variantBase64Encode(encryptBytes(0x787, []byte(license)))`；用 `archive/zip` 内存写入条目 `Pro.key`（默认 Store，与 Python 一致），返回字节。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./keygen -run TestMoba -v && go test ./keygen -run TestVariantBase64RoundTrip -v`
Expected: PASS，`Pro.key` 精确等于黄金值。

---

### Task 4: keygen Registry Workshop 算法

**Files:**
- Create: `keygen/registryworkshop.go`
- Test: `keygen/registryworkshop_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `func RegistryWorkshopCode(count int) (string, error)`
  - 包内：`func registryWorkshopCode(name string, count int, random [4]byte) (string, error)`

- [ ] **Step 1: 写失败测试**

```go
package keygen

import (
	"encoding/hex"
	"math/big"
	"testing"
)

func TestRegistryWorkshopCodeGolden(t *testing.T) {
	got, err := registryWorkshopCode("woytu", 10, [4]byte{1, 2, 3, 4})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	const want = "01db977cf7be3399796cea77b6326eb1ea94065af5a45b109125b2276218b190de769b8f9374fd29f4333ca96b1afde129595137132a2a4bd2e41808824ed399"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRegistryWorkshopCodePayload(t *testing.T) {
	code, err := registryWorkshopCode("woytu", 10, [4]byte{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hex.DecodeString(code)
	if err != nil {
		t.Fatal(err)
	}
	c := new(big.Int).SetBytes(raw)
	m := new(big.Int).Exp(c, registryE, registryN)
	k := (registryN.BitLen() + 7) / 8
	padded := m.FillBytes(make([]byte, k))
	if padded[0] != 0 || padded[1] != 1 {
		t.Fatalf("bad PKCS#1 prefix: %x", padded[:2])
	}
	sep := -1
	for i := 2; i < len(padded); i++ {
		if padded[i] == 0 {
			sep = i
			break
		}
		if padded[i] != 0xff {
			t.Fatalf("bad padding at %d", i)
		}
	}
	if sep < 0 {
		t.Fatal("padding separator not found")
	}
	msg := padded[sep+1:]
	want := "woytu\n10\n" + string([]byte{1, 2, 3, 4})
	if string(msg) != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
}

func TestRegistryWorkshopCodeBounds(t *testing.T) {
	for _, count := range []int{0, 501} {
		if _, err := RegistryWorkshopCode(count); err == nil {
			t.Fatalf("expected error for count %d", count)
		}
	}
	if _, err := RegistryWorkshopCode(1); err != nil {
		t.Fatalf("count 1 should be valid: %v", err)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./keygen -run TestRegistry -v`
Expected: FAIL，符号未定义。

- [ ] **Step 3: 实现**

- 包级常量/变量：`p`、`q` 使用 Python 中的十六进制值；`registryN = p*q`；`registryE = big.NewInt(65537)`；`registryD = new(big.Int).ModInverse(registryE, (p-1)*(q-1))`。
- `registryWorkshopCode`：校验 `1 <= count <= 500`；`msg := []byte(fmt.Sprintf("%s\n%d\n", name, count))`，追加 `random[:]`；`k := (registryN.BitLen()+7)/8`；填充 `0x00 0x01` + `0xff`×(k-3-len(msg)) + `0x00` + msg；`c = m^d mod n`；返回 `hex.EncodeToString(c.FillBytes(make([]byte, k)))`。
- `RegistryWorkshopCode`：用 `crypto/rand.Read` 生成 4 字节后调用内部函数。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./keygen -run TestRegistry -v`
Expected: PASS，黄金值与公钥还原断言均通过。

---

### Task 5: nginxfmt 包

**Files:**
- Create: `nginxfmt/formatter.go`
- Test: `nginxfmt/formatter_test.go`
- Test data: `nginxfmt/testdata/*.conf`、`*.expected`（Task 1）

**Interfaces:**
- Consumes: Task 1 的黄金样本。
- Produces: `func Format(contents string) string`

- [ ] **Step 1: 写失败测试**

```go
package nginxfmt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatGolden(t *testing.T) {
	entries, err := filepath.Glob("testdata/*.conf")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no golden inputs found")
	}
	for _, in := range entries {
		name := strings.TrimSuffix(filepath.Base(in), ".conf")
		t.Run(name, func(t *testing.T) {
			input, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", name+".expected"))
			if err != nil {
				t.Fatal(err)
			}
			if got := Format(string(input)); got != string(want) {
				t.Fatalf("output mismatch\n--- got ---\n%q\n--- want ---\n%q", got, string(want))
			}
		})
	}
}

func TestFormatEmpty(t *testing.T) {
	if got := Format(""); got != "\n" {
		t.Fatalf("Format(\"\") = %q, want %q", got, "\n")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./nginxfmt -v`
Expected: FAIL，`Format` 未定义。

- [ ] **Step 3: 实现**

按 `pyutils/nginxfmt.py` 逐函数移植，函数名保持语义对应：

- `stripLine`：`strings.TrimSpace`；以 `#` 开头原样返回；按 `"` 分割，引号外把连续空白折叠为单个空格，引号内原样，最后用 `"` 拼回。
- `countMultiSemicolon`：引号外统计 `;`；引号内出现引号时 `q=1`。
- `multiSemicolon`：引号外把 `;` 替换为 `;\n`。
- `applyVariableTags`：`\$\{\s*([0-9A-Za-z_]+)\s*\}` 替换为开标签 + 变量名 + 闭标签；`stripVariableTags` 反向替换为 `${name}`。
- `applyBracketTags`：逐 rune 扫描，引号（`'`/`"` 且前一字符不是 `\`）内把 `{`/`}` 替换为括号标签；`stripBracketTags` 反向。
- `cleanLines`：递归处理：先 `stripLine` 与变量标签；空行保留；`#` 开头还原变量标签；否则按分号计数逻辑拆分；`rewrite` 开头整行保留；其余按 `{`/`}` 拆分为多行。
- `joinOpeningBracket`：独立的 `{` 行并入上一行。
- `performIndentation`：以 4 个空格为一级；`#` 行不参与括号层级；以 `}` 结尾先减一级，以 `{` 结尾后加一级。
- 最终用 `(?m)` 的 `\n{3,}`→`\n\n\n`、`^\n`→``、`\n$`→``，返回 `text + "\n"`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./nginxfmt -v`
Expected: 7 个黄金子测试与 `TestFormatEmpty` 全部 PASS。

---

### Task 6: 路由与响应模型重构

**Files:**
- Delete: `router.go`
- Modify: `app.go`（`newRouter`、路由注册、中间件）
- Modify: `controller.go`（handler 签名改为 `func(c *gin.Context)`）
- Modify: `result.go`（精简为统一响应助手）
- Test: `main_test.go`

**Interfaces:**
- Consumes: 现有所有 handler 行为。
- Produces:
  - `func newRouter() *gin.Engine`
  - `func respondOK(c *gin.Context, message string, data any)`
  - `func respondError(c *gin.Context, status int, message string)`
  - `type Response struct { Code int; Message string; Data any }`

- [ ] **Step 1: 写失败测试**

```go
package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSystemInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/SystemInfo", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var resp Response
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != http.StatusOK {
		t.Fatalf("code = %d", resp.Code)
	}
	data, ok := resp.Data.(map[string]any)
	if !ok || data["Version"] == nil {
		t.Fatalf("unexpected data: %#v", resp.Data)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test . -run TestSystemInfo -v`
Expected: FAIL，`newRouter` 未定义。

- [ ] **Step 3: 实现**

- `result.go` 只保留 `Response`、`respondOK`、`respondError`；删除 `MsgFlags`、`GetMsg`、`Result`、`ErrorByCode`、`BindAndValidate` 与业务码常量。
- `app.go` 新增 `newRouter()`：创建 `gin.Default()`，`Use(FilterNoCache)`，`SetTrustedProxies(nil)`，`template.Must(template.ParseFS(local, "static/html/*.html"))`，注册：
  - `GET /` → `WebRoot`
  - `POST /getKey` → `GetKey`
  - `POST /SystemInfo` → `SystemInfo`
  - `POST /getXshellUrl` → `GetNetSarangDownloadUrl`
  - `GET /nginx-format` → `NginxFormatIndex`
  - `POST /nginx-format` → `NginxFormatPython`（Task 8 改名）
  - `Any /navicat` → `GetNavicatDownloadUrl`
  - `GET /svp`、`GET /svp/:id` → `GetSvp`
  - `StaticFS /static` → `EmbedFolder(local, "static")`
- `run()` 改为 `router := newRouter()` 后直接 `router.Run(Port())`；删除重复的 `gin.Recovery`、`Use`、`SetTrustedProxies` 与注释块。
- 所有 handler 签名改为 `func(c *gin.Context)`，内部 `ctx.C` 改为 `c`；`ctx.SuccessJSON(msg, data)` 改为 `respondOK(c, msg, data)`；`ctx.ErrorJSON(code, msg)` 改为 `respondError(c, http.StatusBadRequest, msg)`；`ctx.SystemErrorJSON(_, msg)` 改为 `respondError(c, http.StatusInternalServerError, msg)`。
- `GetNavicatDownloadUrl` 改为安全断言：`link, ok := result["download_link"].(string); if !ok || link == "" { respondError(c, 500, "系统错误！"); return }`。
- 删除 `router.go`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test . -run TestSystemInfo -v && go build ./...`
Expected: PASS，构建通过。

---

### Task 7: 删除不可达 handler 与 app 死代码

**Files:**
- Modify: `controller.go`
- Modify: `app.go`
- Test: `main_test.go`（保持）

**Interfaces:**
- Consumes: Task 6 的 `*gin.Context` handler。
- Produces: 更小的 `controller.go`/`app.go`，后续任务只面对保留代码。

- [ ] **Step 1: 删除 controller 死代码**

删除以下函数与常量：`UnifiedUpload`、`handleSimpleUpload`、`handleChunkedUpload`、`isUploadComplete`、`mergeChunks`、`UnifiedDownload`、`MultiThreadDownloadByUrl`、`getClientIP`、`GetKeyInfo`、`uploadDir`、`tempDir`。删除对应注释块与 import（`mime/multipart`、`sort`、`strconv` 等按编译结果清理）。

- [ ] **Step 2: 删除 app 死代码**

删除 `TokenSalt`、`Authorize`、`Cors`、`EmbedDir`；`FilterNoCache` 保留。删除 `strings`、`utils.MD5` 等不再使用的 import。

- [ ] **Step 3: 验证**

Run: `gofmt -l . && go vet ./... && go build ./... && go test . -run TestSystemInfo -v`
Expected: gofmt 无输出，vet/build 无错误，测试 PASS。

---

### Task 8: 接线 keygen/nginxfmt、移除 Python 运行时、前端错误回调

**Files:**
- Modify: `controller.go`
- Modify: `app.go`
- Modify: `main.go`
- Modify: `static/js/index.js`
- Modify: `README.md`
- Delete: `pyutils/`（含 `py_test.go`）、`temp.go`、`utils/exec.go`
- Test: `main_test.go`

**Interfaces:**
- Consumes: `keygen.NetsarangKey`、`keygen.MobaXtermLicense`、`keygen.RegistryWorkshopCode`、`nginxfmt.Format`。
- Produces: 无 Python 依赖的 `GetKey`、`NginxFormat` 与可测试 handler。

- [ ] **Step 1: 写失败测试**

```go
package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func postForm(t *testing.T, r *gin.Engine, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	return w
}

func TestGetKeyNetsarang(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{"company": {"netsarang"}, "app": {"Xshell"}, "version": {"7"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{6}-11\d{4}-\d{6}$`).MatchString(resp.Data.Key) {
		t.Fatalf("key = %q", resp.Data.Key)
	}
}

func TestGetKeyTorchsoft(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{"company": {"torchsoft"}, "app": {"Registry Workshop"}, "version": {"1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var resp struct {
		Data struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(resp.Data.Key) {
		t.Fatalf("key = %q", resp.Data.Key)
	}
}

func TestGetKeyMobatekReturnsZipWithoutWritingFile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(filepath.Dir(exe), "Custom.mxtpro")
	_ = os.Remove(target)
	w := postForm(t, r, "/getKey", url.Values{"company": {"mobatek"}, "app": {"MobaXterm"}, "version": {"21.0"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatalf("handler wrote %s; it must stream the zip in memory", target)
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name == "Pro.key" {
			rc, _ := f.Open()
			_, _ = io.ReadAll(rc)
			_ = rc.Close()
			return
		}
	}
	t.Fatal("Pro.key not found")
}

func TestGetKeyRejectsUnknownCompany(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	w := postForm(t, r, "/getKey", url.Values{"company": {"nope"}, "app": {"x"}, "version": {"1"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestNginxFormatPost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newRouter()
	input, err := os.ReadFile("nginxfmt/testdata/basic.conf")
	if err != nil {
		t.Fatal(err)
	}
	w := postForm(t, r, "/nginx-format", url.Values{"code": {string(input)}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var resp struct {
		Data struct {
			Contents string `json:"contents"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(resp.Data.Contents, "\n") || strings.HasSuffix(resp.Data.Contents, "\n\n") {
		t.Fatalf("expected exactly one trailing newline, got %q", resp.Data.Contents)
	}
	if !strings.HasPrefix(resp.Data.Contents, "server {\n    listen 80;") {
		t.Fatalf("unexpected formatting: %q", resp.Data.Contents)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test . -run 'TestGetKey|TestNginxFormat' -v`
Expected: `TestGetKeyMobatekReturnsZipWithoutWritingFile` 或 `TestNginxFormatPost` FAIL（当前写文件/多一个换行），其余可能因 Python 成功而通过。

- [ ] **Step 3: 实现 handler**

`GetKey`：

```go
func GetKey(c *gin.Context) {
	company := c.PostForm("company")
	app := c.PostForm("app")
	version := c.PostForm("version")
	if utils.IsStringEmpty(company) {
		respondError(c, http.StatusBadRequest, "请选择公司")
		return
	}
	if utils.IsStringEmpty(app) {
		respondError(c, http.StatusBadRequest, "请选择产品")
		return
	}
	if utils.IsStringEmpty(version) {
		respondError(c, http.StatusBadRequest, "请选择版本")
		return
	}
	switch company {
	case "netsarang":
		v, err := strconv.Atoi(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, "版本不正确")
			return
		}
		key, err := keygen.NetsarangKey(app, v)
		if err != nil {
			respondError(c, http.StatusBadRequest, err.Error())
			return
		}
		respondOK(c, "获取key成功", gin.H{"key": key})
	case "mobatek":
		major, minor, err := parseMobaVersion(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, "版本不正确")
			return
		}
		data, err := keygen.MobaXtermLicense(major, minor)
		if err != nil {
			respondError(c, http.StatusInternalServerError, "系统错误！")
			return
		}
		c.Header("Content-Disposition", `attachment; filename="Custom.mxtpro"`)
		c.Data(http.StatusOK, "application/octet-stream", data)
	case "torchsoft":
		count, err := strconv.Atoi(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, "许可证数量不正确")
			return
		}
		code, err := keygen.RegistryWorkshopCode(count)
		if err != nil {
			respondError(c, http.StatusBadRequest, err.Error())
			return
		}
		respondOK(c, "获取key成功", gin.H{"key": code})
	default:
		respondError(c, http.StatusBadRequest, "请选择公司")
	}
}
```

`parseMobaVersion`：`strings.SplitN(version, ".", 2)`，`major` 必填整数，缺少 `minor` 视为 0，负数报错。

`NginxFormat`（由 `NginxFormatPython` 改名）：

```go
func NginxFormat(c *gin.Context) {
	code := c.PostForm("code")
	if utils.IsStringEmpty(code) {
		respondError(c, http.StatusBadRequest, "请输入配置代码")
		return
	}
	respondOK(c, "请求成功", gin.H{"contents": nginxfmt.Format(code)})
}
```

- [ ] **Step 4: 删除 Python 运行时**

- 删除 `pyutils/`、`temp.go`、`utils/exec.go`、`ExecuteScriptError`。
- `app.go`：`//go:embed static` 只嵌入静态资源；删除 `init()` 与 `CreateTmpFiles` 调用；`local` 仍供模板与静态文件使用。
- `main.go`：删除信号处理、`DestroyTempDir` 与注释块，只保留日志设置与 `run()`。
- 删除 `controller.go` 中 `utils.OsPath` 等不再使用的引用。

- [ ] **Step 5: 前端调整**

`static/js/index.js`：

- 新增错误提示助手（模块作用域）：

```js
function showAjaxError(xhr, fallback) {
    const show = (msg) => layer.msg(msg || fallback, {icon: 5});
    const response = xhr.response;
    if (response instanceof Blob) {
        const reader = new FileReader();
        reader.onload = () => {
            try {
                show(JSON.parse(reader.result).message);
            } catch (e) {
                show(fallback);
            }
        };
        reader.readAsText(response, 'UTF-8');
        return;
    }
    show((xhr.responseJSON && xhr.responseJSON.message) || fallback);
}
```

- `/getKey` 的 jQuery 分支补 `error: (xhr) => showAjaxError(xhr, "获取key失败")`；Moba 分支的自定义 `http.ajax` 的 `error` 中调用 `showAjaxError(xhr, "获取key失败")`。
- `/getXshellUrl` 补 `error: (xhr) => { layer.close(index); showAjaxError(xhr, "获取下载地址失败"); }`。
- `onlineBeautifier` 的地址改为 `/nginx-format`，`result.msg` 改为 `result.message`，补 `error: (xhr) => showAjaxError(xhr, "格式化失败")`。

- [ ] **Step 6: README**

在“功能”后补充一句：所有工具均为 Go 原生实现，运行时不依赖 Python。

- [ ] **Step 7: 验证**

Run: `gofmt -l . && go vet ./... && go build ./... && go test . -run 'TestGetKey|TestNginxFormat|TestSystemInfo' -v`
Expected: 全部 PASS；`grep -ri "python\|pyutils" --include=*.go .` 无输出。

---

### Task 9: mailtm 精简与 NetSarang 服务重构

**Files:**
- Rewrite: `mailtm/client.go`、`mailtm/account.go`、`mailtm/message.go`、`mailtm/endpoints.go`
- Delete: `mailtm/domain.go`、`mailtm/helper.go`、`mailtm/README.md`
- Modify: `reptile/netsarang.go`
- Delete: `reptile/mail.go`、`reptile/mail_test.go`
- Modify: `controller.go`（`GetNetSarangDownloadUrl` 调用带 ctx）
- Modify: `app.go`（`run` 启动每日任务）
- Test: `mailtm/client_test.go`、`reptile/netsarang_test.go`

**Interfaces:**
- Consumes: `tool-gin/utils` 的 HTTP 函数。
- Produces:
  - `mailtm.DefaultBaseURL`
  - `func mailtm.NewClient(baseURL string) *Client`
  - `func (c *Client) NewAccount(ctx context.Context) (*Account, error)`
  - `func (a *Account) Address() string`
  - `func (a *Account) WaitMessage(ctx context.Context) (Message, error)`
  - `type mailtm.APIError struct { Status int }`
  - `func mailtm.IsAccountInvalid(err error) bool`
  - `func reptile.NetsarangGetInfo(ctx context.Context, product string) (string, error)`
  - `func reptile.StartNetsarangTasks(ctx context.Context)`
  - `func (s *NetsarangService) withAccount(ctx context.Context, fn func(*mailtm.Account) error) error`

- [ ] **Step 1: 写失败测试**

`mailtm/client_test.go`：

```go
package mailtm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/domains":
			_, _ = w.Write([]byte(`{"hydra:member":[{"domain":"example.test"}]}`))
		case r.URL.Path == "/accounts" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"token":"tok","id":"acc1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	c.pollInterval = 5 * time.Millisecond
	acc, err := c.NewAccount(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(acc.Address(), "@example.test") {
		t.Fatalf("address = %q", acc.Address())
	}
}

func TestWaitMessage(t *testing.T) {
	var listCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/messages":
			listCalls++
			if listCalls < 2 {
				_, _ = w.Write([]byte(`{"hydra:member":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"hydra:member":[{"id":"m1"}]}`))
		case r.URL.Path == "/messages/m1":
			_, _ = w.Write([]byte(`{"id":"m1","text":"hello"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), bearer: "t"}
	acc.client.pollInterval = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	msg, err := acc.WaitMessage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Text != "hello" {
		t.Fatalf("text = %q", msg.Text)
	}
}

func TestWaitMessageTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hydra:member":[]}`))
	}))
	defer srv.Close()
	acc := &Account{client: NewClient(srv.URL), bearer: "t"}
	acc.client.pollInterval = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := acc.WaitMessage(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestIsAccountInvalid(t *testing.T) {
	if !IsAccountInvalid(&APIError{Status: http.StatusUnauthorized}) {
		t.Fatal("401 must be invalid")
	}
	if !IsAccountInvalid(&APIError{Status: http.StatusNotFound}) {
		t.Fatal("404 must be invalid")
	}
	if IsAccountInvalid(&APIError{Status: http.StatusInternalServerError}) {
		t.Fatal("500 must not be invalid")
	}
	if IsAccountInvalid(errors.New("x")) {
		t.Fatal("plain error must not be invalid")
	}
}
```

`reptile/netsarang_test.go`：

```go
package reptile

import (
	"context"
	"net/http"
	"testing"

	"tool-gin/mailtm"
)

func TestWithAccountRecreatesOnInvalid(t *testing.T) {
	created := 0
	s := NewNetsarangService(mailtm.NewClient("http://127.0.0.1"))
	s.newAccount = func(context.Context) (*mailtm.Account, error) {
		created++
		return &mailtm.Account{}, nil
	}
	calls := 0
	err := s.withAccount(context.Background(), func(*mailtm.Account) error {
		calls++
		if calls == 1 {
			return &mailtm.APIError{Status: http.StatusUnauthorized}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if created != 2 || calls != 2 {
		t.Fatalf("created=%d calls=%d, want 2/2", created, calls)
	}
}

func TestNormalizeNetsarangProduct(t *testing.T) {
	if _, _, ok := normalizeNetsarangProduct("Xshell Plus"); !ok {
		t.Fatal("Xshell Plus should be supported")
	}
	if _, _, ok := normalizeNetsarangProduct("nope"); ok {
		t.Fatal("unknown product must be rejected")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./mailtm ./reptile -run 'TestNewAccount|TestWaitMessage|TestIsAccountInvalid|TestWithAccount|TestNormalizeNetsarangProduct' -v`
Expected: FAIL，新类型/函数未定义。

- [ ] **Step 3: 实现 mailtm**

- `Client{baseURL string; http *http.Client; pollInterval time.Duration}`；`NewClient` 设置 15s 超时与 3s 轮询。
- `do(ctx, method, path, body, bearer) (status int, data []byte, err error)`：JSON 请求；非 2xx 返回 `&APIError{Status}`。
- `NewAccount`：GET `/domains` 取第一个域名；随机 16 位用户名/密码；POST `/accounts` 期望 201；POST `/token` 取 `token`。
- `WaitMessage`：GET `/messages?page=1` 记录最新 ID；ticker 轮询；发现新 ID 后 GET `/messages/{id}` 返回；ctx 结束返回 `ctx.Err()`。
- `APIError` 与 `IsAccountInvalid`：401/403/404 为 true。
- 删除未使用的登录、删除、标记、附件等 API。

- [ ] **Step 4: 实现 Netsarang 服务**

- `normalizeNetsarangProduct(app string) (cacheKey, productName string, ok bool)`：lower-case 映射；缓存键用规范名，产品名用页面 `productName`（如 `xshell-download`）。
- 包级默认实例：`var defaultNetsarang = NewNetsarangService(mailtm.NewClient(mailtm.DefaultBaseURL))`；`NetsarangGetInfo(ctx, product)` 委托其 `GetInfo`。
- `NetsarangService` 字段：`mu`、`cache map[string]NetsarangInfo`、`accountMu`、`account *mailtm.Account`、`client *mailtm.Client`、`newAccount func(context.Context) (*mailtm.Account, error)`、`now func() time.Time`。
- `NewNetsarangService(client *mailtm.Client)`：初始化 map，`now=time.Now`；`newAccount` 在 `client != nil` 时委托 `client.NewAccount`（测试可整体替换该字段）。
- `GetInfo(ctx, product)`：归一化；当日缓存命中直接返回；`withAccount` 内发邮件并等待消息（30s 超时）；解析 token、语言、下载地址；`strings.Replace(..., ".exe", "r.exe", -1)`；写缓存（加锁）。
- `withAccount`：取/建账号（`accountMu`）；执行 `fn`；若 `mailtm.IsAccountInvalid(err)` 则丢弃账号、重建并重试一次；第二次失败直接返回。
- 发邮件逻辑沿用原 `netsarangSendMail` 的请求与解析：GET `https://www.xshell.com/zh/<productName>`，goquery 取最后一个 `form[novalidate]`，收集 input，填 `user_name`/`email`/`productName`，POST `https://update.xshell.com<action>`；用 `utils.HttpReadBody`/`utils.HttpReadBodyJsonMap` 替代原 `utils.HttpClient`；`result`/`errorCounter` 安全断言。
- 语言映射保持：en→2、ko→1、zh→3、ru→8、pt→9，默认 `"en"`。
- `StartNetsarangTasks(ctx)`：`go defaultNetsarang.startDailyRefresh(ctx)`；首次立即刷新，之后 24 小时 ticker；对 6 个产品逐个 `GetInfo` 并记录错误。
- 删除 `reptile/mail.go`、`reptile/mail_test.go` 与 `netsarang.go` 中全部 ChromeDP 链路（`NetsarangDownloadAllDP`、`GetInfoUrlDP`、`NetsarangGetMailDP`、`NetsarangGetInfoDP`、`NetsarangSendMailDP`、`NetsarangGetUrlDP`）。

- [ ] **Step 5: 接线 controller 与启动任务**

- `GetNetSarangDownloadUrl`：`url, err := reptile.NetsarangGetInfo(c.Request.Context(), app)`。
- `run()`：`ctx := context.Background(); reptile.StartNetsarangTasks(ctx)`。

- [ ] **Step 6: 验证**

Run: `gofmt -l . && go vet ./... && go build ./... && go test ./mailtm ./reptile -run 'TestNewAccount|TestWaitMessage|TestIsAccountInvalid|TestWithAccount|TestNormalizeNetsarangProduct|TestDecodeCfEmail|TestProcessSvpLinks|TestIsLatestTime|TestExtractLinksFromSection|TestYouneedTodayLinks' -v`
Expected: 全部 PASS。

---

### Task 10: SVP 聚合器重构与 ChromeDP 清理

**Files:**
- Rewrite: `reptile/svp.go`、`reptile/svp_instance.go`
- Modify: `reptile/svp_mail_decode.go`（`ParseSvpHtml` 改为返回 error）
- Modify: `reptile/chromedp.go`（只保留 SVP 需要的函数）
- Delete: `reptile/reptile_test.go`
- Modify: `controller.go`（`GetSvp` 去 recover）
- Modify: `app.go`（启动 SVP 保活）
- Test: `reptile/svp_test.go`
- Test: `reptile/svp_cleanup_test.go`（保留）

**Interfaces:**
- Consumes: `utils.UserAgent`、`utils.IsStringEmpty` 等。
- Produces:
  - `type Source struct { Name string; Fetch func(context.Context) (string, error); KeepAlive func(context.Context) error }`
  - `func NewAggregator(ttl time.Duration, sources ...Source) *Aggregator`
  - `func (a *Aggregator) Get(ctx context.Context) (string, error)`
  - `func (a *Aggregator) StartKeepAlive(ctx context.Context)`
  - `var ErrRefreshing`、`var ErrNoContent`
  - `func GetSvpAll(ctx context.Context) (string, error)`
  - `func StartSvpTasks(ctx context.Context)`
  - 包内：`func runInBrowser(ctx context.Context, url, expr string, steps ...chromedp.Action[chromedp.Void]) (string, error)`
  - 包内：`func parseSvpHtml(htmlContent []byte) (string, error)`
  - 包内：`func randomLower(n int) string`、`func randomMixed(n int) string`

- [ ] **Step 1: 写失败测试**

```go
package reptile

import (
	"context"
	"encoding/base64"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func decode(t *testing.T, s string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAggregatorMergesDedupesAndEncodes(t *testing.T) {
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) { return "x\ny\n", nil }},
		Source{Name: "b", Fetch: func(context.Context) (string, error) { return "y\nz\n", nil }},
	)
	got, err := a.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := "x\ny\nz"; decode(t, got) != want {
		t.Fatalf("got %q, want %q", decode(t, got), want)
	}
}

func TestAggregatorCachesWithinTTL(t *testing.T) {
	var calls int32
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			atomic.AddInt32(&calls, 1)
			return "x", nil
		}},
	)
	for i := 0; i < 3; i++ {
		if _, err := a.Get(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestAggregatorKeepsPreviousResultOnError(t *testing.T) {
	var fail atomic.Bool
	a := NewAggregator(0,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			if fail.Load() {
				return "", errors.New("boom")
			}
			return "x", nil
		}},
	)
	if _, err := a.Get(context.Background()); err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	got, err := a.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if decode(t, got) != "x" {
		t.Fatalf("got %q", decode(t, got))
	}
}

func TestAggregatorReturnsErrNoContent(t *testing.T) {
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) { return "", nil }},
	)
	if _, err := a.Get(context.Background()); !errors.Is(err, ErrNoContent) {
		t.Fatalf("err = %v", err)
	}
}

func TestAggregatorSingleFlight(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			close(entered)
			<-release
			return "x", nil
		}},
	)
	done := make(chan struct{})
	go func() {
		_, _ = a.Get(context.Background())
		close(done)
	}()
	<-entered
	if _, err := a.Get(context.Background()); !errors.Is(err, ErrRefreshing) {
		t.Fatalf("err = %v, want ErrRefreshing", err)
	}
	close(release)
	<-done
}

func TestStartKeepAliveOnlyCallsKeepAliveSources(t *testing.T) {
	var fetches, keeps int32
	a := NewAggregator(time.Minute,
		Source{Name: "a", Fetch: func(context.Context) (string, error) {
			atomic.AddInt32(&fetches, 1)
			return "x", nil
		}, KeepAlive: func(context.Context) error {
			atomic.AddInt32(&keeps, 1)
			return nil
		}},
	)
	ctx, cancel := context.WithCancel(context.Background())
	go a.startKeepAlive(ctx, 5*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	cancel()
	if keeps == 0 {
		t.Fatal("keepalive was not called")
	}
	if fetches != 0 {
		t.Fatalf("fetch was called %d times", fetches)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./reptile -run 'TestAggregator|TestStartKeepAlive' -v`
Expected: FAIL，`Aggregator`/`Source` 未定义。

- [ ] **Step 3: 实现聚合器**

- `Get`：TTL 内返回缓存；`refreshing` 为 true 时返回缓存或 `ErrRefreshing`；否则置位并并发抓取全部来源。
- 每个来源成功且非空才更新 `results[name]`；失败保留旧值并 `log.Println`。
- 按来源注册顺序拼接各来源缓存，按行去重（跳过空行），`strings.Join(parts, "\n")`；为空返回 `ErrNoContent`；否则 base64 编码并写缓存。
- `StartKeepAlive` 调 `startKeepAlive(ctx, 20*time.Minute)`；后者先立即执行一次，再按 ticker 调用所有非 nil `KeepAlive`。
- `dedupeLines(text string) string` 包内实现，行为与 `utils.RemoveDuplicateLines` 一致（跳过空行）。
- UA 懒加载：包级 `sync.Once` 请求 GitHub latest release，15s 超时，失败回退 `utils.UserAgent`。

- [ ] **Step 4: 改写来源函数**

- 五个默认来源，注册顺序固定：`abshare-git`、`abshare-dp`、`abshare-dp1`、`url-reg`、`youneed`。
- 包级默认实例：`var defaultAggregator = NewAggregator(3*time.Minute, ...五个来源...)`；`GetSvpAll(ctx)` 委托其 `Get`；`StartSvpTasks(ctx)` 启动 `defaultAggregator.StartKeepAlive`。
- 全部改为 `func(context.Context) (string, error)`；resty 请求使用 `SetContext(ctx)`。
- `runInBrowser` 接受父 ctx，内部 `context.WithTimeout(ctx, 30*time.Second)`；错误返回而非日志后返回空串。
- `parseSvpHtml` 返回 `(string, error)`，删除所有 `panic`。
- `getSvpAbshareGit` 并发请求 URL，单个失败忽略；`getSvpAbshareDP`/`getSvpAbshareDP1` 保留原有硬编码请求、表单提交与浏览器兜底；`getSvpYouneed` 保留链接提取与 base64 解码。
- DP1 的来源结构设置 `KeepAlive`：调用 `getSvpAbshareDP1(ctx, true)`。
- 删除 `FetchProtocolPattern` 及其测试引用；保留 `schemeReg`、`urlRegex`、`smTime`、`isLatestTime`、`extractLinksFromSection`、`youneedTodayLinks`。
- 把 `utils.RandomLower`/`utils.RandomMixed` 的调用改为包内 `randomLower`/`randomMixed`（`math/rand/v2`）。

- [ ] **Step 5: 清理 ChromeDP 与测试**

- `chromedp.go` 只保留 `newUndetectedContext`、`runInBrowser`、`startDialogHandler`、`logAction`、`AntiDetectionHeadless`、`script`；删除 `Apply`、`actionWithValue`、`listenForNetworkEvent`、`visitWeb`、`Screenshot`、`DoCrawler`、`EvalJS`。
- 删除 `reptile/reptile_test.go`（联网/打开浏览器的手动测试）。
- `GetSvp` handler：

```go
func GetSvp(c *gin.Context) {
	out, err := reptile.GetSvpAll(c.Request.Context())
	if err != nil {
		c.String(http.StatusInternalServerError, err.Error())
		return
	}
	c.String(http.StatusOK, out)
}
```

- `run()`：`reptile.StartSvpTasks(ctx)`，其中 `StartSvpTasks` 启动默认聚合器的 `StartKeepAlive`。

- [ ] **Step 6: 验证**

Run: `gofmt -l . && go vet ./... && go build ./... && go test ./reptile -v`
Expected: 聚合器测试与原有离线测试全部 PASS；`go test ./reptile` 不访问外网。

---

### Task 11: utils 精简

**Files:**
- Delete: `utils/exec.go`（Task 8 已删）、`utils/encrypt.go`、`utils/bytes.go`、`utils/file.go`、`utils/map.go`、`utils/object.go`、`utils/array.go`、`utils/number.go`、`utils/stringbuffer.go`、`utils/stringjoiner.go`、`utils/utils.go`
- Modify: `utils/http.go`、`utils/string.go`、`utils/time.go`
- Rewrite: `utils/utils_test.go`

**Interfaces:**
- Consumes: Task 8–10 完成后的调用点。
- Produces: 仅保留 `UserAgent`、`ContentTypeAXWFU`、`ContentTypeMFD`、`HttpRequest`、`HttpReadBody`、`HttpReadBodyString`、`HttpReadBodyJsonMap`、`IsStringEmpty`、`ToUpper`、`DateEqual`。

- [ ] **Step 1: 写失败测试（GET 参数编码）**

```go
package utils

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHttpRequestEscapesGetParams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("q"); got != "a b&c" {
			t.Fatalf("q = %q", got)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	body, err := HttpReadBodyString(http.MethodGet, srv.URL, "", map[string]string{"q": "a b&c"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body != "ok" {
		t.Fatalf("body = %q", body)
	}
}

func TestIsStringEmpty(t *testing.T) {
	if !IsStringEmpty(" ") || IsStringEmpty("x") {
		t.Fatal("IsStringEmpty failed")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./utils -run 'TestHttpRequestEscapesGetParams|TestIsStringEmpty' -v`
Expected: `TestHttpRequestEscapesGetParams` FAIL（当前 GET 参数未编码）。

- [ ] **Step 3: 精简并修复**

- `http.go`：GET/DELETE 参数改用 `url.Values` 编码；删除 `HttpClient` 结构体、`HttpReadBodyJsonObject`、`HttpReadBodyJsonMapArray`、`HttpReadBodyJsonArray`、`DownFile`、`HttpProxyGet`、`FetchAll`、`fetchURL`；删除未使用的 `ContentTypeTX`/`ContentTypeJson` 与 text/xml 分支（保留 `ContentTypeAXWFU`、`ContentTypeMFD` 和默认 JSON 分支）。
- `string.go`：只保留 `IsStringEmpty`、`ToUpper`。
- `time.go`：只保留 `DateEqual`。
- 删除其余文件；编译错误用于发现遗漏调用点。
- `utils_test.go` 只保留 Step 1 的两个测试；删除针对已删函数的测试。

- [ ] **Step 4: 验证**

Run: `gofmt -l . && go vet ./... && go build ./... && go test ./utils -v`
Expected: 全部 PASS。

---

### Task 12: 收尾、全量验证与冒烟

**Files:**
- Modify: `README.md`（如 Task 8 未完成）
- Modify: `go.mod`/`go.sum`（`go mod tidy`）

**Interfaces:**
- Consumes: 全部前序任务。
- Produces: 最终可交付状态与验证证据。

- [ ] **Step 1: 依赖清理**

Run: `go mod tidy`
Expected: `go.mod` 不再包含 `github.com/felixstrobel/mailtm`，`go.sum` 相应收缩。

- [ ] **Step 2: 静态检查与全量测试**

Run: `gofmt -l . && go vet ./... && go build ./... && go test ./...`
Expected: gofmt 无输出；vet/build 无错误；所有测试 PASS 且不访问外网。

- [ ] **Step 3: 残留引用检查**

Run: `grep -rni "python\|pyutils\|ExecutePython\|CreateTmpFiles\|DestroyTempDir" --include=*.go --include=*.js .`
Expected: 仅可能出现在 `docs/` 或本计划/设计文档中；生产代码无输出。

- [ ] **Step 4: 冒烟测试**

```bash
mkdir -p build
go build -o build/tool-gin-smoke.exe .
./build/tool-gin-smoke.exe -p 18000 &
pid=$!
sleep 3
curl -s -X POST http://127.0.0.1:18000/SystemInfo
curl -s -X POST -d 'company=netsarang&app=Xshell&version=7' http://127.0.0.1:18000/getKey
curl -s -X POST -d 'company=torchsoft&app=Registry%20Workshop&version=1' http://127.0.0.1:18000/getKey
curl -s -X POST -d 'company=mobatek&app=MobaXterm&version=21.0' http://127.0.0.1:18000/getKey -o build/Custom.mxtpro
python -c "import zipfile;print(zipfile.ZipFile('build/Custom.mxtpro').read('Pro.key'))"
curl -s -X POST --data-urlencode "code@nginxfmt/testdata/basic.conf" http://127.0.0.1:18000/nginx-format
curl -s --max-time 120 http://127.0.0.1:18000/svp
kill $pid
```

Expected:

- `SystemInfo` 返回 `{"code":200,...}`。
- NetSarang key 匹配 `^\d{6}-11\d{4}-\d{6}$`。
- Registry key 为 128 位小写十六进制。
- Moba zip 的 `Pro.key` 可读且非空。
- nginx 格式化返回 `server {\n    listen 80;` 且只有一个末尾换行。
- `/svp` 返回 base64 文本；若外部来源不可用，记录 500 与原因，不视为本次失败。
- 页面打开后错误请求能弹出提示，`/getXshellUrl` 失败时 loading 遮罩关闭。

- [ ] **Step 5: 清理冒烟产物并审阅差异**

```bash
rm -f build/Custom.mxtpro build/tool-gin-smoke.exe
git status --short && git diff --stat
```

Expected: 删除与新增文件符合设计清单；无 `Custom.mxtpro`、`tool-gin-smoke.exe` 等生成物。
