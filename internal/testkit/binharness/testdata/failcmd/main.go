package main

import (
	"fmt"
	"os"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "sleep" {
		time.Sleep(5 * time.Second)
		return
	}

	fmt.Fprintln(os.Stderr, "failing on purpose")
	os.Exit(7)
}
