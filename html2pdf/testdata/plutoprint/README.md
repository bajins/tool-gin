# PlutoPrint 测试集

本地测试资产：用 PlutoBook CLI 渲染 `html2pdf/testdata/2.html`，作为 gopdfgo / folio 之外的对照引擎。
**只用于测试，不参与 `go build`、`go:embed` 与正式发布二进制**（不引入 cgo，主程序零改动）。

## 来源与版本

- 引擎：PlutoBook 0.21.0（[plutobook releases](https://github.com/plutoprint/plutobook/releases/tag/v0.21.0)）
- Go 绑定与 CLI：plutoprint-go 0.1.0

| 平台 | 二进制来源 | 说明 |
| --- | --- | --- |
| `linux-arm64/` | 交付包 `plutoprint-arm64-portable/`，随仓库提交 | `plutoprint`（Go CLI）+ `libplutobook.so.0` + 58 个 portable 依赖库（约 70MB），免装系统库 |
| `windows/amd64` | 运行时从 GitHub Releases 下载 `plutobook-0.21.0-win-x64.zip` | 含 `bin/html2pdf.exe` + `bin/libplutobook-0.dll` + `bin/fonts/` |
| `linux/amd64` | 运行时从 GitHub Releases 下载 `plutobook-0.21.0-linux-x64.tar.gz` | 含 `tools/html2pdf`（C++ CLI）+ `lib/libplutobook.so.0.21.0`（静态链接依赖，约 52MB）+ `etc/fonts/` |

发布包 SHA-256（取自 GitHub Release API 的 digest，下载后校验）：

- `plutobook-0.21.0-win-x64.zip`：`4f6499ac0f8d396895c6a0b97eaee0736fe05f74f0f20bd9080531af2b10a8cc`
- `plutobook-0.21.0-linux-x64.tar.gz`：`c271692871dc5b697d3db73003e1062390c1b1f4b4703e86936d557affbcd23f`

非 ARM 平台首次运行时下载并解压到 `build/plutoprint-test/cache/`（已被根 `.gitignore` 的 `build/` 忽略），后续直接复用缓存。

## 目录结构

```
html2pdf/testdata/plutoprint/
├── README.md                  # 本说明
└── linux-arm64/               # Linux aarch64（70MB，随仓库提交，自带 portable 依赖库）
    ├── plutoprint             # plutoprint-go CLI
    ├── libplutobook.so.0      # PlutoBook 引擎
    └── lib*.so.*              # 58 个 portable 依赖库（libicudata.so.76、libcrypto.so.3、libcairo.so.2 等）
```

## 用法

```sh
# 本机一键生成 PDF：运行测试并输出 build/plutoprint-test/2-<os>-<arch>.pdf
# 非 ARM 平台首次运行会自动下载对应发布包（约 20MB）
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

测试按 `GOOS/GOARCH` 选择二进制：`linux/arm64` 使用随仓库提交的二进制；`windows/amd64` 与 `linux/amd64`
在运行时从 GitHub Releases 下载，下载失败（如离线环境）时自动 `t.Skip`，不影响 `go test ./...` 在其他环境通过。

## 平台运行条件

- Windows amd64：无额外依赖，下载包自带 `fonts/`（字体仍取系统字体，如微软雅黑）。
- Linux amd64：下载包内引擎已静态链接第三方依赖，仅需系统 `libstdc++`/`libgcc_s` 与 glibc ≥ 2.41（Debian 13 / Ubuntu 25.04+）；字体与 fontconfig 配置使用宿主系统（`/etc/fonts` 与系统字体）。
- Linux arm64：`linux-arm64/` 已内置 portable 依赖库（`$ORIGIN` rpath 自动加载），无需安装系统库，但仍需宿主 glibc ≥ 2.41；除 glibc 核心库（`libc`/`libm`/`libdl`/`libpthread`/`ld-linux-aarch64`）外无外部依赖。
- Linux 二进制需有执行位（测试会尝试自动 `chmod +x`）。

## 校验口径

`TestPlutoprintRendersFixture` 校验：PDF 可解析、页数 ≥ 2、文本层包含代表性中文文本块。
不校验 emoji、缺失字形标记与整页文本块：plutoprint 把 emoji 渲染为位图（文本层无 emoji），
且有序列表序号在文本层映射为控制字符（提取为 U+FFFD）。
