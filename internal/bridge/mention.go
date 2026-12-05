package bridge

import (
	"regexp"
	"strings"
)

// codeSpans matches what Markdown shows as code: a fenced block, closed or
// running to the end of the text, and an inline span.
var codeSpans = regexp.MustCompile("(?s)```.*?(?:```|$)|~~~.*?(?:~~~|$)|`[^`\n]*`")

// prose is the text with its code taken out. A codename inside a log or a
// snippet is being quoted, not addressed, and must not wake anyone.
func prose(text string) string {
	return codeSpans.ReplaceAllString(text, " ")
}

func nameChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

// mentions reports whether text addresses the codename with an @, as a
// whole name: "@web-1a2b3c" does not mention "web-1a2b3". This is the test
// for whether a room post is put in front of an agent (Article 6), so it
// errs towards not matching.
func mentions(text, codename string) bool {
	lower, name := strings.ToLower(prose(text)), "@"+strings.ToLower(codename)
	for from := 0; ; {
		i := strings.Index(lower[from:], name)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(name)
		from = end
		// "someone@web-1a2b3c" is an address, not a mention.
		if start > 0 && nameChar(lower[start-1]) {
			continue
		}
		// A full stop ends the sentence unless the name goes on after it:
		// "ask @web-1a2b3c." names it, "@web-1a2b3c.old" is someone else.
		rest := strings.TrimLeft(lower[end:], ".")
		if rest == "" || !nameChar(rest[0]) {
			return true
		}
	}
}

// namedIn returns those of names that text addresses.
func namedIn(text string, names []string) []string {
	var named []string
	for _, name := range names {
		if mentions(text, name) {
			named = append(named, name)
		}
	}
	return named
}

var atToken = regexp.MustCompile(`(^|[^a-z0-9_-])@([a-z0-9][a-z0-9._-]*)`)

// codenameShape is what every agent's name looks like: a work name and six
// characters. It is only used to word a warning, never to decide delivery.
var codenameShape = regexp.MustCompile(`^.+-[a-z0-9]{6}$`)

// atNames lists every @name written in the prose of text, lower-cased and
// without a sentence's trailing full stop.
func atNames(text string) []string {
	var names []string
	for _, m := range atToken.FindAllStringSubmatch(strings.ToLower(prose(text)), -1) {
		if name := strings.TrimRight(m[2], "."); name != "" {
			names = append(names, name)
		}
	}
	return names
}
