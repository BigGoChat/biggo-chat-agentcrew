#!/bin/sh
# Installs agentcrew:
#
#   curl -fsSL https://agentcrew.bgo.one/cli/install.sh | sh
#
# AGENTCREW_VERSION picks a version (default: the latest release) and
# AGENTCREW_INSTALL_DIR the directory (default: ~/.local/bin).
#
# What the latest release is, and where the files of the releases are, is
# read from the `latest` file next to this script (see internal/update).
# AGENTCREW_RELEASES_URL replaces https://agentcrew.bgo.one/cli, for a
# mirror or for testing.
set -eu

dir=${AGENTCREW_INSTALL_DIR:-$HOME/.local/bin}
site=${AGENTCREW_RELEASES_URL:-https://agentcrew.bgo.one/cli}
site=${site%/}

say() { printf '%s\n' "$*" >&2; }
fail() { say "agentcrew 安裝失敗：$*"; exit 1; }

case $(uname -s) in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) fail "不支援的作業系統 $(uname -s)，目前只有 Linux 與 macOS" ;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) fail "不支援的處理器架構 $(uname -m)，目前只有 amd64 與 arm64" ;;
esac

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
else
	fail "需要 curl 或 wget"
fi
if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
	fail "需要 sha256sum 或 shasum 來驗證下載的檔案"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

fetch "$site/latest" "$tmp/latest" || fail "查不到最新版本（$site/latest）"
field() { sed -n "s/^$1=//p" "$tmp/latest" | head -n 1 | tr -d '\r'; }
version=${AGENTCREW_VERSION:-$(field version)}
version=${version#v}
# The version goes into the addresses of the files.
case $version in
'' | *[!0-9A-Za-z.-]* | *..*) fail "看不懂的版本：${version:-（$site/latest 沒有寫）}" ;;
esac
download=$(field download)
download=${download:-$site/download}
asset=agcrew_${version}_${os}_${arch}.tar.gz
base=${download%/}/v$version

say "下載 agentcrew $version（$os/$arch）……"
fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || fail "下載 SHA256SUMS 失敗，v$version 存在嗎？"
fetch "$base/$asset" "$tmp/$asset" || fail "下載 $asset 失敗"
want=$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1 }' "$tmp/SHA256SUMS")
[ -n "$want" ] || fail "SHA256SUMS 裡沒有 $asset"
[ "$(sha256 "$tmp/$asset")" = "$want" ] || fail "$asset 的 SHA-256 不符，不安裝"

tar -xzf "$tmp/$asset" -C "$tmp"
mkdir -p "$dir"
# Written next to the target and renamed, so a running agcrew is not disturbed.
cp "$tmp/agcrew_${version}_${os}_${arch}/agcrew" "$dir/.agcrew.new"
chmod 755 "$dir/.agcrew.new"
mv -f "$dir/.agcrew.new" "$dir/agcrew"

say "已安裝到 $dir/agcrew"
case :$PATH: in
*:"$dir":*) ;;
*) say "注意：$dir 不在 PATH 裡，請把下面這行加進 shell 的設定檔：
  export PATH=\"$dir:\$PATH\"" ;;
esac
say "接著執行 agcrew login 登入。"
