package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/config"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.0", true},
		{"v0.10.0", "0.9.9", true},
		{"1.0.0", "1.0.0", false},
		{"0.1.0", "0.2.0", false},
		{"1.0.0", "1.0.0-rc.1", true},
		{"1.0.0-rc.1", "1.0.0", false},
		{"0.2.0", "dev", false},
		{"", "0.1.0", false},
		{"1.2", "1.1.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func archiveWith(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		data []byte
	}{{"LICENSE", []byte("license")}, {name, content}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(f.data)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// fakeReleases serves a release the way the site does: `latest` names it,
// and with no download line there the files are under the site too.
// More lines of `latest` can be given after the files.
func fakeReleases(t *testing.T, tag string, files map[string][]byte, lines ...string) *int {
	t.Helper()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/cli/latest":
			hits++
			fmt.Fprintf(w, "version=%s\n", strings.TrimPrefix(tag, "v"))
			for _, line := range lines {
				fmt.Fprintln(w, line)
			}
		case strings.HasPrefix(r.URL.Path, "/cli/download/"+tag+"/"):
			data, ok := files[strings.TrimPrefix(r.URL.Path, "/cli/download/"+tag+"/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := site
	site = srv.URL + "/cli"
	t.Cleanup(func() { site = old })
	return &hits
}

func TestLatest(t *testing.T) {
	fakeReleases(t, "v0.3.1", nil)
	got, err := Latest(context.Background())
	if err != nil || got.Version != "0.3.1" || got.Download != site+"/download" {
		t.Fatalf("Latest = %+v, %v", got, err)
	}
}

func TestReadLatest(t *testing.T) {
	const home = "https://example.test/cli"
	for _, c := range []struct {
		name, file, site string
		want             Release
	}{
		{"files kept elsewhere", "version=0.2.0\r\ndownload=https://files.example.test/releases/download/\r\n", home,
			Release{"0.2.0", "https://files.example.test/releases/download", nil}},
		{"files under the site, and a line from the future", "# comment\nversion=v0.2.0-rc.1\nminimum=0.1.0\n", home,
			Release{"0.2.0-rc.1", home + "/download", nil}},
		{"a site without TLS, as in tests", "version=0.2.0\ndownload=http://127.0.0.1:1/d\n", "http://127.0.0.1:1/cli",
			Release{"0.2.0", "http://127.0.0.1:1/d", nil}},
		{"the days the releases came out, less those that cannot be read",
			"version=0.2.0\nreleased.0.2.0=2026-12-01\r\nreleased.0.1.0=2026-11-20\nreleased.0.0.9=soon\nreleased.../x=2026-11-01\nreleased.=2026-11-01\n", home,
			Release{"0.2.0", home + "/download", map[string]string{"0.2.0": "2026-12-01", "0.1.0": "2026-11-20"}}},
	} {
		if got, err := readLatest([]byte(c.file), c.site); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, %v", c.name, got, err)
		}
	}
	for name, file := range map[string]string{
		"no version":                   "download=https://files.example.test/d\n",
		"an error page":                "<html>Not Found</html>",
		"a version that is a path":     "version=0.2.0-../../x\n",
		"files over plain http":        "version=0.2.0\ndownload=http://files.example.test/d\n",
		"files at no address":          "version=0.2.0\ndownload=/d\n",
		"files through another scheme": "version=0.2.0\ndownload=file:///tmp/d\n",
	} {
		if got, err := readLatest([]byte(file), home); err == nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
}

func TestNoticeChecksOnceADay(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(DisableVariable, "")
	hits := fakeReleases(t, "v0.2.0", nil)

	if got := Notice(context.Background(), "0.1.0", false, time.Second); !strings.Contains(got, "0.2.0") || !strings.Contains(got, "agcrew update") {
		t.Fatalf("notice = %q", got)
	}
	if got := Notice(context.Background(), "0.2.0", false, time.Second); got != "" {
		t.Fatalf("up to date, notice = %q", got)
	}
	if got := Known(context.Background(), time.Second); got != "0.2.0" {
		t.Fatalf("known = %q", got)
	}
	if *hits != 1 {
		t.Fatalf("asked %d times, want once a day", *hits)
	}
	t.Setenv(DisableVariable, "1")
	if got := Notice(context.Background(), "0.1.0", false, time.Second); got != "" {
		t.Fatalf("check is off, notice = %q", got)
	}
	if got := Known(context.Background(), time.Second); got != "" {
		t.Fatalf("check is off, known = %q", got)
	}
}

func TestNoticeSaysHowFarApartTheReleasesAre(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(DisableVariable, "")
	hits := fakeReleases(t, "v0.4.0", nil,
		"released.0.4.0=2026-12-20", "released.0.3.0=2026-12-20", "released.0.2.0=2026-12-07")

	// Twice: from the site, then from what the first check kept.
	for range 2 {
		got := Notice(context.Background(), "0.2.0", false, time.Second)
		for _, want := range []string{"0.4.0", "0.2.0", "13 days apart", "agcrew update"} {
			if !strings.Contains(got, want) {
				t.Fatalf("notice = %q, want %q in it", got, want)
			}
		}
	}
	if *hits != 1 {
		t.Fatalf("asked %d times, want once a day", *hits)
	}
	// Out on the same day, and a release the site has no day for.
	for _, current := range []string{"0.3.0", "0.1.0"} {
		if got := Notice(context.Background(), current, false, time.Second); !strings.Contains(got, "0.4.0") || strings.Contains(got, "apart") {
			t.Fatalf("from %s: %q", current, got)
		}
	}
}

func TestNoticeForABuildFromSource(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(DisableVariable, "")
	fakeReleases(t, "v0.2.0", nil)
	notice := func(current string) string {
		t.Helper()
		return Notice(context.Background(), current, true, time.Second)
	}
	// Some commits after 0.1.0: older than 0.2.0, and told every time,
	// but not to run `agcrew update`, which leaves such a build alone.
	for range 2 {
		if got := notice("0.1.1-0.20261205071650-ea00f0b04d51"); !strings.Contains(got, "0.2.0") || strings.Contains(got, "agcrew update") {
			t.Fatalf("after 0.1.0: %q", got)
		}
	}
	// Some commits after 0.2.0: nothing newer is out.
	if got := notice("0.2.1-0.20261205071650-ea00f0b04d51"); got != "" {
		t.Fatalf("after 0.2.0: %q", got)
	}
	// Nothing to compare with: told of the release, once.
	if got := notice(""); !strings.Contains(got, "0.2.0") || strings.Contains(got, "agcrew update") {
		t.Fatalf("cannot be compared: %q", got)
	}
	if got := notice(""); got != "" {
		t.Fatalf("told twice: %q", got)
	}
	// And of the next one when it comes.
	fakeReleases(t, "v0.3.0", nil)
	var last checkRecord
	last.Latest, last.Told = "0.2.0", "0.2.0"
	if err := config.WriteJSON(recordPath(), last); err != nil {
		t.Fatal(err)
	}
	if got := notice(""); !strings.Contains(got, "0.3.0") {
		t.Fatalf("the next release: %q", got)
	}
}

func TestFetchVerifiesTheChecksum(t *testing.T) {
	name := Asset("0.2.0", runtime.GOOS, runtime.GOARCH)
	archive := archiveWith(t, "agcrew_0.2.0/agcrew", []byte("new binary"))
	sum := sha256.Sum256(archive)
	files := map[string][]byte{
		name:         archive,
		"SHA256SUMS": []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), name)),
	}
	fakeReleases(t, "v0.2.0", files)

	got, err := Fetch(context.Background(), Release{Version: "0.2.0", Download: site + "/download"})
	if err != nil || string(got) != "new binary" {
		t.Fatalf("Fetch = %q, %v", got, err)
	}

	files[name] = archiveWith(t, "agcrew", []byte("tampered"))
	if _, err := Fetch(context.Background(), Release{Version: "0.2.0", Download: site + "/download"}); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("a tampered archive was accepted: %v", err)
	}
	delete(files, name)
	files["SHA256SUMS"] = []byte("abc  agcrew_0.2.0_plan9_mips.tar.gz\n")
	if _, err := Fetch(context.Background(), Release{Version: "0.2.0", Download: site + "/download"}); err == nil {
		t.Fatal("a platform without a build was accepted")
	}
}

func TestReplace(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "agcrew")
	os.WriteFile(exe, []byte("old"), 0o755)
	if err := Replace(exe, []byte("new")); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(exe)
	info, _ := os.Stat(exe)
	if string(data) != "new" || info.Mode().Perm() != 0o755 {
		t.Fatalf("got %q %v", data, info.Mode())
	}
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != 1 {
		t.Fatalf("left files behind: %v", entries)
	}
}
