# PlutoPrint 测试集

本地测试资产：用 PlutoBook CLI 渲染 `html2pdf/testdata/2.html`，作为 gopdfgo / folio 之外的对照引擎。
**只用于测试，不参与 `go build`、`go:embed` 与正式发布二进制**（不引入 cgo，主程序零改动）。

## 来源与版本

取自 PlutoPrint 交付包 `C:\Users\bajins\Downloads\plutoprint`：

| 目录 | 来源 | 说明 |
| --- | --- | --- |
| `windows-amd64/` | `plutobook-win-x64/bin/` | `html2pdf.exe` + `libplutobook-0.dll` + `fonts/`（fontconfig 配置，随 exe 目录加载） |
| `linux-amd64/` | `bin/linux-amd64/` | `plutoprint`（Go CLI）+ `libplutobook.so.0`，通过 `$ORIGIN` rpath 加载同目录引擎 |
| `linux-arm64/` | `bin/linux-arm64/` + `plutoprint-arm64-portable/` | `plutoprint` + `libplutobook.so.0`（与 linux-amd64 同源），另附 58 个 portable 依赖库（约 65MB），免装系统库 |

- 引擎：PlutoBook 0.21.0
- Go 绑定与 CLI：plutoprint-go 0.1.0
- 三个平台子目录随仓库提交（根 `.gitignore` 已用 `!` 规则取消通用 `*.exe` / `*.dll` 对测试二进制的忽略）。

## 目录结构

```
html2pdf/testdata/plutoprint/
├── README.md                  # 本说明
├── windows-amd64/             # Windows x64（48MB，无额外依赖）
│   ├── html2pdf.exe           # PlutoBook C++ CLI
│   ├── libplutobook-0.dll     # PlutoBook 引擎
│   └── fonts/                 # fontconfig 配置：fonts.conf + conf.d/（23 个 .conf）
├── linux-amd64/               # Linux x86_64（5.9MB，需系统库）
│   ├── plutoprint             # plutoprint-go CLI
│   └── libplutobook.so.0      # PlutoBook 引擎
└── linux-arm64/               # Linux aarch64（70MB，自带 portable 依赖库，免装系统库）
    ├── plutoprint             # plutoprint-go CLI
    ├── libplutobook.so.0      # PlutoBook 引擎
    └── lib*.so.*              # 58 个 portable 依赖库（libicudata.so.76、libcrypto.so.3、libcairo.so.2 等）
```

## 用法

```sh
# 本机一键生成 PDF：运行测试并输出 build/plutoprint-test/2-<os>-<arch>.pdf
./plutoprint_test.sh

# 交叉编译三平台测试程序（windows/amd64、linux/amd64、linux/arm64）
./plutoprint_test.sh build
```

交叉编译产物在 `build/plutoprint-test/html2pdf_<os>_<arch>.test[.exe]`。在目标机上按仓库目录结构
（保持 `html2pdf/` 与其 `testdata/` 同级）进入 `html2pdf` 目录运行，即可选择对应平台二进制并生成 PDF：

```sh
cd html2pdf
../build/plutoprint-test/html2pdf_linux_arm64.test -test.run '^TestPlutoprint' -test.v
```

测试会自动按 `GOOS/GOARCH` 选择 `testdata/plutoprint/` 下对应二进制；平台不支持、二进制缺失或
Linux 缺少运行库时自动 `t.Skip`，不影响 `go test ./...` 在其他环境通过。

## 平台运行条件

- Windows amd64：无额外依赖，`fonts/` 与 exe 同目录即可（字体仍取系统字体，如微软雅黑）。
- Linux amd64：需系统库 `libharfbuzz0b libicu76 libcairo2 libfontconfig1 libcurl4 libpng16-16 libwebp7 libbrotlidec1 libexpat1 zlib1g libturbojpeg0`，glibc ≥ 2.41（Debian 13 / Ubuntu 25.04+）。
- Linux arm64：`linux-arm64/` 已内置 portable 依赖库（`$ORIGIN` rpath 自动加载），无需安装上述系统库，但仍需宿主 glibc ≥ 2.41；除 glibc 核心库（`libc`/`libm`/`libdl`/`libpthread`/`ld-linux-aarch64`）外无外部依赖。
- Linux 二进制需有执行位（测试会尝试自动 `chmod +x`）。

## 校验口径

`TestPlutoprintRendersFixture` 校验：PDF 可解析、页数 ≥ 2、文本层包含代表性中文文本块。
不校验 emoji、缺失字形标记与整页文本块：plutoprint 把 emoji 渲染为位图（文本层无 emoji），
且有序列表序号在文本层映射为控制字符（提取为 U+FFFD）。
