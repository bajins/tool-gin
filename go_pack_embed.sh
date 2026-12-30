#!/bin/bash

# 交叉编译发布产物到 build/ 目录，输出完整版与精简版两套。
# 完整版包含 OCR，仅覆盖 go-ocr 依赖链（go-ocr → onnxruntime_purego → purego）可编译的平台；
# 精简版使用 noocr 构建标签，覆盖其余纯 Go 可编译平台，不包含 OCR 功能。
set -euo pipefail

# 脚本当前目录绝对路径与目录名，用于生成产物文件名
project_path=$(cd "$(dirname "$0")" && pwd)
project_name=${project_path##*/}

# 完整版平台（含 OCR）
full_targets=(
  linux/amd64
  linux/arm64
  linux/loong64
  darwin/amd64
  darwin/arm64
  windows/386
  windows/amd64
  windows/arm64
)

# 精简版平台（无 OCR），与完整版平台不重叠
lite_targets=(
  aix/ppc64
  dragonfly/amd64
  freebsd/386
  freebsd/amd64
  freebsd/arm
  freebsd/arm64
  illumos/amd64
  linux/386
  linux/arm
  linux/mips
  linux/mips64
  linux/mips64le
  linux/mipsle
  linux/ppc64
  linux/ppc64le
  linux/riscv64
  linux/s390x
  netbsd/386
  netbsd/amd64
  netbsd/arm
  netbsd/arm64
  openbsd/386
  openbsd/amd64
  openbsd/arm
  openbsd/arm64
  openbsd/ppc64
  openbsd/riscv64
  solaris/amd64
)

mkdir -p build

# build_targets 按给定构建标签编译一组平台。
# 参数 tags 为 go build 的构建标签；其余参数为 GOOS/GOARCH 列表。
build_targets() {
  local tags=$1
  shift
  for target in "$@"; do
    local os=${target%/*}
    local arch=${target#*/}
    local binary_file=${project_name}_${os}_${arch}

    # Windows 产物追加 .exe 后缀
    if [ "$os" = "windows" ]; then
      binary_file=${binary_file}.exe
    fi

    # 交叉编译一律关闭 CGO
    export GOOS=$os GOARCH=$arch CGO_ENABLED=0

    echo "编译 ${os}/${arch}（tags: ${tags}）-> build/${binary_file}"
    # nomsgpack 剔除 gin 未使用的 msgpack 绑定
    go build -tags "$tags" -ldflags="-s -w" -o "build/${binary_file}" -buildvcs=false -trimpath
  done
}

build_targets "nomsgpack" "${full_targets[@]}"
build_targets "nomsgpack noocr" "${lite_targets[@]}"

echo "构建完成，产物位于 build/"
