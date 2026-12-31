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

// checkFiles reports the problems that problemsIn finds in each file of the
// repository whose path matches files. It enters no directory whose name
// matches skipDirs.
func checkFiles(t *testing.T, skipDirs, files string, problemsIn func(path, text string) []string) {
	t.Helper()
	skip, want := regexp.MustCompile(skipDirs), regexp.MustCompile(files)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && skip.MatchString(d.Name()):
			return filepath.SkipDir
		case d.IsDir() || !want.MatchString(path):
			return nil
		}
		text, err := os.ReadFile(path)
		for _, problem := range problemsIn(filepath.ToSlash(path), string(text)) {
			t.Errorf("%s:%s", filepath.ToSlash(path), problem)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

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
	checkFiles(t, `^\.(git|claude)$`, `\.(go|md|tla|cfg|lean|yml)$`, writingProblems)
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

func writingProblems(path, text string) (problems []string) {
	isGo := strings.HasSuffix(path, ".go")
	for i, line := range strings.Split(text, "\n") {
		if strings.ContainsFunc(line, isDashOrEmoji) {
			problems = append(problems, fmt.Sprintf("%d: an em dash, en dash or emoji; the AGENTS.md writing rules ban them", i+1))
		}
		isProse := !isGo || strings.HasPrefix(strings.TrimSpace(line), "//")
		if word := fillerWords.FindString(line); isProse && word != "" {
			problems = append(problems, fmt.Sprintf("%d: filler word %q; write the fact in plain words (AGENTS.md writing rules)", i+1, word))
		}
	}
	return problems
}

func isDashOrEmoji(r rune) bool {
	isDash := r == '\u2013' || r == '\u2014'
	isEmoji := r == '\uFE0F' || (r >= 0x23E9 && r <= 0x23FA) || (r >= 0x2600 && r <= 0x27BF) || (r >= 0x2B00 && r <= 0x2BFF) || (r >= 0x1F000 && r <= 0x1FAFF)
	return isDash || isEmoji
}
