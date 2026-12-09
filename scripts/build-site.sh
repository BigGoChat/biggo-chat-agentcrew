#!/bin/sh
# Builds site/: what is served at https://agentcrew.bgo.one. That is the
# install script and `latest`, which tells install.sh and `agcrew
# update` what the newest release is and where the files of the releases
# are, and the day each release came out, which it takes from the headings
# of CHANGELOG.md. The release workflow runs this on a tag and publishes
# the result.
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
{
	printf 'version=%s\ndownload=%s\n' "${tag#v}" "${download%/}"
	# "## [0.2.0] - 2026-12-01" becomes "released.0.2.0=2026-12-01": with
	# these a build says how many days behind the newest release it is.
	sed -n 's/^## \[\([0-9][0-9A-Za-z.-]*\)\] - \([0-9]\{4\}-[0-9]\{2\}-[0-9]\{2\}\).*/released.\1=\2/p' "$root/CHANGELOG.md"
} >"$site/cli/latest"
cp -R "$root/web/." "$site/"
cp "$root/docs/images/agentcrew-icon.png" "$root/docs/images/agent-handoff.webp" "$root/docs/images/agentcrew-chat.webp" "$site/"
cat "$site/cli/latest"
