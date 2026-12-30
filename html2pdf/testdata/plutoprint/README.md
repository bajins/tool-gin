# PlutoPrint 测试集

本地测试资产：用随附（`linux/arm64`）或运行时从 [PlutoBook Releases](https://github.com/plutoprint/plutobook/releases)
下载的官方 CLI 渲染 `html2pdf/testdata/2.html`，作为 gopdfgo / folio 之外的对照引擎。
**只用于测试，不参与 `go build`、`go:embed` 与正式发布二进制**（不引入 cgo，主程序零改动）。

## 来源与版本

- 引擎：PlutoBook（PlutoBook Releases 最新正式版本）
- Go 绑定与 CLI：plutoprint-go 0.1.0

运行时通过 GitHub Releases API（`/repos/plutoprint/plutobook/releases`）**自动解析最新可用版本**：
按新→旧遍历正式版本（跳过 draft / prerelease），取第一个包含当前平台发布包的版本——
因为部分版本的发布包只包含 Windows 或 Linux（如 v0.19.0 只有 Windows），不能只看最新一个版本。
选中后下载发布包，并用 API 返回的 digest 校验 SHA-256（无 digest 时跳过校验）。

| 平台 | 发布包文件名匹配规则 | 解压后 CLI |
| --- | --- | --- |
| `windows/amd64` | `.zip` 且含 `win`（不含 `arm`） | `*/bin/html2pdf.exe` |
| `linux/amd64` | `.tar.gz` 且含 `linux` 与 `x64`/`amd64`/`x86_64` | `*/tools/html2pdf` |
| `darwin/arm64` | `.tar.gz` 且含 `macos` 与 `arm64` | `*/tools/html2pdf` |

- 解压后在目录树中按文件名查找 CLI（Windows 为 `html2pdf.exe`，Linux / macOS 为 `html2pdf`），不依赖各版本固定的目录结构。
- 发布包解压到 `build/plutoprint-test/cache/<发布包名>/`（已被根 `.gitignore` 的 `build/` 忽略），后续直接复用缓存；解析结果记录在 `cache/<os>-<arch>.asset`，离线或 API 受限时回退到该缓存。
- `linux/arm64`：PlutoBook Releases 没有官方发布包，使用自行交叉编译的全静态单文件 `linux-arm64/plutoprint`（随仓库提交，49MB，SHA-256 `35a66a4f20accae77c1294f9452564f0ec5dba5b830c4aea09dd0022e6744b0c`，来自交付包 `bin/linux-arm64/plutoprint`）。

## 目录结构

```
html2pdf/testdata/plutoprint/
├── README.md                  # 本说明
└── linux-arm64/               # Linux aarch64（随仓库提交）
    └── plutoprint             # 全静态单文件 CLI（第三方依赖全部静态嵌入，仅依赖 glibc ≥ 2.36）
```

## 用法

```sh
# 本机一键生成 PDF：运行测试并输出 build/plutoprint-test/2-<os>-<arch>.pdf
# 首次运行会自动下载对应发布包（约 16–21MB）
./plutoprint_test.sh

# 交叉编译三平台测试程序（windows/amd64、linux/amd64、linux/arm64）
./plutoprint_test.sh build
```

交叉编译产物在 `build/plutoprint-test/html2pdf_<os>_<arch>.test[.exe]`。在目标机上按仓库目录结构
（保持 `html2pdf/` 与其 `testdata/` 同级）进入 `html2pdf` 目录运行，即可选择对应平台发布包并生成 PDF：

```sh
cd html2pdf
../build/plutoprint-test/html2pdf_linux_amd64.test -test.run '^TestPlutoprint' -test.v
```

测试按 `GOOS/GOARCH` 选择随附二进制（`linux/arm64`）或发布包（其他平台）；平台无可用二进制、
下载失败（如离线环境）或 Linux 缺少运行库时自动 `t.Skip`，不影响 `go test ./...` 在其他环境通过。

## 平台运行条件

- Windows amd64：无额外依赖，下载包自带 `fonts/`（字体仍取系统字体，如微软雅黑）。
- Linux amd64：下载包内引擎已静态链接第三方依赖，仅需系统 `libstdc++`/`libgcc_s` 与 glibc ≥ 2.41（Debian 13 / Ubuntu 25.04+）；字体与 fontconfig 配置使用宿主系统（`/etc/fonts` 与系统字体）。
- Linux arm64：随仓库提交的 `linux-arm64/plutoprint` 为全静态单文件，第三方依赖全部静态嵌入，仅依赖 glibc ≥ 2.36（Debian 12 / Ubuntu 24.04+）；字体与 fontconfig 配置使用宿主系统。
- macOS arm64：下载包内为 `libplutobook.0.dylib`，CLI 通过 `@executable_path/../lib` 加载；字体与 fontconfig 配置使用宿主系统。
- Linux / macOS 二进制需有执行位（测试会尝试自动 `chmod +x`）。

## 校验口径

`TestPlutoprintRendersFixture` 校验：PDF 可解析、页数 ≥ 2、文本层包含代表性中文文本块。
不校验 emoji、缺失字形标记与整页文本块：plutoprint 把 emoji 渲染为位图（文本层无 emoji），
且有序列表序号在文本层映射为控制字符（提取为 U+FFFD）。
