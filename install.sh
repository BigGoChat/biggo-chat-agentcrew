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

# The language of what is said here, picked the way agcrew picks its
# own (Pick in internal/i18n): Chinese, Japanese, and English for
# everyone else. AGENTCREW_LANG names it outright; else the locale is that
# of LC_ALL, LC_MESSAGES or LANG, and unless it is the C locale, the
# languages listed in LANGUAGE go before it.
lang_of() {
	l=$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')
	l=${l%%.*}
	l=${l%%@*}
	l=${l%%[_-]*}
	case $l in zh | ja | en) printf '%s' "$l" ;; esac
}
lang=$(lang_of "${AGENTCREW_LANG:-}")
if [ -z "$lang" ]; then
	locale=${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}
	case ${locale%%.*} in
	'' | C | POSIX) ;;
	*)
		rest=${LANGUAGE:-}
		while [ -z "$lang" ] && [ -n "$rest" ]; do
			lang=$(lang_of "${rest%%:*}")
			case $rest in *:*) rest=${rest#*:} ;; *) rest= ;; esac
		done
		;;
	esac
	[ -n "$lang" ] || lang=$(lang_of "$locale")
	[ -n "$lang" ] || lang=en
fi
# msg <Chinese> <English> <Japanese> is the one in that language.
msg() {
	case $lang in
	zh) printf '%s' "$1" ;;
	ja) printf '%s' "$3" ;;
	*) printf '%s' "$2" ;;
	esac
}

say() { printf '%s\n' "$*" >&2; }
fail() {
	say "$(msg 'agentcrew 安裝失敗：' 'agentcrew was not installed: ' 'agentcrew をインストールできませんでした：')$*"
	exit 1
}

case $(uname -s) in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) fail "$(msg "不支援的作業系統 $(uname -s)，目前只有 Linux 與 macOS" \
	"the operating system $(uname -s) is not supported; only Linux and macOS are" \
	"$(uname -s) には対応していません。対応しているのは Linux と macOS だけです")" ;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) fail "$(msg "不支援的處理器架構 $(uname -m)，目前只有 amd64 與 arm64" \
	"the processor architecture $(uname -m) is not supported; only amd64 and arm64 are" \
	"プロセッサアーキテクチャ $(uname -m) には対応していません。対応しているのは amd64 と arm64 だけです")" ;;
esac

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
else
	fail "$(msg '需要 curl 或 wget' 'curl or wget is needed' 'curl または wget が必要です')"
fi
if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
	fail "$(msg '需要 sha256sum 或 shasum 來驗證下載的檔案' \
		'sha256sum or shasum is needed to verify the download' \
		'ダウンロードしたファイルの検証に sha256sum または shasum が必要です')"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

fetch "$site/latest" "$tmp/latest" || fail "$(msg "查不到最新版本（$site/latest）" \
	"could not find out the latest version ($site/latest)" \
	"最新バージョンを確認できませんでした（$site/latest）")"
field() { sed -n "s/^$1=//p" "$tmp/latest" | head -n 1 | tr -d '\r'; }
version=${AGENTCREW_VERSION:-$(field version)}
version=${version#v}
# The version goes into the addresses of the files.
case $version in
'' | *[!0-9A-Za-z.-]* | *..*) fail "$(msg "看不懂的版本：${version:-（$site/latest 沒有寫）}" \
	"cannot make out the version: ${version:-($site/latest names none)}" \
	"バージョンを読み取れません：${version:-（$site/latest に書かれていません）}")" ;;
esac
download=$(field download)
download=${download:-$site/download}
asset=agcrew_${version}_${os}_${arch}.tar.gz
base=${download%/}/v$version

say "$(msg "下載 agentcrew $version（$os/$arch）……" \
	"Downloading agentcrew $version ($os/$arch)…" \
	"agentcrew $version（$os/$arch）をダウンロードしています……")"
fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || fail "$(msg "下載 SHA256SUMS 失敗，v$version 存在嗎？" \
	"downloading SHA256SUMS failed; is there a v$version?" \
	"SHA256SUMS のダウンロードに失敗しました。v$version は存在しますか？")"
fetch "$base/$asset" "$tmp/$asset" || fail "$(msg "下載 $asset 失敗" \
	"downloading $asset failed" \
	"$asset のダウンロードに失敗しました")"
want=$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1 }' "$tmp/SHA256SUMS")
[ -n "$want" ] || fail "$(msg "SHA256SUMS 裡沒有 $asset" \
	"$asset is not in SHA256SUMS" \
	"SHA256SUMS に $asset がありません")"
[ "$(sha256 "$tmp/$asset")" = "$want" ] || fail "$(msg "$asset 的 SHA-256 不符，不安裝" \
	"the SHA-256 of $asset does not match; not installing" \
	"$asset の SHA-256 が一致しないため、インストールしません")"

tar -xzf "$tmp/$asset" -C "$tmp"
mkdir -p "$dir"
# Written next to the target and renamed, so a running agcrew is not disturbed.
cp "$tmp/agcrew_${version}_${os}_${arch}/agcrew" "$dir/.agcrew.new"
chmod 755 "$dir/.agcrew.new"
mv -f "$dir/.agcrew.new" "$dir/agcrew"

say "$(msg "已安裝到 $dir/agcrew" "Installed to $dir/agcrew" "$dir/agcrew にインストールしました")"
case :$PATH: in
*:"$dir":*) ;;
*) say "$(msg "注意：$dir 不在 PATH 裡，請把下面這行加進 shell 的設定檔：" \
	"Note: $dir is not in PATH; add this line to your shell's settings file:" \
	"注意：$dir は PATH にありません。次の行をシェルの設定ファイルに追加してください：")
  export PATH=\"$dir:\$PATH\"" ;;
esac
say "$(msg '接著執行 agcrew login 登入。' 'Next, run agcrew login to sign in.' '続いて agcrew login を実行してログインしてください。')"
