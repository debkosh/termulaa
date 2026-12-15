package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTypeIntoPane(t *testing.T) {
	var gotPane, gotText string
	fail := false
	old := typeInto
	typeInto = func(pane, text string) error {
		if fail {
			return errors.New("no pane")
		}
		gotPane, gotText = pane, text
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
	if gotPane != "%12" || gotText != "yes, but ask ux first" {
		t.Fatalf("typed %q into %q", gotText, gotPane)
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
