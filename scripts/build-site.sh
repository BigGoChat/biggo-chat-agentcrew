#!/bin/sh
# Builds site/: what is served at https://agentcrew.bgo.one. That is the
# install script and `latest`, which tells install.sh and `agcrew
# update` what the newest release is and where the files of the releases
# are. The release workflow runs this on a tag and publishes the result.
#
#   scripts/build-site.sh v0.2.0 https://github.com/<owner>/<repo>/releases/download
set -eu

tag=${1:?usage: scripts/build-site.sh vX.Y.Z <where the release files are>}
download=${2:?usage: scripts/build-site.sh vX.Y.Z <where the release files are>}
case $tag in
v[0-9]*.[0-9]*.[0-9]*) ;;
*) echo "版本要是 vX.Y.Z 的形式：$tag" >&2; exit 2 ;;
esac
root=$(cd "$(dirname "$0")/.." && pwd)
site=$root/site

rm -rf "$site"
mkdir -p "$site/cli"
cp "$root/install.sh" "$site/cli/install.sh"
printf 'version=%s\ndownload=%s\n' "${tag#v}" "${download%/}" >"$site/cli/latest"
# Someone who opens the address in a browser is sent to the project.
cat >"$site/index.html" <<'HTML'
<!doctype html>
<meta charset="utf-8">
<meta http-equiv="refresh" content="0; url=https://github.com/BigGoChat/biggo-chat-agentcrew">
<title>agentcrew</title>
<a href="https://github.com/BigGoChat/biggo-chat-agentcrew">agentcrew</a>
HTML
cat "$site/cli/latest"
