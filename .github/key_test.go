package main

import "testing"

func TestCodeChangesOnlyWhenGoReadsTheChange(t *testing.T) {
	const old = "package p\n\n// F returns 1.\nfunc F() int { return 1 }\n"
	for _, c := range []struct {
		name, before, after string
		same                bool
	}{
		{"another comment", old, "package p\n\n// F gives one.\nfunc F() int { return 1 }\n", true},
		{"a new comment line and an empty line", old, "package p\n\n\n// F returns 1.\n// It is small.\nfunc F() int { return 1 } // end\n", true},
		{"no comment", old, "package p\nfunc F() int { return 1 }\n", true},
		{"another number", old, "package p\n\n// F returns 1.\nfunc F() int { return 2 }\n", false},
		{"code that becomes a comment", "package p\nvar x = 1\nvar y = 2\n", "package p\nvar x = 1\n// var y = 2\n", false},
		{"a comment that joins two lines", "package p\nfunc f() { a()\nb() }\n", "package p\nfunc f() { a() // b() }\n}\n", false},
		{"a line end in place of a space", "package p\nfunc f() int { return 1 }\n", "package p\nfunc f() int { return\n1 }\n", false},
		{"two slashes in a string", "package p\nvar x = \"// a\"\n", "package p\nvar x = \"// b\"\n", false},
		{"a space in a raw string", "package p\nvar x = `a  // b`\n", "package p\nvar x = `a // b`\n", false},
		{"a go directive", "package p\n\n//go:noinline\nfunc f() {}\n", "package p\n\n//go:noescape\nfunc f() {}\n", false},
		{"a go directive that becomes a comment", "//go:build ignore\n\npackage p\n", "// go:build ignore\n\npackage p\n", false},
		{"the output of an example", "package p\nfunc ExampleF() {\n\t// Output: 1\n}\n", "package p\nfunc ExampleF() {\n\t// Output: 2\n}\n", false},
		{"a byte that Go refuses in a comment", "package p\n// a\n", "package p\n// \ufeffa\n", false},
		{"a block comment", "package p\n/*line a.go:1*/\n", "package p\n/*line a.go:2*/\n", false},
	} {
		if same := string(code([]byte(c.before))) == string(code([]byte(c.after))); same != c.same {
			t.Errorf("%s: the key is the same: %v, want %v", c.name, same, c.same)
		}
	}
}
