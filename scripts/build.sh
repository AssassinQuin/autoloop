#!/usr/bin/env bash
# 一次构建三平台并组装 dist/autoloop 可安装插件目录。
# bin/ 里放宿主对应的可执行文件（bin/autoloop + bin/autoloop.exe）；
# 三平台原样产物另存 dist-bin/<goos>-<goarch>/，修「darwin/linux 同名互覆」的坑。
set -euo pipefail
cd "$(dirname "$0")/../src"

mkdir -p ../dist/autoloop/bin ../dist/autoloop/dist-bin
# 版本与 commit 经 ldflags 注入二进制：运行时 version 子命令/启动日志/每格提示词
# 自报身份，模型与人都以二进制自报为准，不凭文件路径猜版本
ver=$(python3 -c "import json;print(json.load(open('../.claude-plugin/plugin.json'))['version'])" 2>/dev/null || echo dev)
hash=$(git rev-parse --short HEAD 2>/dev/null || echo none)
for target in windows/amd64 darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do
  goos=${target%%/*}
  goarch=${target##*/}
  name=autoloop
  [ "$goos" = "windows" ] && name=autoloop.exe
  dir="../dist/autoloop/dist-bin/$goos-$goarch"
  mkdir -p "$dir"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
    go build -trimpath -ldflags="-s -w -X main.driverVersion=$ver -X main.driverHash=$hash" -o "$dir/$name" .
  echo "built $goos-$goarch"
done

# 宿主对应的二进制进 bin/
host=autoloop
case "$(uname -s)-$(uname -m)" in
  Darwin-arm64) hostsrc="darwin-arm64" ;;
  Darwin-x86_64) hostsrc="darwin-amd64" ;;
  Linux-x86_64) hostsrc="linux-amd64" ;;
  Linux-aarch64) hostsrc="linux-arm64" ;;
  *) hostsrc="windows-amd64" ;;
esac
# bin/ 的宿主副本用「临时文件 + mv」换 inode：驱动器可能正从这个路径跑着（macOS 对
# 运行中可执行文件的原地覆写会污染该 inode 的签名校验——之后任何经该路径的新 exec
# 一律 SIGKILL，2026-12-28 更新插件时实测）。mv 是原子换名，跑着的进程守旧 inode 不受影响。
tmp_bin=../dist/autoloop/bin/.autoloop.tmp
cp "../dist/autoloop/dist-bin/$hostsrc/autoloop" "$tmp_bin"
chmod +x "$tmp_bin"
mv -f "$tmp_bin" ../dist/autoloop/bin/autoloop
# autoloop.exe 不会在构建机上被执行，原地覆盖无此风险
cp "../dist/autoloop/dist-bin/windows-amd64/autoloop.exe" ../dist/autoloop/bin/autoloop.exe

cd ..
# 以下文件随任务逐步补齐，存在才拷
for item in .claude-plugin skills rules.md README.md LICENSE docs templates; do
  if [ -e "$item" ]; then
    cp -R "$item" dist/autoloop/
  fi
done
echo "dist/autoloop ready"
