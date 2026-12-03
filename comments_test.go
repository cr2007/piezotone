package piezotone

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

var commentBaseline = map[string]int{
	"cmd/piezotone/golden_test.go":    5,
	"cmd/piezotone/main.go":           1,
	"cmd/piezotone/main_test.go":      4,
	"cmd/piezotone/testdata/gen.go":   23,
	"decode.go":                       10,
	"decode_test.go":                  6,
	"fuzz_test.go":                    4,
	"midi.go":                         57,
	"midi/fuzz_test.go":               3,
	"midi/midi.go":                    1,
	"midi/midi_test.go":               1,
	"midi_test.go":                    50,
	"note.go":                         2,
	"onset_test.go":                   11,
	"opendisplay/opendisplay.go":      12,
	"opendisplay/opendisplay_test.go": 11,
	"pcm_test.go":                     26,
	"pitch.go":                        79,
	"rtttl/fuzz_test.go":              1,
	"rtttl/rtttl.go":                  9,
	"rtttl/rtttl_test.go":             7,
	"wav.go":                          3,
	"wav_test.go":                     6,
}

func TestCommentRatchet(t *testing.T) {
	got := map[string]int{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != "." && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		if n := implementationComments(t, path); n > 0 {
			got[filepath.ToSlash(path)] = n
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for path, n := range got {
		if n > commentBaseline[path] {
			t.Errorf("%s: %d comment lines, more than the baseline %d. Use a name, a test or an ADR instead.", path, n, commentBaseline[path])
		}
	}
	for path, want := range commentBaseline {
		if got[path] < want {
			t.Errorf("%s: %d comment lines, fewer than the baseline %d. Lower the baseline in comments_test.go.", path, got[path], want)
		}
	}
}

func implementationComments(t *testing.T, path string) int {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	api := map[*ast.CommentGroup]bool{f.Doc: true}
	if !strings.HasSuffix(path, "_test.go") {
		markAPIDocs(f, api)
	}
	n := 0
	for _, g := range f.Comments {
		if api[g] {
			continue
		}
		for _, c := range g.List {
			if !strings.HasPrefix(c.Text, "//go:") {
				n++
			}
		}
	}
	return n
}

func markAPIDocs(f *ast.File, api map[*ast.CommentGroup]bool) {
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			api[d.Doc] = d.Name.IsExported()
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					if s.Name.IsExported() {
						api[d.Doc], api[s.Doc] = true, true
						markFieldDocs(s, api)
					}
				case *ast.ValueSpec:
					if s.Names[0].IsExported() {
						api[d.Doc], api[s.Doc] = true, true
					}
				}
			}
		}
	}
}

func markFieldDocs(s *ast.TypeSpec, api map[*ast.CommentGroup]bool) {
	st, ok := s.Type.(*ast.StructType)
	if !ok {
		return
	}
	for _, fl := range st.Fields.List {
		if len(fl.Names) > 0 && fl.Names[0].IsExported() {
			api[fl.Doc], api[fl.Comment] = true, true
		}
	}
}
