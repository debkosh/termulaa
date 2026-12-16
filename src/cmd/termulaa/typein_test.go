package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTypeIntoPane(t *testing.T) {
	var gotSocket, gotPane, gotText string
	fail := false
	old := typeInto
	typeInto = func(socket, pane, text string) error {
		if fail {
			return errors.New("no pane")
		}
		gotSocket, gotPane, gotText = socket, pane, text
		return nil
	}
	t.Cleanup(func() { typeInto = old })

	post := func(body string) int {
		rec := httptest.NewRecorder()
		handleType(rec, httptest.NewRequest(http.MethodPost, "/api/type", strings.NewReader(body)), nil)
		return rec.Code
	}
	if c := post(`{"pane":"%12","text":"yes,\n  but ask ux first"}`); c != http.StatusNoContent {
		t.Fatalf("typed: %d", c)
	}
	if gotSocket != defaultSocket() || gotPane != "%12" || gotText != "yes, but ask ux first" {
		t.Fatalf("typed %q into %q of %q", gotText, gotPane, gotSocket)
	}
	for _, body := range []string{`{"pane":"1 2","text":"x"}`, `{"pane":"%1; rm","text":"x"}`, `{"pane":"%1","text":"  "}`, `nope`} {
		if c := post(body); c != http.StatusBadRequest {
			t.Errorf("%s: %d", body, c)
		}
	}
	if c := post(`{"pane":"%1","text":"` + strings.Repeat("a", typeTextMax+1) + `"}`); c != http.StatusRequestEntityTooLarge {
		t.Errorf("too long: %d", c)
	}
	fail = true
	if c := post(`{"pane":"%1","text":"x"}`); c != http.StatusNotFound {
		t.Errorf("gone pane: %d", c)
	}
}

// TestAnswerReachesItsOwnTab: a program in a termulaa tab names its session,
// and an answer sent there is typed and entered.
func TestAnswerReachesItsOwnTab(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-1/default,1,0")
	t.Setenv("TMUX_PANE", "%7")
	dir := t.TempDir()
	out := filepath.Join(dir, "answer")
	id := generateID()
	s, err := NewCommandSession(id, resolveShell(""), `echo "$TERMULAA_SESSION[$TMUX_PANE]" > `+out+`.env; IFS= read -r line; printf %s "$line" > `+out, dir, 80, 24, filepath.Join(dir, "hist"), 0, defaultScrollbackBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Kill)
	mgr := &SessionManager{sessions: map[string]*Session{id: s}}
	waitFor := func(path string) string {
		for range 100 {
			if b, _ := os.ReadFile(path); len(b) > 0 {
				return strings.TrimSpace(string(b))
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s was not written", path)
		return ""
	}
	if got := waitFor(out + ".env"); got != id+"[]" {
		t.Fatalf("the session sees %q, want %q", got, id+"[]")
	}
	post := func() int {
		rec := httptest.NewRecorder()
		handleType(rec, httptest.NewRequest(http.MethodPost, "/api/type", strings.NewReader(`{"pane":"`+id+`","text":"yes, push it"}`)), mgr)
		return rec.Code
	}
	if c := post(); c != http.StatusNoContent {
		t.Fatalf("typed: %d", c)
	}
	if got := waitFor(out); got != "yes, push it" {
		t.Fatalf("the program read %q", got)
	}
	<-s.Done()
	if c := post(); c != http.StatusNotFound {
		t.Fatalf("an ended session: %d", c)
	}
}

// TestReplyFindsItsTmuxServer: two tmux servers both have a pane %0, and a reply
// to the agent in one is never typed into the other.
func TestReplyFindsItsTmuxServer(t *testing.T) {
	if _, err := exec.LookPath(tmuxPath()); err != nil {
		t.Skip("no tmux here")
	}
	r := newAgentRig(t)
	dir, err := os.MkdirTemp("/tmp", "tmx") // a socket's path is at most 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	screen := func(server string) string {
		out, _ := exec.Command(tmuxPath(), "-S", filepath.Join(dir, server), "capture-pane", "-p", "-t", "%0").Output()
		return string(out)
	}
	for _, server := range []string{"a", "b"} {
		socket := filepath.Join(dir, server)
		if out, err := exec.Command(tmuxPath(), "-S", socket, "-f", "/dev/null", "new-session", "-d", "cat").CombinedOutput(); err != nil {
			t.Fatalf("tmux: %v: %s", err, out)
		}
		t.Cleanup(func() { exec.Command(tmuxPath(), "-S", socket, "kill-server").Run() })
		t.Setenv("TMUX", socket+",1,0")
		t.Setenv("TMUX_PANE", "%0")
		if code := runNotify([]string{"decision", "Go on?", "-key", server}, io.Discard, io.Discard); code == exitUsage {
			t.Fatal("notify was not understood")
		}
	}

	for server, other := range map[string]string{"a": "b", "b": "a"} {
		var a agentView
		if r.call("GET", "/api/agents/"+server, "", &a); !a.CanReply || a.Pane != "" {
			t.Fatalf("%s: can_reply %v, pane %q; its pane is not on the default server", server, a.CanReply, a.Pane)
		}
		if c := r.call("POST", "/api/agents/"+server+"/reply", `{"text":"words for `+server+`"}`, nil); c != http.StatusNoContent {
			t.Fatalf("reply to %s: %d", server, c)
		}
		for range 100 {
			if strings.Contains(screen(server), "words for "+server) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !strings.Contains(screen(server), "words for "+server) || strings.Contains(screen(other), "words for "+server) {
			t.Fatalf("the reply to %s went astray:\n%s: %s\n%s: %s", server, server, screen(server), other, screen(other))
		}
	}

	if got := plainPane("%0", filepath.Join(dir, "a")); got != "" {
		t.Errorf("a notification from another tmux server gave the pane %q", got)
	}
	if got := plainPane("abc123", ""); got != "abc123" {
		t.Errorf("a termulaa session is %q", got)
	}
}
