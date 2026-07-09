package main

import (
	"fmt"
	"io"
	"os"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/version"
)

func main() {
	if err := run(os.Stdout); err != nil {
		os.Exit(1)
	}
}

func run(w io.Writer) error {
	_, err := fmt.Fprintln(w, version.Version)
	return err
}
