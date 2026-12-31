package main

import (
	"bytes"
	"flag"
	"io"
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
	compare := func(t *testing.T, name string, got []byte) {
		file := filepath.Join("testdata", "golden", name)
		if *update {
			if err := os.WriteFile(file, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if want, err := os.ReadFile(file); err != nil || !bytes.Equal(got, want) {
			t.Errorf("output differs from %s (%v)\ngot:\n%q\nwant:\n%q", file, err, got, want)
		}
	}
	var help bytes.Buffer
	cli([]string{"-h"}, io.Discard, &help)
	compare(t, "help", help.Bytes())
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
				compare(t, filepath.Base(in)+"."+name, append(out.Bytes(), "--- stderr\n"+errOut.String()...))
			})
		}
	}
}
