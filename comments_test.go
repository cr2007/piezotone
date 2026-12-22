package piezotone

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const maxStepWords = 12

var stepLine = regexp.MustCompile(`^// Step (\d+)(?:\.(\d+))?: (\S.*)$`)

func TestCommentForm(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		skipDir := d.IsDir() && path != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata")
		if skipDir {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		for _, problem := range commentProblems(t, path) {
			t.Errorf("%s:%s", filepath.ToSlash(path), problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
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
			if got := len(commentProblemsIn(t, "x.go", c.src)); got != c.want {
				t.Errorf("%d problems, want %d", got, c.want)
			}
		})
	}
}

func commentProblems(t *testing.T, path string) []string {
	return commentProblemsIn(t, path, nil)
}

func commentProblemsIn(t *testing.T, path string, src any) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	isTest := strings.HasSuffix(path, "_test.go")
	allowed := map[*ast.CommentGroup]bool{f.Doc: true}
	var problems []string
	report := func(pos token.Pos, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%d: %s", fset.Position(pos).Line, fmt.Sprintf(format, args...)))
	}
	var bodies []*ast.BlockStmt
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			allowed[decl.Doc] = true
			if decl.Body != nil {
				bodies = append(bodies, decl.Body)
			}
			if isTest {
				continue
			}
			name := decl.Name.Name
			startsWithName := decl.Doc != nil && strings.HasPrefix(decl.Doc.Text(), name+" ")
			if !startsWithName {
				report(decl.Pos(), "func %s needs a doc comment that starts with %q", name, name)
			}
		case *ast.GenDecl:
			allowed[decl.Doc] = true
			for _, spec := range decl.Specs {
				markSpecDocs(spec, allowed)
			}
		}
	}
	for _, g := range f.Comments {
		inBody := bodyOf(bodies, g.Pos()) != nil
		if allowed[g] || inBody {
			continue
		}
		for _, c := range g.List {
			if !strings.HasPrefix(c.Text, "//go:") {
				report(c.Pos(), "comment outside a doc comment: %q", c.Text)
			}
		}
	}
	for _, body := range bodies {
		problems = append(problems, stepProblems(fset, f, body)...)
	}
	return problems
}

func markSpecDocs(spec ast.Spec, allowed map[*ast.CommentGroup]bool) {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		allowed[s.Doc], allowed[s.Comment] = true, true
		if st, ok := s.Type.(*ast.StructType); ok {
			for _, field := range st.Fields.List {
				allowed[field.Doc], allowed[field.Comment] = true, true
			}
		}
	case *ast.ValueSpec:
		allowed[s.Doc], allowed[s.Comment] = true, true
	}
}

func bodyOf(bodies []*ast.BlockStmt, pos token.Pos) *ast.BlockStmt {
	for _, b := range bodies {
		if b.Lbrace < pos && pos < b.Rbrace {
			return b
		}
	}
	return nil
}

func stepProblems(fset *token.FileSet, f *ast.File, body *ast.BlockStmt) []string {
	var problems []string
	major, minor := 0, 0
	for _, g := range f.Comments {
		if g.Pos() <= body.Lbrace || g.Pos() >= body.Rbrace {
			continue
		}
		for _, c := range g.List {
			line := fset.Position(c.Pos()).Line
			m := stepLine.FindStringSubmatch(c.Text)
			if m == nil {
				problems = append(problems, fmt.Sprintf("%d: only \"// Step N: ...\" or \"// Step N.M: ...\" comments go in a function body, not %q", line, c.Text))
				continue
			}
			if words := len(strings.Fields(m[3])); words > maxStepWords {
				problems = append(problems, fmt.Sprintf("%d: a step has %d words; keep it to %d", line, words, maxStepWords))
			}
			n, _ := strconv.Atoi(m[1])
			sub := 0
			if m[2] != "" {
				sub, _ = strconv.Atoi(m[2])
			}
			sameMajorNextMinor := n == major && sub == minor+1
			nextMajor := n == major+1 && sub <= 1
			if !sameMajorNextMinor && !nextMajor {
				problems = append(problems, fmt.Sprintf("%d: step %s comes after step %d.%d; steps go up by one", line, strings.TrimSuffix(m[1]+"."+m[2], "."), major, minor))
			}
			major, minor = n, sub
		}
	}
	return problems
}
