package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "write the outputs of TestGolden to testdata/golden")

// TestGolden runs the CLI on each file in testdata/in (written by testdata/gen.go)
// in each output format, and compares stdout and stderr with testdata/golden. When
// a change should change the output, check it with the melody-check skill, then
// run "go test ./cmd/piezotone -run Golden -update" and review the diff.
func TestGolden(t *testing.T) {
	inputs, err := filepath.Glob("testdata/in/*")
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no inputs: %v", err)
	}
	cases := map[string][]string{"opendisplay": nil, "rtttl": {"-format", "rtttl"}, "midi": {"-format", "midi"}}
	for _, in := range inputs {
		if filepath.Ext(in) == ".wav" {
			cases["drums"] = []string{"-drums"} // only once: the other audio files hold the same tune
		} else {
			delete(cases, "drums")
		}
		for name, args := range cases {
			t.Run(filepath.Base(in)+"/"+name, func(t *testing.T) {
				var out, errOut bytes.Buffer
				if err := run(append(args, in), &out, &errOut); err != nil {
					t.Fatal(err)
				}
				got := append(out.Bytes(), "--- stderr\n"+errOut.String()...)
				file := filepath.Join("testdata", "golden", filepath.Base(in)+"."+name)
				if *update {
					if err := os.WriteFile(file, got, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("output differs from %s\ngot:\n%q\nwant:\n%q", file, got, want)
				}
			})
		}
	}
}
