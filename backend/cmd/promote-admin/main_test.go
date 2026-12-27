package main

import "testing"

func TestRunRequiresOneUsername(t *testing.T) {
	for _, args := range [][]string{nil, {""}, {"   "}, {"alice", "bob"}} {
		if err := run(args); err == nil {
			t.Fatalf("expected usage error for args %q", args)
		}
	}
}
