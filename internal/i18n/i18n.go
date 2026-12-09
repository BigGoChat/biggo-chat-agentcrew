// Package i18n puts what agcrew says to people into their language.
//
// A message is written in the code in English, the way gettext has it,
// and passed through T, Tf or Errorf where it is said. In another language
// it is looked up in that language's catalog (see package po), and a
// message the catalog lacks is said as it was written.
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/BigGoChat/biggo-chat-agentcrew/po"
)

// Source is the language the messages are written in, which is also what
// a person whose language is none of ours is given.
const Source = "en"

// catalogs are the compiled catalogs in package po, by language. The
// Chinese is that of Taiwan, and every Chinese locale is given it.
var catalogs = map[string]string{"zh": "zh_TW", "ja": "ja"}

// Variable names the language outright ("zh", "en", "ja", or a locale such
// as "ja_JP.UTF-8"), ahead of what the locale says. A launcher sets it for
// the processes that come after it, so that they speak the language it
// chose even where the CLI between them passes on little of the
// environment.
const Variable = "AGENTCREW_LANG"

type language struct {
	name     string
	messages map[string]string
}

var (
	mu      sync.RWMutex
	current *language
)

// known is the language of ours that a locale name stands for: "zh_TW.UTF-8",
// "ja-JP", "en_GB@euro".
func known(locale string) (string, bool) {
	name, _, _ := strings.Cut(locale, ".")
	name, _, _ = strings.Cut(name, "@")
	name = strings.ToLower(strings.TrimSpace(name))
	if i := strings.IndexAny(name, "_-"); i >= 0 {
		name = name[:i]
	}
	switch name {
	case "zh", "ja", "en":
		return name, true
	}
	return "", false
}

// Pick is the language for an environment, read the way gettext reads it:
// LC_ALL, then LC_MESSAGES, then LANG say the locale, and unless that is
// the C locale, LANGUAGE lists languages in order of preference ahead of
// it. Variable goes before all of them.
func Pick(getenv func(string) string) string {
	if lang, ok := known(getenv(Variable)); ok {
		return lang
	}
	locale := ""
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if locale = getenv(name); locale != "" {
			break
		}
	}
	if base, _, _ := strings.Cut(locale, "."); base != "" && base != "C" && base != "POSIX" {
		for _, name := range strings.Split(getenv("LANGUAGE"), ":") {
			if lang, ok := known(name); ok {
				return lang
			}
		}
	}
	if lang, ok := known(locale); ok {
		return lang
	}
	return Source
}

func load(name string) *language {
	l := &language{name: name}
	file, ok := catalogs[name]
	if !ok {
		return l
	}
	// A catalog that cannot be read leaves the messages as written, which
	// is better than no message.
	if data, err := po.Files.ReadFile(file + ".mo"); err == nil {
		l.messages, _ = ReadMO(data)
	}
	return l
}

func active() *language {
	mu.RLock()
	l := current
	mu.RUnlock()
	if l != nil {
		return l
	}
	mu.Lock()
	defer mu.Unlock()
	if current == nil {
		current = load(Pick(os.Getenv))
	}
	return current
}

// Use sets the language, in place of the one the environment gives. A name
// that is none of ours means the language the messages are written in.
func Use(name string) {
	lang, ok := known(name)
	if !ok {
		lang = Source
	}
	l := load(lang)
	mu.Lock()
	current = l
	mu.Unlock()
}

// Lang is the language in use: "zh", "en" or "ja".
func Lang() string { return active().name }

// T is a message in the person's language.
func T(message string) string {
	if translated := active().messages[message]; translated != "" {
		return translated
	}
	return message
}

// Every is a message in each of the languages, the one in use first. It
// is for telling a message that an earlier run said, perhaps in another
// language, from what else is on the page.
func Every(message string) []string {
	out := []string{T(message)}
	if out[0] != message {
		out = append(out, message)
	}
	for lang := range catalogs {
		if translated := load(lang).messages[message]; translated != "" && translated != out[0] {
			out = append(out, translated)
		}
	}
	return out
}

// Tf is T for a message with verbs in it. A translation that puts the
// arguments in another order names them: %[2]s.
func Tf(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }

// Errorf is fmt.Errorf with the format translated; %w wraps as it does
// there.
func Errorf(format string, args ...any) error { return fmt.Errorf(T(format), args...) }
