package piezotone

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const maxStepWords = 12

var stepLine = regexp.MustCompile(`^// Step (\d+)(?:\.(\d+))?: (\S.*)$`)

func TestCommentForm(t *testing.T) {
	checkFiles(t, `^\..|^testdata$`, `\.go$`, func(path, src string) []string { return commentProblems(t, path, src) })
}

func TestCommentFormCatchesBadComments(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      int
	}{
		{"a function with a doc comment and ordered steps passes", "package p\n\n// F returns 1.\nfunc F() int {\n\t// Step 1: Start.\n\tx := 0\n\t// Step 1.1: Add.\n\tx++\n\t// Step 2: Return.\n\treturn x\n}\n", 0},
		{"a function needs a doc comment", "package p\n\nfunc F() {}\n", 1},
		{"a doc comment starts with the function name", "package p\n\n// Returns nothing.\nfunc F() {}\n", 1},
		{"a free comment in a body fails", "package p\n\n// F does nothing.\nfunc F() {\n\t// because of a workaround\n}\n", 1},
		{"steps start at 1 and go up in order", "package p\n\n// F does nothing.\nfunc F() {\n\t// Step 2: Two.\n\t// Step 1: One.\n}\n", 2},
		{"a step number has no gap", "package p\n\n// F does nothing.\nfunc F() {\n\t// Step 1: One.\n\t// Step 3: Three.\n}\n", 1},
		{"a step is brief", "package p\n\n// F does nothing.\nfunc F() {\n\t// Step 1: one two three four five six seven eight nine ten eleven twelve thirteen.\n}\n", 1},
		{"a stray comment between declarations fails", "package p\n\n// F does nothing.\nfunc F() {}\n\n// stray\n\nvar x = 1\n", 1},
		{"go directives pass", "package p\n\n//go:generate echo\n\n// F does nothing.\nfunc F() {}\n", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := len(commentProblems(t, "x.go", c.src)); got != c.want {
				t.Errorf("%d problems, want %d", got, c.want)
			}
		})
	}
}

func commentProblems(t *testing.T, path, src string) (problems []string) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	report := func(pos token.Pos, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%d: %s", fset.Position(pos).Line, fmt.Sprintf(format, args...)))
	}
	allowed := map[*ast.CommentGroup]bool{f.Doc: true}
	ast.Inspect(f, func(n ast.Node) (visitChildren bool) {
		switch n := n.(type) {
		case *ast.FuncDecl:
			allowed[n.Doc] = true
			name, isTest := n.Name.Name, strings.HasSuffix(path, "_test.go")
			if startsWithName := strings.HasPrefix(n.Doc.Text(), name+" "); !isTest && !startsWithName {
				report(n.Pos(), "func %s needs a doc comment that starts with %q", name, name)
			}
			var steps []*ast.Comment
			for _, g := range f.Comments {
				if n.Body != nil && n.Body.Lbrace < g.Pos() && g.Pos() < n.Body.Rbrace {
					allowed[g], steps = true, append(steps, g.List...)
				}
			}
			reportBadSteps(steps, report)
			return false
		case *ast.GenDecl:
			allowed[n.Doc] = true
		case *ast.TypeSpec:
			allowed[n.Doc], allowed[n.Comment] = true, true
			_, isStruct := n.Type.(*ast.StructType)
			return isStruct
		case *ast.ValueSpec:
			allowed[n.Doc], allowed[n.Comment] = true, true
			return false
		case *ast.Field:
			allowed[n.Doc], allowed[n.Comment] = true, true
			return false
		}
		return true
	})
	for _, g := range f.Comments {
		for _, c := range g.List {
			if !allowed[g] && !strings.HasPrefix(c.Text, "//go:") {
				report(c.Pos(), "comment outside a doc comment: %q", c.Text)
			}
		}
	}
	return problems
}

func reportBadSteps(comments []*ast.Comment, report func(pos token.Pos, format string, args ...any)) {
	major, minor := 0, 0
	for _, c := range comments {
		m := stepLine.FindStringSubmatch(c.Text)
		if m == nil {
			report(c.Pos(), "only \"// Step N: ...\" or \"// Step N.M: ...\" comments go in a function body, not %q", c.Text)
			continue
		}
		if words := len(strings.Fields(m[3])); words > maxStepWords {
			report(c.Pos(), "a step has %d words; keep it to %d", words, maxStepWords)
		}
		n, _ := strconv.Atoi(m[1])
		sub, _ := strconv.Atoi(m[2])
		sameMajorNextMinor := n == major && sub == minor+1
		nextMajor := n == major+1 && sub <= 1
		if !sameMajorNextMinor && !nextMajor {
			report(c.Pos(), "step %d.%d comes after step %d.%d; steps go up by one", n, sub, major, minor)
		}
		major, minor = n, sub
	}
}
