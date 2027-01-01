// Command key prints one hash of the names, the modes and the content of the
// files in the list on standard input. In a Go file only the code counts, so a
// comment or an empty line does not change the hash.
//
//	git ls-files -sz | go run .github/key.go
package main

import (
	"crypto/sha256"
	"fmt"
	"go/scanner"
	"go/token"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
)

// main prints the hash, and stops on a file that it cannot read.
func main() {
	files, err := io.ReadAll(os.Stdin)
	if err != nil || len(files) == 0 {
		log.Fatal("key: no files on standard input ", err)
	}
	h := sha256.New()
	for file := range strings.SplitSeq(strings.TrimSuffix(string(files), "\x00"), "\x00") {
		modeAndBlob, name, _ := strings.Cut(file, "\t")
		if strings.HasSuffix(name, ".go") {
			src, err := os.ReadFile(name)
			if err != nil {
				log.Fatal(err)
			}
			mode, _, _ := strings.Cut(modeAndBlob, " ")
			modeAndBlob = mode + string(code(src))
		}
		fmt.Fprintf(h, "%q %q\n", name, modeAndBlob)
	}
	fmt.Printf("%x\n", h.Sum(nil))
}

// prose matches a comment that Go and go test do not read: not a directive, a
// block comment, a build line or the output of an example.
var prose, readByGo = regexp.MustCompile(`^//(\s|$)`), regexp.MustCompile(`(?i)^//\s*(\+build|go:|(unordered )?output:)`)

// code returns the tokens of the Go file src without the comments that match
// [prose], or all of src when it is not correct Go.
func code(src []byte) (tokens []byte) {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, scanner.ScanComments)
	for {
		_, tok, text := s.Scan()
		if s.ErrorCount > 0 {
			return src
		}
		if tok == token.EOF {
			return tokens
		}
		if tok != token.COMMENT || !prose.MatchString(text) || readByGo.MatchString(text) {
			tokens = fmt.Appendf(tokens, "%s %q\n", tok, text)
		}
	}
}
