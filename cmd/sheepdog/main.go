package main

import (
	"context"
	"os"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/command"
)

func main() {
	os.Exit(run(os.Args))
}

func run(args []string) int {
	return command.Run(context.Background(), args, command.Options{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin})
}
