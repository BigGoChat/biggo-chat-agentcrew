// Package update finds out whether a newer release of agentcrew is out and
// installs it in place of the running executable. Releases are GitHub
// releases of this repository, with one archive per platform and a
// SHA256SUMS file next to them (see scripts/build-release.sh).
package update

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// Site is where a build looks for releases. The install script is served
// there, and `latest`, which says what the newest release is and where its
// files are. It is the project's own address, not that of whoever hosts
// the files, so that the files can move and the builds already out there
// still find them.
const Site = "https://agentcrew.bgo.one/cli"

// site is Site, or what AGENTCREW_RELEASES_URL puts in its place, for a
// mirror or for testing, as it does in install.sh.
var site = siteBase()

func siteBase() string {
	if base := os.Getenv("AGENTCREW_RELEASES_URL"); base != "" {
		return strings.TrimRight(base, "/")
	}
	return Site
}

// checkEvery is how often a launcher looks for a new release.
const checkEvery = 24 * time.Hour

// DisableVariable turns off the check when set to anything.
const DisableVariable = "AGENTCREW_NO_UPDATE_CHECK"

// Release is a release and where its files are.
type Release struct {
	Version string // without the leading "v"
	// Download is what the files of every release are under: those of
	// this one are at <Download>/v<Version>/<name>.
	Download string
	// Dates is the day each release came out ("2026-12-01") by version,
	// for the releases the site says it of. It is nil when it says none.
	Dates map[string]string
}

