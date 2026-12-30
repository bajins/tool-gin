#!/bin/bash

# 交叉编译发布产物到 build/ 目录。
# 平台白名单只保留 OCR 依赖链（go-ocr → onnxruntime_purego → purego）能够编译的目标，
# 其余平台会在 purego 的 fakecgo 处失败，不再纳入发布。
set -euo pipefail

# 脚本当前目录绝对路径与目录名，用于生成产物文件名
project_path=$(cd "$(dirname "$0")" && pwd)
project_name=${project_path##*/}

# 可发布平台白名单，格式为 GOOS/GOARCH
targets=(
  linux/amd64
  linux/arm64
  linux/loong64
  darwin/amd64
  darwin/arm64
  windows/386
  windows/amd64
  windows/arm64
)

mkdir -p build

for target in "${targets[@]}"; do
  os=${target%/*}
  arch=${target#*/}
  binary_file=${project_name}_${os}_${arch}

  # Windows 产物追加 .exe 后缀
  if [ "$os" = "windows" ]; then
    binary_file=${binary_file}.exe
  fi

  # 交叉编译一律关闭 CGO
  export GOOS=$os GOARCH=$arch CGO_ENABLED=0

  echo "编译 ${os}/${arch} -> build/${binary_file}"
  # nomsgpack 剔除 gin 未使用的 msgpack 绑定
  go build -tags nomsgpack -ldflags="-s -w" -o "build/${binary_file}" -buildvcs=false -trimpath
done

echo "构建完成，产物位于 build/"
