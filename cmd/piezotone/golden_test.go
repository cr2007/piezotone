package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "write the outputs of TestGolden to testdata/golden")

func TestGolden(t *testing.T) {
	inputs, err := filepath.Glob("testdata/in/*")
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no inputs: %v", err)
	}
	cases := map[string][]string{"opendisplay": nil, "rtttl": {"-format", "rtttl"}, "midi": {"-format", "midi"}}
	for _, in := range inputs {
		if isWAV := filepath.Ext(in) == ".wav"; isWAV {
			cases["drums"] = []string{"-drums"}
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
