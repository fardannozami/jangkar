package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/fardannozami/jangkar/internal/config"
	httpx "github.com/fardannozami/jangkar/internal/infra/http"
	"github.com/fardannozami/jangkar/internal/parser"
)

const usage = `Usage:
  jangkar parse -reg "KM 65 Tahun 2009" <file.txt>   print provisions as JSON lines
  jangkar serve                                     start the HTTP API`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "parse":
		err = runParse(os.Args[2:])
	case "serve":
		err = runServe()
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func runParse(args []string) error {
	fs := flag.NewFlagSet("parse", flag.ExitOnError)
	reg := fs.String("reg", "", `regulation name, e.g. "KM 65 Tahun 2009"`)
	fs.Parse(args)
	if fs.NArg() != 1 || *reg == "" {
		return errors.New(usage)
	}

	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()

	provisions, err := parser.Parse(f, *reg)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	for _, p := range provisions {
		if err := enc.Encode(p); err != nil {
			return err
		}
	}
	return nil
}

func runServe() error {
	cfg := config.Load()
	log.Printf("jangkar listening on %s", cfg.HTTPAddr)
	return http.ListenAndServe(cfg.HTTPAddr, httpx.NewHandler())
}
