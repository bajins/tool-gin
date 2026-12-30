#!/bin/bash

# 生成 Release 说明：列出两个版本之间的提交，按 Conventional Commits 类型分组。
# 用法：release_notes.sh <上一个 tag> <当前 tag> [仓库全名]
# 上一个 tag 为空时输出当前 tag 可达的全部提交；仓库全名用于生成提交链接。
set -euo pipefail

from=${1:-}
to=${2:?缺少当前 tag}
repo=${3:-}

# 有上一个版本时只取区间提交，否则取当前 tag 的完整历史
range=$to
if [ -n "$from" ]; then
  range="${from}..${to}"
fi

# 主题与短 hash 用制表符分隔，按提交时间正序输出
notes=$(git log --reverse --pretty=format:'%s%x09%h' "$range" | awk -F'\t' -v repo="$repo" '
{
  subject = $1
  hash = $2

  # 有仓库全名时生成可点击的提交链接
  if (repo != "") {
    link = "([" hash "](https://github.com/" repo "/commit/" hash "))"
  } else {
    link = "(" hash ")"
  }

  # 按 Conventional Commits 类型归组，未匹配的归入其他
  type = "其他"
  if (subject ~ /^feat(\([^)]*\))?: /) type = "新增"
  else if (subject ~ /^fix(\([^)]*\))?: /) type = "修复"
  else if (subject ~ /^(perf|refactor)(\([^)]*\))?: /) type = "优化"

  items[type] = items[type] "- " subject " " link "\n"
  seen[type] = 1
}
END {
  order[1] = "新增"
  order[2] = "修复"
  order[3] = "优化"
  order[4] = "其他"
  for (i = 1; i <= 4; i++) {
    t = order[i]
    if (!seen[t]) continue
    if (printed) print ""
    print "### " t
    printf "%s", items[t]
    printed = 1
  }
}')

# 区间内没有提交时给出明确说明
if [ -z "$notes" ]; then
  echo "- 无变更"
else
  printf '%s\n' "$notes"
fi
