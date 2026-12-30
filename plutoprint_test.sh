#!/usr/bin/env bash

# PlutoPrint 测试集入口：用随附（ARM）或运行时自动下载（其他平台）的 PlutoBook CLI 渲染 html2pdf/testdata/2.html。
# 仅用于本地测试对照，不参与 tool-gin 正式编译与发布。
#
# 用法：
#   ./plutoprint_test.sh          本机运行测试，生成 build/plutoprint-test/2-<os>-<arch>.pdf
#   ./plutoprint_test.sh build    交叉编译三平台测试程序到 build/plutoprint-test/

set -euo pipefail

cd "$(dirname "$0")"

out_dir="build/plutoprint-test"

case "${1:-run}" in
  run)
    go test -count=1 -v -run '^TestPlutoprint' ./html2pdf
    ;;
  build)
    mkdir -p "$out_dir"
    for target in windows/amd64 linux/amd64 linux/arm64; do
      os="${target%/*}"
      arch="${target#*/}"
      bin="$out_dir/html2pdf_${os}_${arch}.test"
      if [ "$os" = "windows" ]; then
        bin="${bin}.exe"
      fi
      echo "==> $os/$arch -> $bin"
      GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go test -c -o "$bin" ./html2pdf
    done
    ;;
  *)
    echo "用法: $0 [run|build]" >&2
    exit 2
    ;;
esac
