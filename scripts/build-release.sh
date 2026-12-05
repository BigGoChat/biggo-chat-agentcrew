#!/bin/sh
# Builds the release archives into dist/: one agcrew_<version>_<os>_<arch>.tar.gz
# per platform, plus SHA256SUMS. The release workflow runs this on a tag;
# it can also be run by hand to check a release before tagging.
#
#   scripts/build-release.sh v0.1.0
set -eu

tag=${1:?usage: scripts/build-release.sh vX.Y.Z}
case $tag in
v[0-9]*.[0-9]*.[0-9]*) ;;
*) echo "版本要是 vX.Y.Z 的形式：$tag" >&2; exit 2 ;;
esac
version=${tag#v}
module=$(go list -m)
root=$(cd "$(dirname "$0")/.." && pwd)
dist=$root/dist

rm -rf "$dist"
mkdir -p "$dist"
cd "$root"

# Windows is not supported: the bridge relies on Unix sockets and process groups.
for platform in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${platform%/*}
	arch=${platform#*/}
	name=agcrew_${version}_${os}_${arch}
	stage=$dist/$name
	mkdir -p "$stage"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
		-ldflags "-s -w -X $module/internal/version.Version=$version" \
		-o "$stage/agcrew" ./cmd/agcrew
	cp LICENSE README.md README.en.md CONTRIBUTING.md CHANGELOG.md SECURITY.md "$stage/"
	mkdir -p "$stage/docs"
	cp docs/*.md "$stage/docs/"
	cp -R docs/images "$stage/docs/"
	tar -C "$dist" -czf "$dist/$name.tar.gz" "$name"
	rm -rf "$stage"
done

cd "$dist"
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum ./*.tar.gz | sed 's| \./| |' >SHA256SUMS
else
	shasum -a 256 ./*.tar.gz | sed 's| \./| |' >SHA256SUMS
fi
cat SHA256SUMS
