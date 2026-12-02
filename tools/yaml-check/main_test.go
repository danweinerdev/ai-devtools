package main

import (
	"strings"
	"testing"
)

func TestValidFilesHaveNoProblems(t *testing.T) {
	for name, text := range map[string]string{
		"a.yml":     "on:\n  push:\n    branches: [main]\n",
		"b.yaml":    "a: 1\n---\nb: 2\n",
		"c.md":      "---\nname: x\ndescription: \"Does x: then y.\"\ntags: [a, b]\n---\n# Body: with colons\n",
		"d.md":      "# No frontmatter\n\ndescription: this: is body text\n",
		"e.md":      "---\n---\nbody\n",
		"f.md":      "---\nname: x\n---",
		"g.md":      "---\r\nname: x\r\n---\r\nbody\r\n",
		"h.yml":     "",
		"i.md":      "",
		"j/k/SK.md": "---\nlist:\n  - a\n  - b\n---\n",
	} {
		if got := check(name, []byte(text)); len(got) != 0 {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// An unquoted ": " inside a plain scalar is the error the plugin compiler's
// subset accepts and a standard parser refuses. Its line is the file's line,
// counting the opening "---".
func TestUnquotedColonInFrontmatterNamesTheFileLine(t *testing.T) {
	got := check("skills/x/SKILL.md", []byte("---\nname: x\ndescription: Does x: then y.\n---\nbody\n"))
	if len(got) != 1 || !strings.HasPrefix(got[0], "skills/x/SKILL.md:3: ") || !strings.Contains(got[0], "mapping values") {
		t.Fatalf("got %q", got)
	}
}

func TestErrorInALaterDocumentNamesItsLine(t *testing.T) {
	got := check("a.yml", []byte("a: 1\n---\nb: 2\nc: d: e\n"))
	if len(got) != 1 || !strings.HasPrefix(got[0], "a.yml:4: ") {
		t.Fatalf("got %q", got)
	}
}

func TestDuplicateKeyIsAProblem(t *testing.T) {
	got := check("x.md", []byte("---\nname: a\nname: b\n---\n"))
	if len(got) != 1 || !strings.HasPrefix(got[0], "x.md:3: ") || !strings.Contains(got[0], "already defined") {
		t.Fatalf("got %q", got)
	}
}

func TestUnclosedFrontmatterIsAProblem(t *testing.T) {
	got := check("x.md", []byte("---\nname: a\nbody\n"))
	if len(got) != 1 || got[0] != "x.md:1: frontmatter opened with --- but never closed" {
		t.Fatalf("got %q", got)
	}
}

func TestTabIndentationIsAProblem(t *testing.T) {
	got := check("x.yaml", []byte("a:\n\tb: 1\n"))
	if len(got) != 1 || !strings.HasPrefix(got[0], "x.yaml:2: ") {
		t.Fatalf("got %q", got)
	}
}
