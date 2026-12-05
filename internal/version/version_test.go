package version

import "testing"

func TestRead(t *testing.T) {
	for _, c := range []struct {
		set, recorded   string
		release, source string
	}{
		{"0.2.0", "", "0.2.0", ""},
		{"v0.2.0", "v0.0.0-20261205071650-ea00f0b04d51", "0.2.0", ""},
		// go install …@v0.1.0
		{"", "v0.1.0", "0.1.0", ""},
		// A checkout some commits after v0.1.0, and one with changes.
		{"", "v0.1.1-0.20261205071650-ea00f0b04d51", "", "0.1.1-0.20261205071650-ea00f0b04d51"},
		{"", "v0.1.1-0.20261205071650-ea00f0b04d51+dirty", "", "0.1.1-0.20261205071650-ea00f0b04d51"},
		{"", "v0.2.0-rc.1.0.20261205071650-ea00f0b04d51", "", "0.2.0-rc.1.0.20261205071650-ea00f0b04d51"},
		// The release's own commit with changes on top is not the release.
		{"", "v0.1.0+dirty", "", "0.1.0"},
		// Nothing says where these stand among releases.
		{"", "v0.0.0-20261205071650-ea00f0b04d51", "", ""},
		{"", "v0.0.0-20261205071650-ea00f0b04d51+dirty", "", ""},
		{"", "(devel)", "", ""},
		{"", "", "", ""},
	} {
		if release, source := read(c.set, c.recorded); release != c.release || source != c.source {
			t.Errorf("read(%q, %q) = %q, %q; want %q, %q", c.set, c.recorded, release, source, c.release, c.source)
		}
	}
}
