package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// tmuxServer starts a private tmux server with one session of two windows, and
// returns its socket.
func tmuxServer(t *testing.T, name string) string {
	t.Helper()
	if _, err := exec.LookPath(tmuxPath()); err != nil {
		t.Skip("no tmux here")
	}
	dir, err := os.MkdirTemp("/tmp", "tmx") // a socket's path is at most 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "s")
	t.Cleanup(func() {
		exec.Command(tmuxPath(), "-S", socket, "kill-server").Run()
		os.RemoveAll(dir)
	})
	if out, err := exec.Command(tmuxPath(), "-S", socket, "-f", "/dev/null", "new-session", "-d", "-s", name, "cat", ";", "new-window", "cat").CombinedOutput(); err != nil {
		t.Fatalf("tmux: %v: %s", err, out)
	}
	return socket
}

func TestOpenTerminalInTmux(t *testing.T) {
	r := newAgentRig(t)
	mgr := NewSessionManager(stateTestConfig())
	t.Cleanup(mgr.Stop)
	mux := http.NewServeMux()
	registerAgentRoutes(mux, mgr)
	r.api = mux

	one, two := tmuxServer(t, "one"), tmuxServer(t, "two")
	for id, at := range map[string][2]string{"a": {"%0", one}, "b": {"%1", one}, "c": {"%0", two}} {
		if err := changeAgent(id, func(a *agentFile) bool {
			a.Reply, a.Pane, a.Socket = byTerminal, at[0], at[1]
			return true
		}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(id string) string {
		t.Helper()
		var a agentView
		if r.call("GET", "/api/agents/"+id, "", &a); !a.Terminal {
			t.Fatalf("%s has no terminal to open", id)
		}
		var got struct{ Tab string }
		if c := r.call("POST", "/api/agents/"+id+"/terminal", `{}`, &got); c != http.StatusOK || mgr.GetTab(got.Tab) == nil {
			t.Fatalf("open %s: %d, tab %q", id, c, got.Tab)
		}
		return got.Tab
	}
	shows := func(socket string) string {
		got, _ := tmuxSays(socket, "list-clients", "-F", "#{session_name} #{pane_id}")
		return got
	}
	gone := func(what, tab string) {
		t.Helper()
		for range 100 {
			if mgr.GetTab(tab) == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s: the tab is still there", what)
	}

	a := open("a")
	if got := shows(one); got != "one %0" {
		t.Fatalf("a's terminal shows %q", got)
	}
	if b := open("b"); b != a || shows(one) != "one %1" {
		t.Fatalf("b is in tab %s, a's is %s; it shows %q", b, a, shows(one))
	}
	c := open("c")
	if c == a || shows(two) != "two %0" || shows(one) != "one %1" {
		t.Fatalf("c's terminal shows %q, and b's %q", shows(two), shows(one))
	}

	mgr.DeleteTab(a)
	if panes, err := tmuxSays(one, "list-panes", "-a", "-F", "#{pane_id}"); err != nil || len(strings.Fields(panes)) != 2 || shows(one) != "" {
		t.Fatalf("closing the tab left the panes %q (%v) and the clients %q", panes, err, shows(one))
	}
	a = open("a")
	tmuxSays(one, "detach-client", "-s", "one")
	gone("detached", a)

	tab := mgr.GetTab(c)
	ended := tab.Layout.SessionID
	if _, _, err := mgr.SplitPane(c, ended, "h"); err != nil {
		t.Fatal(err)
	}
	tmuxSays(two, "kill-server")
	for range 100 {
		if mgr.tabOf(ended) == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if mgr.tabOf(ended) != nil || mgr.GetTab(c) == nil {
		t.Fatal("when tmux ended, its pane stayed or the pane beside it went too")
	}
	if code := r.call("POST", "/api/agents/c/terminal", `{}`, nil); code != http.StatusConflict {
		t.Fatalf("its terminal is gone: %d", code)
	}
	if code := r.call("POST", "/api/agents/nobody/terminal", `{}`, nil); code != http.StatusNotFound {
		t.Fatalf("no such agent: %d", code)
	}
}

// TestTmuxTabAfterARestart: one whose client came through a restart goes on and
// is used again; one whose client did not is not left behind.
func TestTmuxTabAfterARestart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	socket := tmuxServer(t, "one")
	before := NewSessionManager(stateTestConfig())
	defer before.Stop()
	tab, err := before.terminalTab("%0", socket)
	if err != nil {
		t.Fatal(err)
	}
	files := before.HandoffFiles()

	cold := NewSessionManager(stateTestConfig())
	cold.LoadState()
	cold.Adopt(nil)
	for range 100 {
		if cold.GetTab(tab.ID) == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if cold.GetTab(tab.ID) != nil {
		t.Error("a dead tmux tab was left behind")
	}

	after := NewSessionManager(stateTestConfig())
	after.LoadState()
	if n := after.Adopt(files); n != 1 {
		t.Fatalf("adopted %s", strconv.Itoa(n))
	}
	again, err := after.terminalTab("%1", socket)
	if err != nil || again.ID != tab.ID {
		t.Fatalf("after the restart it is in %v, was in %s: %v", again, tab.ID, err)
	}
}