// Latest is the newest release, as the site's `latest` file has it.
func Latest(ctx context.Context) (Release, error) {
	data, err := download(ctx, site+"/latest", 64<<10)
	if err != nil {
		return Release{}, err
	}
	return readLatest(data, site)
}

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`)

// readLatest reads a `latest` file, lines of key=value:
//
//	version=0.2.0
//	download=https://github.com/…/releases/download
//	released.0.2.0=2026-12-01
//	released.0.1.0=2026-11-20
//
// Without a download line the files are under the site itself. Lines it
// does not know are skipped, so that the file can say more later.
func readLatest(data []byte, site string) (Release, error) {
	release := Release{Download: site + "/download"}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch {
		case key == "version":
			release.Version = strings.TrimPrefix(value, "v")
		case key == "download":
			release.Download = strings.TrimRight(value, "/")
		case strings.HasPrefix(key, "released."):
			// A date is only ever shown in a notice, so one that cannot be
			// read is left out and the rest of the file still counts.
			version := strings.TrimPrefix(key, "released.")
			if _, err := time.Parse(time.DateOnly, value); err == nil && versionPattern.MatchString(version) {
				if release.Dates == nil {
					release.Dates = map[string]string{}
				}
				release.Dates[version] = value
			}
		}
	}
	// The version goes into the addresses of the files.
	if !versionPattern.MatchString(release.Version) {
		return Release{}, i18n.Errorf("%s/latest has no version that can be read", site)
	}
	// The checksums come from where the files do, so that place is
	// trusted as much as the site is: it may not be reached over anything
	// weaker than the site was.
	where, err := url.Parse(release.Download)
	if err != nil || where.Host == "" || (where.Scheme != "https" && (where.Scheme != "http" || !strings.HasPrefix(site, "http://"))) {
		return Release{}, i18n.Errorf("the download location in %s/latest cannot be used: %s", site, release.Download)
	}
	return release, nil
}

// parse reads "1.2.3" or "v1.2.3", optionally with a "-pre" suffix. A
// version that does not have that shape is nil.
func parse(v string) []int {
	v = strings.TrimPrefix(v, "v")
	core, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 4)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	// A prerelease sorts before the release it leads to.
	if pre == "" {
		out[3] = 1
	}
	return out
}

// Newer reports whether version a is later than version b. Versions that
// cannot be read are never newer.
func Newer(a, b string) bool {
	pa, pb := parse(a), parse(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

type checkRecord struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
	// Told is the release that a build which cannot be compared with
	// releases has been told about.
	Told string `json:"told,omitempty"`
	// Released is the day each release came out, as the site had it.
	Released map[string]string `json:"released,omitempty"`
}

// daysApart is how many days after the release of version older that of
// version newer came out. It is 0 when the site did not say for both.
func (r checkRecord) daysApart(older, newer string) int {
	from, err := time.Parse(time.DateOnly, r.Released[older])
	if err != nil {
		return 0
	}
	to, err := time.Parse(time.DateOnly, r.Released[newer])
	if err != nil {
		return 0
	}
	return int(to.Sub(from).Hours() / 24)
}

func recordPath() string { return filepath.Join(config.StateDir(), "update-check.json") }

// lookup is what is known of the newest release. It asks the network at
// most once a day and never for longer than timeout; in between it answers
// from what it found last time.
func lookup(ctx context.Context, timeout time.Duration) checkRecord {
	var last checkRecord
	if config.ReadJSON(recordPath(), &last) != nil || time.Since(last.CheckedAt) > checkEvery || last.CheckedAt.After(time.Now()) {
		checkCtx, cancel := context.WithTimeout(ctx, timeout)
		latest, err := Latest(checkCtx)
		cancel()
		// A failed check waits for the next day too, keeping what the last
		// one found: an offline laptop should not pay the timeout on every
		// start.
		if err == nil {
			last.Latest = latest.Version
			last.Released = latest.Dates
		}
		last.CheckedAt = time.Now()
		_ = config.WriteJSON(recordPath(), last)
	}
	return last
}

// Known is the newest release, or "" when the check is off or has never
// worked. It asks the network no more often than Notice does.
func Known(ctx context.Context, timeout time.Duration) string {
	if os.Getenv(DisableVariable) != "" {
		return ""
	}
	return lookup(ctx, timeout).Latest
}

// Notice is the line to show when a release newer than this build is out,
// or "" when there is none, the check is off, or it could not be done.
//
// current is the version to compare releases with, and source says the
// build is one from source: it is told as well, and what to do about it is
// its owner's call, but `agcrew update` is not what would do it. A
// build from source that cannot be compared (current is "") is told of
// each release once, since nothing would ever make the line go away.
func Notice(ctx context.Context, current string, source bool, timeout time.Duration) string {
	if os.Getenv(DisableVariable) != "" || (!source && parse(current) == nil) {
		return ""
	}
	last := lookup(ctx, timeout)
	if parse(last.Latest) == nil {
		return ""
	}
	if parse(current) == nil {
		if last.Told == last.Latest {
			return ""
		}
		last.Told = last.Latest
		_ = config.WriteJSON(recordPath(), last)
		return i18n.Tf("agcrew: the latest release is %s. This build is from source and cannot be compared with it; to update, update the source and build again.", last.Latest)
	}
	if !Newer(last.Latest, current) {
		return ""
	}
	if source {
		return i18n.Tf("agcrew: a new version, %s, is out, newer than this build from source. Update the source and build again to upgrade.", last.Latest)
	}
	// Two releases of the same day are no days apart, and that is not
	// worth saying. One day has a sentence of its own for the languages
	// that tell one from many.
	switch days := last.daysApart(current, last.Latest); {
	case days == 1:
		return i18n.Tf("agcrew: the latest version online is %s and this machine has %s, released 1 day apart. Run `agcrew update` to upgrade.", last.Latest, current)
	case days > 1:
		return i18n.Tf("agcrew: the latest version online is %s and this machine has %s, released %d days apart. Run `agcrew update` to upgrade.", last.Latest, current, days)
	}
	return i18n.Tf("agcrew: the latest version online is %s and this machine has %s. Run `agcrew update` to upgrade.", last.Latest, current)
}

// Asset is the name of the release archive for a version and platform.
func Asset(version, goos, goarch string) string {
	return fmt.Sprintf("agcrew_%s_%s_%s.tar.gz", strings.TrimPrefix(version, "v"), goos, goarch)
}

func download(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// Release downloads redirect to a storage host; follow those.
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, i18n.Errorf("downloading %s failed: %s", url, res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, i18n.Errorf("%s is unreasonably large", url)
	}
	return data, nil
}

// checksum is the SHA-256 that a SHA256SUMS file lists for name.
func checksum(sums []byte, name string) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(sums))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", i18n.Errorf("%s is not in SHA256SUMS", name)
}

// binaryFrom pulls the agcrew executable out of a release archive.
func binaryFrom(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New(i18n.T("the archive has no agcrew executable in it"))
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == "agcrew" {
			return io.ReadAll(io.LimitReader(tr, 256<<20))
		}
	}
}

// Fetch downloads the executable of a release for this platform and
// checks it against the release's SHA256SUMS.
func Fetch(ctx context.Context, release Release) ([]byte, error) {
	version := release.Version
	tag := "v" + version
	name := Asset(version, runtime.GOOS, runtime.GOARCH)
	base := release.Download + "/" + tag + "/"
	sums, err := download(ctx, base+"SHA256SUMS", 1<<20)
	if err != nil {
		return nil, err
	}
	want, err := checksum(sums, name)
	if err != nil {
		return nil, i18n.Errorf("%s has no build for %s/%s: %w", tag, runtime.GOOS, runtime.GOARCH, err)
	}
	archive, err := download(ctx, base+name, 256<<20)
	if err != nil {
		return nil, err
	}
	got := sha256.Sum256(archive)
	if hex.EncodeToString(got[:]) != want {
		return nil, i18n.Errorf("the SHA-256 of %s does not match SHA256SUMS; not installing", name)
	}
	return binaryFrom(archive)
}

// Replace puts a new executable where exe is. The new file is written next
// to it and renamed over it, so a process running the old one keeps
// running and nothing ever sees half a file.
func Replace(exe string, binary []byte) error {
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".agcrew-update-*")
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return i18n.Errorf("no permission to write to %s: reinstall the way it was installed, or run agcrew update as a user who may write there", dir)
		}
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(binary); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), exe)
}
