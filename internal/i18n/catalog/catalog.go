// Package catalog is the workshop side of the translations: it finds the
// messages in the code, reads and writes .po files and compiles them to
// .mo. cmd/potool and the tests use it; the executable people run reads
// the compiled catalogs with package i18n and has none of this in it.
package catalog

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Entry is one message of a .po file. The header is the entry whose ID is
// empty.
type Entry struct {
	// Comments are the lines above the entry that are a translator's
	// ("# …") or flags ("#, …"). Where the message is used ("#: …") is
	// kept apart, since it is written anew from the code each time.
	Comments []string
	Files    []string
	ID, Str  string
}

// Fuzzy reports whether the entry is flagged as a guess for a person to
// check ("#, fuzzy"), as msgmerge and the editors of .po files flag one.
// Its translation is not used until the flag is taken off.
func (e Entry) Fuzzy() bool {
	for _, c := range e.Comments {
		if flags, ok := strings.CutPrefix(c, "#,"); ok {
			for _, flag := range strings.Split(flags, ",") {
				if strings.TrimSpace(flag) == "fuzzy" {
					return true
				}
			}
		}
	}
	return false
}

// ParsePO reads a .po file. Contexts and plural forms are refused and not
// skipped: nothing here would use them, and a translation that seems to
// be there and is never shown is worse than an error.
func ParsePO(data []byte) ([]Entry, error) {
	var entries []Entry
	var entry Entry
	var into *string
	started := false
	flush := func() {
		if started {
			entries = append(entries, entry)
		}
		entry, into, started = Entry{}, nil, false
	}
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		fail := func(why string) ([]Entry, error) { return nil, fmt.Errorf("line %d: %s", n+1, why) }
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "#:"):
			if into != nil {
				flush()
			}
			entry.Files = append(entry.Files, strings.Fields(line[2:])...)
		case strings.HasPrefix(line, "#"):
			if into != nil {
				flush()
			}
			entry.Comments = append(entry.Comments, line)
		case strings.HasPrefix(line, "msgid "), strings.HasPrefix(line, "msgstr "):
			keyword, rest, _ := strings.Cut(line, " ")
			if keyword == "msgid" {
				if into != nil {
					flush()
				}
				into, started = &entry.ID, true
			} else {
				if !started {
					return fail("msgstr without a msgid")
				}
				into = &entry.Str
			}
			text, err := unquote(rest)
			if err != nil {
				return fail(err.Error())
			}
			*into = text
		case strings.HasPrefix(line, `"`):
			if into == nil {
				return fail("a string that belongs to nothing")
			}
			text, err := unquote(line)
			if err != nil {
				return fail(err.Error())
			}
			*into += text
		default:
			return fail("not understood (contexts and plural forms are not supported): " + line)
		}
	}
	flush()
	seen := map[string]bool{}
	for _, e := range entries {
		if seen[e.ID] {
			return nil, fmt.Errorf("the message %q is there twice", e.ID)
		}
		seen[e.ID] = true
	}
	return entries, nil
}

func unquote(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", fmt.Errorf("not a quoted string: %s", s)
	}
	var out strings.Builder
	body := s[1 : len(s)-1]
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '"' {
			return "", fmt.Errorf("a quote that is not escaped: %s", s)
		}
		if c != '\\' {
			out.WriteByte(c)
			continue
		}
		i++
		if i == len(body) {
			return "", fmt.Errorf("a backslash at the end: %s", s)
		}
		switch body[i] {
		case 'n':
			out.WriteByte('\n')
		case 't':
			out.WriteByte('\t')
		case '"', '\\':
			out.WriteByte(body[i])
		default:
			return "", fmt.Errorf(`\%c is not an escape known here: %s`, body[i], s)
		}
	}
	return out.String(), nil
}

var escaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)

// quoted writes a string the way gettext's own tools do: one that has
// lines in it starts with an empty string and has a line of the file for
// each of its own.
func quoted(keyword, s string) string {
	if !strings.Contains(strings.TrimSuffix(s, "\n"), "\n") {
		return keyword + ` "` + escaper.Replace(s) + "\"\n"
	}
	var out strings.Builder
	out.WriteString(keyword + " \"\"\n")
	for _, line := range strings.SplitAfter(s, "\n") {
		if line != "" {
			out.WriteString(`"` + escaper.Replace(line) + "\"\n")
		}
	}
	return out.String()
}

// FormatPO writes a .po file.
func FormatPO(entries []Entry) []byte {
	var out bytes.Buffer
	for i, e := range entries {
		if i > 0 {
			out.WriteString("\n")
		}
		for _, c := range e.Comments {
			out.WriteString(c + "\n")
		}
		for _, f := range e.Files {
			out.WriteString("#: " + f + "\n")
		}
		out.WriteString(quoted("msgid", e.ID))
		out.WriteString(quoted("msgstr", e.Str))
	}
	return out.Bytes()
}

// Header is the first entry of a new .po file for a language.
func Header(lang string) Entry {
	return Entry{Str: "Project-Id-Version: agentcrew\n" +
		"Language: " + lang + "\n" +
		"MIME-Version: 1.0\n" +
		"Content-Type: text/plain; charset=UTF-8\n" +
		"Content-Transfer-Encoding: 8bit\n"}
}

