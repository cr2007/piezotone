package piezotone

import (
	"os"
	"strings"
	"testing"
)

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
