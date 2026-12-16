package main

import (
	"os"
	"testing"
)

// TestMain keeps every test away from this machine's own ~/.termulaa and
// ~/.claude, and from the session the tests may be run in.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "termulaa-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	for _, k := range []string{"KEYKOSH_ROOT", "TMUX_PANE", sessionEnv, "CLAUDE_PID", "CLAUDE_CODE_SESSION_ID"} {
		os.Unsetenv(k)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
