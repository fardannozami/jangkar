package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

const usage = `Usage: jangkar <command> [flags]

  parse -reg "KM 65 Tahun 2009" <file.txt>  print provisions as JSON lines
  migrate                                   create or update the database schema
  ingest -manifest corpus/manifest.json     load regulations into the database
  serve                                     start the web UI and HTTP API
  ask "<question>"                          answer one question as JSON
  eval -golden eval/golden.jsonl            measure retrieval and answers
  dataset -manifest <file> -val "<reg>,..." -out <dir>
                                            generate the fine-tuning dataset
  telegram                                  run the Telegram bot
  healthcheck                               exit 0 when the local server is up

Run "jangkar <command> -h" for flags. Settings come from the environment, see
.env.example.`

var commands = map[string]func(ctx context.Context, args []string) error{
	"parse":       runParse,
	"migrate":     runMigrate,
	"ingest":      runIngest,
	"serve":       runServe,
	"ask":         runAsk,
	"eval":        runEval,
	"dataset":     runDataset,
	"telegram":    runTelegram,
	"healthcheck": runHealthcheck,
}

var errUsage = errors.New("invalid arguments, see -h")

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	run, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		slog.Error(os.Args[1]+" failed", "err", err)
		os.Exit(1)
	}
}
