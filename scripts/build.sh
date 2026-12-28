#!/usr/bin/env bash
# 一次构建三平台并组装 dist/autoloop 可安装插件目录。
set -euo pipefail
cd "$(dirname "$0")/../src"

mkdir -p ../dist/autoloop/bin
for target in windows/amd64/autoloop.exe darwin/arm64/autoloop linux/amd64/autoloop; do
  goos=${target%%/*}
  rest=${target#*/}
  goarch=${rest%%/*}
  out=${rest#*/}
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
    go build -trimpath -ldflags='-s -w' -o "../dist/autoloop/bin/$out" .
  echo "built $out"
done

cd ..
# 以下文件随任务逐步补齐，存在才拷
for item in .claude-plugin skills rules.md README.md LICENSE; do
  if [ -e "$item" ]; then
    cp -R "$item" dist/autoloop/
  fi
done
echo "dist/autoloop ready"
