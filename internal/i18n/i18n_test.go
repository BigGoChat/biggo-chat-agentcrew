package i18n

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n/catalog"
)

func TestPick(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"nothing set", nil, "en"},
		{"the C locale", map[string]string{"LANG": "C.UTF-8"}, "en"},
		{"Traditional Chinese", map[string]string{"LANG": "zh_TW.UTF-8"}, "zh"},
		{"another Chinese", map[string]string{"LANG": "zh_CN.UTF-8"}, "zh"},
		{"Japanese", map[string]string{"LANG": "ja_JP.UTF-8"}, "ja"},
		{"with a modifier and no encoding", map[string]string{"LANG": "ja_JP@cjknarrow"}, "ja"},
		{"English", map[string]string{"LANG": "en_GB.UTF-8"}, "en"},
		{"a language that is none of ours", map[string]string{"LANG": "fr_FR.UTF-8"}, "en"},
		{"LC_MESSAGES before LANG", map[string]string{"LANG": "en_US.UTF-8", "LC_MESSAGES": "ja_JP.UTF-8"}, "ja"},
		{"LC_ALL before both", map[string]string{"LANG": "en_US.UTF-8", "LC_MESSAGES": "ja_JP.UTF-8", "LC_ALL": "zh_TW.UTF-8"}, "zh"},
		{"LANGUAGE, the first of ours", map[string]string{"LANG": "en_US.UTF-8", "LANGUAGE": "fr:ja:zh"}, "ja"},
		{"LANGUAGE counts for nothing in the C locale", map[string]string{"LANG": "C", "LANGUAGE": "ja"}, "en"},
		{"or without a locale", map[string]string{"LANGUAGE": "ja"}, "en"},
		{"our own variable before all", map[string]string{"LANG": "ja_JP.UTF-8", "LC_ALL": "ja_JP.UTF-8", Variable: "zh"}, "zh"},
		{"our own variable as a locale", map[string]string{Variable: "ja_JP.UTF-8"}, "ja"},
		{"our own variable, not understood", map[string]string{"LANG": "ja_JP.UTF-8", Variable: "klingon"}, "ja"},
	} {
		if got := Pick(func(name string) string { return c.env[name] }); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMessagesAreSaidInTheLanguage(t *testing.T) {
	t.Cleanup(func() { Use(Source) })
	const message = "Upgrade to the latest version"
	Use("en_GB.UTF-8")
	if got := T(message); got != message || Lang() != "en" {
		t.Errorf("en: %q (%s)", got, Lang())
	}
	Use("zh_TW.UTF-8")
	if got := T(message); got != "升級到最新版本" || Lang() != "zh" {
		t.Errorf("zh: %q (%s)", got, Lang())
	}
	Use("ja")
	if got := T(message); got != "最新バージョンに更新する" {
		t.Errorf("ja: %q", got)
	}
	// A message no catalog has is said as written.
	if got := T("a sentence nobody has translated"); got != "a sentence nobody has translated" {
		t.Errorf("not in the catalog: %q", got)
	}
	// Verbs are filled in after translation, and %w still wraps. The
	// Japanese takes the address before the verb, the English after it.
	inner := errors.New("boom")
	err := Errorf("cannot sign in to %s: %w", "https://chat.example.test", inner)
	if got := err.Error(); got != "https://chat.example.test にログインできません：boom" || !errors.Is(err, inner) {
		t.Errorf("Errorf: %q", got)
	}
	Use("zh")
	if got := Tf("⏸ Within %d minutes this room had %d messages in which agents named each other, so delivery is paused for %d minutes. Say anything in this room and it resumes at once.", 5, 20, 10); !strings.Contains(got, "在 5 分鐘內有 20 則") || !strings.Contains(got, "暫停送達 10 分鐘") {
		t.Errorf("with numbers: %q", got)
	}
	// Every language's way of saying it, the one in use first.
	if got := Every(message); len(got) != 3 || got[0] != "升級到最新版本" || !slices.Contains(got, message) || !slices.Contains(got, "最新バージョンに更新する") {
		t.Errorf("Every: %q", got)
	}
	if got := Every("a sentence nobody has translated"); len(got) != 1 {
		t.Errorf("Every, not in the catalog: %q", got)
	}
	Use("tlh")
	if Lang() != Source {
		t.Errorf("a language that is none of ours: %s", Lang())
	}
}

func TestVerbs(t *testing.T) {
	for format, want := range map[string]map[int]string{
		"nothing to fill in, 100%%":  {},
		"%s has %d":                  {1: "s", 2: "d"},
		"%[2]d of them are in %[1]s": {1: "s", 2: "d"},
		"%[2]d, then %q, and %[1]v":  {1: "v", 2: "d", 3: "q"},
		"%-8s|%6.2f":                 {1: "s", 2: "f"},
	} {
		if got := catalog.Verbs(format); !reflect.DeepEqual(got, want) {
			t.Errorf("Verbs(%q) = %v, want %v", format, got, want)
		}
	}
}

// A translation flagged fuzzy is a guess that nobody has checked: it is
// not compiled in, and counts as still to be done.
func TestFuzzyTranslationsAreNotUsed(t *testing.T) {
	entries, err := catalog.ParsePO([]byte("msgid \"\"\nmsgstr \"Language: ja\\n\"\n\n" +
		"#, fuzzy\nmsgid \"a\"\nmsgstr \"guess\"\n\n" +
		"#, c-format, fuzzy\nmsgid \"b %s\"\nmsgstr \"guess %s\"\n\n" +
		"# fuzzy is only a word here\n#, c-format\nmsgid \"c\"\nmsgstr \"checked\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadMO(catalog.CompileMO(entries))
	if err != nil || len(got) != 1 || got["c"] != "checked" {
		t.Errorf("compiled: %v, %v", got, err)
	}
	_, _, missing := catalog.Merge("ja", entries, []catalog.Message{{ID: "a"}, {ID: "b %s"}, {ID: "c"}})
	if !reflect.DeepEqual(missing, []string{"a", "b %s"}) {
		t.Errorf("still to translate: %q", missing)
	}
}

func TestReadMO(t *testing.T) {
	data := catalog.CompileMO([]catalog.Entry{catalog.Header("zh_TW"), {ID: "hello\n", Str: "你好\n"}, {ID: "a", Str: "甲"}, {ID: "not translated yet"}})
	got, err := ReadMO(data)
	if err != nil || len(got) != 2 || got["hello\n"] != "你好\n" || got["a"] != "甲" {
		t.Fatalf("ReadMO = %v, %v", got, err)
	}
	for name, bad := range map[string][]byte{
		"empty": nil, "not a catalog": []byte("<html>not a catalog at all</html>"),
		"cut short": data[:len(data)-12], "tables past the end": append(append([]byte{}, data[:8]...), 0xff, 0xff, 0xff, 0x7f, 28, 0, 0, 0, 28, 0, 0, 0),
	} {
		if got, err := ReadMO(bad); err == nil {
			t.Errorf("%s: read as %v", name, got)
		}
	}
}

// TestCatalogs holds the translations to the code: every message the code
// says is in every catalog with a translation that takes the same
// arguments, no catalog keeps a message the code no longer has, and the
// compiled catalogs are those of the .po files. `go generate ./po` puts
// right what it can; the translations are for a person to write.
func TestCatalogs(t *testing.T) {
	root := filepath.Join("..", "..")
	messages, problems, err := catalog.Extract(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	if len(messages) == 0 {
		t.Fatal("no messages were found in the code")
	}
	files, _ := filepath.Glob(filepath.Join(root, "po", "*.po"))
	langs := map[string]bool{}
	for _, file := range files {
		name := filepath.Base(file)
		lang := strings.TrimSuffix(name, ".po")
		langs[lang] = true
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := catalog.ParsePO(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		merged, dropped, missing := catalog.Merge(lang, entries, messages)
		for _, id := range missing {
			t.Errorf("%s: no translation of %q, or one still flagged fuzzy", name, id)
		}
		for _, id := range dropped {
			t.Errorf("%s: %q is not said by the code any more; run go generate ./po", name, id)
		}
		if !bytes.Equal(catalog.FormatPO(merged), data) {
			t.Errorf("%s is not as go generate ./po writes it; run it", name)
		}
		for _, e := range entries {
			if e.ID == "" || e.Str == "" {
				continue
			}
			want, got := catalog.Verbs(e.ID), catalog.Verbs(e.Str)
			if len(want) != len(got) {
				t.Errorf("%s: %q takes %v, its translation %v", name, e.ID, want, got)
				continue
			}
			for position, verb := range want {
				if got[position] != verb {
					t.Errorf("%s: %q takes %v, its translation %v", name, e.ID, want, got)
					break
				}
			}
			// What a message begins and ends with is often part of how it
			// is put together with others: a line break, a colon's space.
			if strings.HasSuffix(e.ID, "\n") != strings.HasSuffix(e.Str, "\n") || strings.HasPrefix(e.ID, "\n") != strings.HasPrefix(e.Str, "\n") {
				t.Errorf("%s: the translation of %q does not begin and end with the line breaks it has", name, e.ID)
			}
		}
		compiled, err := os.ReadFile(strings.TrimSuffix(file, ".po") + ".mo")
		if err != nil || !bytes.Equal(compiled, catalog.CompileMO(entries)) {
			t.Errorf("%s.mo is not %s compiled; run go generate ./po", lang, name)
		}
	}
	// Every language Pick can answer has a catalog, the one the messages
	// are written in aside, and every catalog is one Pick can answer.
	for _, lang := range catalogs {
		if !langs[lang] {
			t.Errorf("no catalog for %s", lang)
		}
		delete(langs, lang)
	}
	for lang := range langs {
		t.Errorf("%s.po is a catalog no language is given; name it in catalogs", lang)
	}
}

func TestParsePORefusesWhatItWouldNotUse(t *testing.T) {
	for name, text := range map[string]string{
		"a context":      "msgctxt \"menu\"\nmsgid \"a\"\nmsgstr \"b\"\n",
		"a plural":       "msgid \"a\"\nmsgid_plural \"as\"\nmsgstr[0] \"b\"\n",
		"twice":          "msgid \"a\"\nmsgstr \"b\"\n\nmsgid \"a\"\nmsgstr \"c\"\n",
		"a stray string": "\"a\"\n",
		"an odd escape":  "msgid \"a\\q\"\nmsgstr \"b\"\n",
	} {
		if got, err := catalog.ParsePO([]byte(text)); err == nil {
			t.Errorf("%s: read as %v", name, got)
		}
	}
	entries, err := catalog.ParsePO([]byte("# a note\n#: a.go b.go\nmsgid \"\"\n\"one\\n\"\n\"two\\t\\\"three\\\"\\\\\"\nmsgstr \"x\"\n"))
	if err != nil || len(entries) != 1 || entries[0].ID != "one\ntwo\t\"three\"\\" || entries[0].Str != "x" || len(entries[0].Files) != 2 || len(entries[0].Comments) != 1 {
		t.Fatalf("ParsePO = %+v, %v", entries, err)
	}
	if again, err := catalog.ParsePO(catalog.FormatPO(entries)); err != nil || again[0].ID != entries[0].ID || again[0].Str != "x" {
		t.Fatalf("written and read back: %+v, %v", again, err)
	}
}
