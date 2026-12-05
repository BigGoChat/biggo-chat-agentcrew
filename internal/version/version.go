// Package version is the version of this build of agentcrew.
package version

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// Version is set at release time with
// -ldflags "-X github.com/BigGoChat/biggo-chat-agentcrew/internal/version.Version=0.1.0".
// A build without it falls back to the module version Go recorded (a
// `go install …@v0.1.0` build), else "dev".
var Version = ""

// pseudo matches the end of the version Go makes up for a commit that is
// not a release: v0.1.1-0.20261205071650-ea00f0b04d51 for one after v0.1.0,
// v0.0.0-20261205071650-ea00f0b04d51 where no release tag is in reach.
var pseudo = regexp.MustCompile(`[-.]\d{14}-[0-9a-f]{12}$`)

var untagged = regexp.MustCompile(`^0\.0\.0-\d{14}-[0-9a-f]{12}$`)

// read sorts out what a build is from the version set at release time and
// the one Go recorded for the main module. release is the release it is,
// if it is one. source is, for a build from source, the version that
// stands where the build does among releases: Go's pseudo-version sorts
// after the release the commit follows and before the next one. Both are
// empty for a build from source that cannot be placed: Go recorded
// nothing, or the checkout had no release tag.
func read(set, recorded string) (release, source string) {
	if set != "" {
		return strings.TrimPrefix(set, "v"), ""
	}
	v, dirty := strings.CutSuffix(strings.TrimPrefix(recorded, "v"), "+dirty")
	switch {
	case v == "" || v == "(devel)" || untagged.MatchString(v):
		return "", ""
	case dirty || pseudo.MatchString(v):
		// Also a checkout of a release with changes on top: it is not
		// that release any more.
		return "", v
	}
	return v, ""
}

func build() (release, source string) {
	recorded := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		recorded = info.Main.Version
	}
	return read(Version, recorded)
}

// String is the version without a leading "v", or "dev" for a build from
// a source tree.
func String() string {
	if release, _ := build(); release != "" {
		return release
	}
	return "dev"
}

// Released reports whether this build is a release, as opposed to a build
// from source.
func Released() bool { return String() != "dev" }

// Comparable is the version to compare releases with to see whether one
// is newer than this build: the release's own, or for a build from source
// the one that stands where it does among releases. It is "" for a build
// from source that cannot be placed.
func Comparable() string {
	release, source := build()
	if release != "" {
		return release
	}
	return source
}
