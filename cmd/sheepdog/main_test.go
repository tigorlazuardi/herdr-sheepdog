package main

import "testing"

func TestRunVersion(t *testing.T) {
	if exit := run([]string{"sheepdog", "version"}); exit != 0 {
		t.Fatalf("run version exit = %d, want 0", exit)
	}
}
