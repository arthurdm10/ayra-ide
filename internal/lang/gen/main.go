// Command gen generates internal/lang/isa_table_gen.go offline from pinned
// BSD-3-Clause x86.csv/x86.v0.2.csv and Apache-2.0 Intel XED datafiles.
// It is the only package in ayra-ide that imports the x86csv and xeddata
// packages of golang.org/x/arch.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	dataDir := flag.String("data", "./gen/data", "directory containing x86.csv, x86.v0.2.csv, and xed/")
	outFile := flag.String("out", "isa_table_gen.go", "output Go source file path")
	importXED := flag.String("import-xed", "", "optional Intel XED checkout root to refresh data/xed/ before generating")
	flag.Parse()

	if *importXED != "" {
		if err := ImportXED(*importXED, filepath.Join(*dataDir, "xed")); err != nil {
			fmt.Fprintf(os.Stderr, "import-xed: %v\n", err)
			os.Exit(1)
		}
		if flag.Lookup("out").Value.String() == "isa_table_gen.go" && *dataDir == "./gen/data" {
			return
		}
	}

	src, err := Generate(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "generate: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outFile, src, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write %s: %v\n", *outFile, err)
		os.Exit(1)
	}
}
