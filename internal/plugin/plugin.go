// Package plugin carries the Claude Code plugin that goes with the bridge:
// the skill that teaches an agent how to work through chat. It is compiled
// into the binary and written out when a session is launched, so there is
// nothing to install separately and it always matches the binary.
package plugin

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed all:files
var files embed.FS

// Write puts the plugin under dir, replacing what was there, and returns
// the directory to pass to `claude --plugin-dir`.
func Write(dir string) (string, error) {
	root := filepath.Join(dir, "plugin")
	if err := os.RemoveAll(root); err != nil {
		return "", err
	}
	err := fs.WalkDir(files, "files", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("files", path)
		target := filepath.Join(root, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	return root, err
}

// SkillBody is the chat skill without its front matter, for a CLI that
// has no skills and gets the rules with its first chat message instead.
func SkillBody() string {
	data, err := files.ReadFile("files/skills/chat/SKILL.md")
	if err != nil {
		return ""
	}
	text := string(data)
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if _, body, ok := strings.Cut(rest, "\n---\n"); ok {
			text = body
		}
	}
	return strings.TrimSpace(text)
}

// SkillName is the chat skill's name where it is installed on its own,
// outside the Claude Code plugin (which namespaces it as agentcrew:chat).
const SkillName = "agentcrew-chat"

// WriteSkill puts the chat skill under dir as a skill root of its own,
// dir/agentcrew-chat/SKILL.md, for a CLI that loads skills from a
// directory it is pointed at (Codex, opencode, agy). It returns dir.
func WriteSkill(dir string) (string, error) {
	data, err := files.ReadFile("files/skills/chat/SKILL.md")
	if err != nil {
		return "", err
	}
	// The name in the front matter must match the directory.
	text := strings.Replace(string(data), "\nname: chat\n", "\nname: "+SkillName+"\n", 1)
	target := filepath.Join(dir, SkillName)
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "", err
	}
	return dir, os.WriteFile(filepath.Join(target, "SKILL.md"), []byte(text), 0o600)
}
