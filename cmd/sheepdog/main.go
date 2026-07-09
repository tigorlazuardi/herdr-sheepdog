package main

import (
	"fmt"
	"os"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/version"
)

func main() {
	fmt.Fprintln(os.Stdout, version.Version)
}
