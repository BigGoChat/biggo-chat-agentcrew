package bridge

import (
	"regexp"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
)

// mentions reports whether text addresses the codename with an @, as a
// whole name. This is the test for whether a room post is put in front of
// an agent (Article 6); chat.Mentions has the rules.
func mentions(text, codename string) bool { return chat.Mentions(text, codename) }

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

// codenameShape is what every agent's name looks like: a work name and six
// characters. It is only used to word a warning, never to decide delivery.
var codenameShape = regexp.MustCompile(`^.+-[a-z0-9]{6}$`)

// atNames lists every @name written in the prose of text, lower-cased and
// without a sentence's trailing full stop.
func atNames(text string) []string { return chat.AtNames(text) }