// CompileMO is the .mo file of entries: what msgfmt would write, less the
// hash table, which a reader does not need. Entries without a translation
// and those flagged fuzzy are left out, as msgfmt leaves them out; the
// header is kept whatever its flags.
func CompileMO(entries []Entry) []byte {
	var kept []Entry
	for _, e := range entries {
		if e.Str != "" && (e.ID == "" || !e.Fuzzy()) {
			kept = append(kept, e)
		}
	}
	// A reader may look a message up by bisection.
	sort.Slice(kept, func(i, j int) bool { return kept[i].ID < kept[j].ID })
	const header = 28
	n := len(kept)
	tables := make([]byte, 16*n)
	var strs bytes.Buffer
	at := header + 16*n
	put := func(slot int, s string) {
		binary.LittleEndian.PutUint32(tables[slot:], uint32(len(s)))
		binary.LittleEndian.PutUint32(tables[slot+4:], uint32(at+strs.Len()))
		strs.WriteString(s)
		strs.WriteByte(0)
	}
	for i, e := range kept {
		put(8*i, e.ID)
	}
	for i, e := range kept {
		put(8*n+8*i, e.Str)
	}
	out := make([]byte, header, at+strs.Len())
	for i, v := range []uint32{0x950412de, 0, uint32(n), header, uint32(header + 8*n), 0, uint32(at)} {
		binary.LittleEndian.PutUint32(out[4*i:], v)
	}
	out = append(out, tables...)
	return append(out, strs.Bytes()...)
}

// Message is a message found in the code.
type Message struct {
	ID    string
	Files []string // where it is said, relative to the root, in order
}

// functions are those of package i18n whose first argument is a message.
var functions = map[string]bool{"T": true, "Tf": true, "Errorf": true, "Every": true}

// han reports whether a string has Chinese in it, or the punctuation that
// goes with it: a full-width colon alone is said to a person too.
func han(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || (r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xffef) {
			return true
		}
	}
	return false
}

// constant is the value of an expression made of string literals and +.
func constant(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return constant(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		a, ok := constant(e.X)
		b, ok2 := constant(e.Y)
		return a + b, ok && ok2
	}
	return "", false
}

// Extract finds the messages in the Go code under root, in the order
// they come in, and what is wrong with how messages are written there: a
// message that is not a literal cannot be found for translation, and a
// string in Chinese is a message written in the wrong place, since the
// code says things in English and the Chinese is in its catalog. Tests
// are left out.
func Extract(root string) (messages []Message, problems []string, err error) {
	index := map[string]int{}
	fset := token.NewFileSet()
	walk := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "notes" || name == "test" || name == "dist" || name == "site" || name == "bin") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		// The name this file knows package i18n by, if it uses it.
		pkg := ""
		for _, imp := range file.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); strings.HasSuffix(p, "/internal/i18n") {
				pkg = "i18n"
				if imp.Name != nil {
					pkg = imp.Name.Name
				}
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !functions[sel.Sel.Name] {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); !ok || pkg == "" || x.Name != pkg {
				return true
			}
			where := fmt.Sprintf("%s:%d", rel, fset.Position(call.Pos()).Line)
			id, ok := constant(call.Args[0])
			if !ok {
				problems = append(problems, where+": the message is not a string literal, so it cannot be found for translation")
				return true
			}
			if id == "" {
				problems = append(problems, where+": an empty message")
				return true
			}
			i, ok := index[id]
			if !ok {
				i = len(messages)
				index[id] = i
				messages = append(messages, Message{ID: id})
			}
			if files := messages[i].Files; len(files) == 0 || files[len(files)-1] != rel {
				messages[i].Files = append(files, rel)
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(lit.Value); err == nil && han(s) {
				problems = append(problems, fmt.Sprintf("%s:%d: a string in Chinese: write the message in English, through i18n.T, Tf or Errorf, and its Chinese in po/zh_TW.po", rel, fset.Position(lit.Pos()).Line))
			}
			return true
		})
		return nil
	}
	if err := filepath.WalkDir(root, walk); err != nil {
		return nil, nil, err
	}
	return messages, problems, nil
}

// Merge brings the entries of a .po file in line with the messages of the
// code: in the code's order, a translation kept where the message still
// exists, an empty entry for a new message. dropped are the messages that
// are gone, missing those still to be translated, which a translation
// flagged fuzzy is too.
func Merge(lang string, old []Entry, messages []Message) (merged []Entry, dropped, missing []string) {
	header := Header(lang)
	had := map[string]Entry{}
	for _, e := range old {
		if e.ID == "" {
			header = e
			continue
		}
		had[e.ID] = e
	}
	merged = append(merged, header)
	current := map[string]bool{}
	for _, m := range messages {
		current[m.ID] = true
		e := had[m.ID]
		e.ID, e.Files = m.ID, m.Files
		if e.Str == "" || e.Fuzzy() {
			missing = append(missing, m.ID)
		}
		merged = append(merged, e)
	}
	for _, e := range old {
		if e.ID != "" && !current[e.ID] {
			dropped = append(dropped, e.ID)
		}
	}
	return merged, dropped, missing
}

var verb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0]*(?:\d+)?(?:\.\d+)?([a-zA-Z%])`)

// Verbs is what a format takes: the verb for each argument, by position.
// Arguments named out of order (%[2]s) land where they belong.
func Verbs(format string) map[int]string {
	out := map[int]string{}
	next := 1
	for _, m := range verb.FindAllStringSubmatch(format, -1) {
		if m[2] == "%" {
			continue
		}
		if m[1] != "" {
			next, _ = strconv.Atoi(m[1])
		}
		out[next] = m[2]
		next++
	}
	return out
}
