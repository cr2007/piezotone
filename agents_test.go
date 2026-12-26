package piezotone

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fillerWords add no fact to a sentence. AGENTS.md asks for plain technical text.
var fillerWords = regexp.MustCompile(`(?i)\b(robust|seamless(ly)?|leverag(e|es|ing)|comprehensive|utiliz(e|es|ing)|delve|crucial|essentially|basically|simply)\b`)

// proseFiles are the file kinds that hold prose or comments.
var proseFiles = map[string]bool{".go": true, ".md": true, ".tla": true, ".cfg": true, ".lean": true, ".yml": true}

func TestAgentsRulesAppearOnce(t *testing.T) {
	b, err := os.ReadFile("AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for i, line := range strings.Split(string(b), "\n") {
		rule := strings.TrimSpace(line)
		if isRuleOrHeading := strings.HasPrefix(rule, "- ") || strings.HasPrefix(rule, "## "); !isRuleOrHeading {
			continue
		}
		if first, ok := seen[rule]; ok {
			t.Errorf("AGENTS.md:%d repeats line %d: %.70s", i+1, first, rule)
			continue
		}
		seen[rule] = i + 1
	}
}

func TestWritingRules(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".claude") {
			return filepath.SkipDir
		}
		if d.IsDir() || !proseFiles[filepath.Ext(path)] {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, problem := range writingProblems(filepath.ToSlash(path), string(b)) {
			t.Error(problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWritingRulesCatchBadText(t *testing.T) {
	for _, c := range []struct {
		name, path, text string
		want             int
	}{
		{"plain text passes", "a.md", "The decoder stops at 30 min.", 0},
		{"an em dash fails", "a.md", "stops \u2014 at once", 1},
		{"an en dash fails", "a.tla", "1\u20132", 1},
		{"an emoji fails", "a.md", "done \U0001F680", 1},
		{"a star emoji fails", "a.md", "done \u2B50", 1},
		{"a clock emoji fails", "a.md", "wait \u23F0", 1},
		{"an arrow in prose passes", "a.md", "ms \u2192 frames", 0},
		{"an emoji variation selector fails", "a.md", "1\uFE0F", 1},
		{"a filler word in prose fails", "a.md", "a robust decoder", 1},
		{"a filler word in a Go comment fails", "a.go", "\t// Step 1: Simply return.", 1},
		{"a filler word in Go code passes", "a.go", "robust := true", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := len(writingProblems(c.path, c.text)); got != c.want {
				t.Errorf("%d problems, want %d", got, c.want)
			}
		})
	}
}

func writingProblems(path, text string) []string {
	isGo := strings.HasSuffix(path, ".go")
	var problems []string
	for i, line := range strings.Split(text, "\n") {
		if strings.ContainsFunc(line, isDashOrEmoji) {
			problems = append(problems, fmt.Sprintf("%s:%d: an em dash, en dash or emoji; the AGENTS.md writing rules ban them", path, i+1))
		}
		isProse := !isGo || strings.HasPrefix(strings.TrimSpace(line), "//")
		if word := fillerWords.FindString(line); isProse && word != "" {
			problems = append(problems, fmt.Sprintf("%s:%d: filler word %q; write the fact in plain words (AGENTS.md writing rules)", path, i+1, word))
		}
	}
	return problems
}

func isDashOrEmoji(r rune) bool {
	isDash := r == '\u2013' || r == '\u2014'
	isEmoji := r == '\uFE0F' || (r >= 0x23E9 && r <= 0x23FA) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0x2B00 && r <= 0x2BFF) || (r >= 0x1F000 && r <= 0x1FAFF)
	return isDash || isEmoji
}
