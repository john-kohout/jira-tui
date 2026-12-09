package app

import (
	"strings"
	"testing"
)

func TestRootCommandExposesStandup(t *testing.T) {
	root := NewRootCommand()
	cmd, args, err := root.Find([]string{"standup"})
	if err != nil {
		t.Fatalf("Find(standup) error = %v", err)
	}
	if cmd.Name() != "standup" || len(args) != 0 {
		t.Fatalf("found %q with args %v", cmd.Name(), args)
	}
	if !strings.Contains(cmd.Short, "standup") {
		t.Fatalf("standup help = %q", cmd.Short)
	}
	if err := cmd.Args(cmd, []string{"extra"}); err == nil {
		t.Fatal("standup should reject positional arguments")
	}
}
