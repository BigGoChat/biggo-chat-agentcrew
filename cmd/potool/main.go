// potool keeps the translations in po/ in line with the code. Run from
// anywhere in the repository (`go generate ./po` does), it
//
//   - finds the messages the code says through package i18n,
//   - rewrites each po/<language>.po with those messages: translations
//     are kept, a new message gets an empty msgstr, one the code no longer
//     has is dropped,
//   - compiles each .po to the .mo beside it, which the executable carries.
//
// It says what is left to translate; the tests fail until that is done.
// `potool <language>` starts a catalog for a language that has none.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n/catalog"
)

func root() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod above %s", dir)
		}
		dir = parent
	}
}

func run() error {
	root, err := root()
	if err != nil {
		return err
	}
	messages, problems, err := catalog.Extract(root)
	if err != nil {
		return err
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, p)
	}
	files, err := filepath.Glob(filepath.Join(root, "po", "*.po"))
	if err != nil {
		return err
	}
	for _, lang := range os.Args[1:] {
		files = append(files, filepath.Join(root, "po", lang+".po"))
	}
	done := map[string]bool{}
	for _, file := range files {
		if done[file] {
			continue
		}
		done[file] = true
		lang := strings.TrimSuffix(filepath.Base(file), ".po")
		var old []catalog.Entry
		if data, err := os.ReadFile(file); err == nil {
			if old, err = catalog.ParsePO(data); err != nil {
				return fmt.Errorf("%s: %w", file, err)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		merged, dropped, missing := catalog.Merge(lang, old, messages)
		if err := os.WriteFile(file, catalog.FormatPO(merged), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(strings.TrimSuffix(file, ".po")+".mo", catalog.CompileMO(merged), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "%s: %d messages, %d dropped, %d to translate\n", filepath.Base(file), len(merged)-1, len(dropped), len(missing))
		for _, id := range missing {
			fmt.Fprintf(os.Stderr, "  to translate: %q\n", id)
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d problems in how messages are written", len(problems))
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "potool:", err)
		os.Exit(1)
	}
}
