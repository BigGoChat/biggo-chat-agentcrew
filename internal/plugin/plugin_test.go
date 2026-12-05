package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillBody(t *testing.T) {
	body := SkillBody()
	if !strings.HasPrefix(body, "# Working through chat") {
		t.Errorf("front matter left in, or the skill moved: %.80q", body)
	}
	if strings.Contains(body, "description:") {
		t.Error("front matter left in")
	}
}

func TestWriteSkill(t *testing.T) {
	dir := t.TempDir()
	root, err := WriteSkill(dir)
	if err != nil || root != dir {
		t.Fatal(root, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, SkillName, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "---\nname: "+SkillName+"\ndescription: ") {
		t.Errorf("front matter: %.80q", data)
	}
}
