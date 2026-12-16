package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"filippo.io/age"
)

// relay is a server a machine is paired with, and the phones behind it.
type relay struct {
	url    string
	phones []notifyConfig
	mu     sync.Mutex
	got    map[string][]string
}

func (r *relay) sent(path string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got[path])
}

func newRelay(t *testing.T) *relay {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KEYKOSH_ROOT", "")
	t.Setenv("TMUX_PANE", "")
	r := &relay{got: map[string][]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/rc/api/notify" {
			if req.Header.Get("Authorization") != "Bearer v1.a.b" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"phones": r.phones})
			return
		}
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.got[req.URL.Path] = append(r.got[req.URL.Path], string(b))
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	if err := saveRCState(rcState{Server: srv.URL, Token: "v1.a.b", Label: "laptop"}); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *relay) phone(path string) *age.X25519Identity {
	id, _ := age.GenerateX25519Identity()
	r.phones = append(r.phones, notifyConfig{Endpoint: r.url + path, Recipient: id.Recipient().String()})
	return id
}

func TestNotifyFindsThePhones(t *testing.T) {
	r := newRelay(t)
	var out, errb bytes.Buffer
	if code := runClient([]string{"notify", "info", "done"}, &out, &errb); code != exitTransport || !strings.Contains(errb.String(), "no phone has notifications on") {
		t.Fatalf("no phones: exit %d, %s", code, errb.String())
	}
	one, two := r.phone("/one"), r.phone("/two")
	t.Setenv(sessionEnv, "abc123")
	if code := runClient([]string{"notify", "info", "done"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	for path, id := range map[string]*age.X25519Identity{"/one": one, "/two": two} {
		if len(r.got[path]) != 1 {
			t.Fatalf("%s got %d messages", path, len(r.got[path]))
		}
		if m := open(t, id, r.got[path][0]); m.Title != "done" || m.Machine != "laptop" || m.Pane != "abc123" {
			t.Errorf("%s: %+v", path, m)
		}
	}

	// A phone set up here by hand is the only one, as it was before.
	mine, _ := age.GenerateX25519Identity()
	env := fmt.Sprintf("NOTIFY_ENDPOINT=%s/mine\nNOTIFY_RECIPIENT=%s\n", r.url, mine.Recipient())
	if err := os.WriteFile(notifyEnvPath(), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runClient([]string{"notify", "info", "again"}, &out, &errb); code != 0 || len(r.got["/mine"]) != 1 || len(r.got["/one"]) != 1 {
		t.Fatalf("exit %d, %v", code, r.got)
	}
}

func TestStopMessage(t *testing.T) {
	for _, c := range []struct{ reply, level, title string }{
		{"All 42 tests pass. I pushed the branch.", "info", "All 42 tests pass."},
		{"I fixed `a?b`.\n\n**Shall I push it?**\n\nIt is ready.", "decision", "Shall I push it?"},
		{"## Done\n\n```sh\nwhat?\n```\nSee https://x.test/?q=1", "info", "Done"},
		{"Version 0.9.1 is out. Merge now, or wait?", "decision", "Merge now, or wait?"},
		{"- Updated main.go and the docs", "info", "Updated main.go and the docs"},
		{"", "info", ""},
	} {
		if m := stopMessage(c.reply); m.Level != c.level || m.Title != c.title {
			t.Errorf("%q: %s %q, want %s %q", c.reply, m.Level, m.Title, c.level, c.title)
		}
	}
	if m := stopMessage("Should " + strings.Repeat("we go on ", 50) + "?"); len([]rune(m.Title)) > notifyTitleMax || !strings.HasSuffix(m.Title, "…") {
		t.Errorf("long title: %q", m.Title)
	}
}

func TestHookTellsThePhoneUnlessAnsweredHere(t *testing.T) {
	r := newRelay(t)
	id := r.phone("/phone")
	t.Setenv("CLAUDE_PROJECT_DIR", "/src/shop")
	t.Setenv(sessionEnv, "abc123")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s-1")
	var started waiting
	old := startWaiter
	startWaiter = func(w waiting) error { started = w; return nil }
	t.Cleanup(func() { startWaiter = old })

	transcript := filepath.Join(t.TempDir(), "s.jsonl")
	write := func(line string) {
		f, _ := os.OpenFile(transcript, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		defer f.Close()
		fmt.Fprintln(f, line)
	}
	var errb bytes.Buffer
	hook := func(event, rest string) {
		t.Helper()
		started = waiting{}
		in := fmt.Sprintf(`{"hook_event_name":%q,"session_id":"s-1","transcript_path":%q%s}`, event, transcript, rest)
		if code := runNotifyHook(strings.NewReader(in), &errb); code != 0 {
			t.Fatalf("%s: exit %d: %s", event, code, errb.String())
		}
	}
	wait := func(w waiting) {
		t.Helper()
		if code := runNotifyWait("s-1", w.Waiter, 0, &errb); code != 0 {
			t.Fatalf("wait: exit %d: %s", code, errb.String())
		}
	}
	sent := func() int { return len(r.got["/phone"]) }
	write(`{"type":"user"}`)

	// Nobody answers: the phone is told, and the next prompt takes it back.
	hook("Stop", `,"last_assistant_message":"Done. Shall I push it?"`)
	write(`{"type":"system"}`)
	wait(started)
	if sent() != 1 {
		t.Fatalf("sent %d", sent())
	}
	if m := open(t, id, r.got["/phone"][0]); m.Level != "decision" || m.Title != "Shall I push it?" || m.From != "shop" || m.Key != "s-1" || m.Pane != "abc123" || m.Body != "Done. Shall I push it?" {
		t.Errorf("message: %+v", m)
	}
	if a, _ := findAgent("s-1"); a.State != needsYou || a.Reply != byTerminal || a.Last != "Shall I push it?" {
		t.Errorf("listed: %+v", a)
	}
	hook("UserPromptSubmit", `,"session_title":"The basket"`)
	if sent() != 2 || open(t, id, r.got["/phone"][1]).Cancel != "s-1" {
		t.Fatalf("not taken back: %d", sent())
	}
	if a, _ := findAgent("s-1"); a.State != finished || a.Name != "The basket" || defaultFrom("") != "The basket" {
		t.Errorf("taken back: %+v", a)
	}

	// Answered, ended or stopped again before its time: nothing.
	hook("Stop", `,"last_assistant_message":"Done."`)
	first := started
	hook("UserPromptSubmit", "")
	wait(first)
	hook("Stop", `,"last_assistant_message":"Done."`)
	first = started
	hook("Stop", `,"last_assistant_message":"Done again."`)
	wait(first)
	hook("SessionEnd", "")
	wait(started)
	// A permission given here shows only in the transcript.
	hook("Notification", `,"message":"Claude needs your permission to use Bash"`)
	write(`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`)
	wait(started)
	// Nobody gives it: there is no answer to type.
	hook("Notification", `,"message":"Claude needs your permission to use Bash"`)
	wait(started)
	if m := open(t, id, r.got["/phone"][2]); m.Pane != "" || m.replyBy() != byNone || m.From != "The basket" {
		t.Errorf("a permission: %+v", m)
	}
	hook("SessionEnd", "")
	// A question that waits stands, whatever its session does meanwhile.
	if err := changeAgent("s-1", func(a *agentFile) bool {
		a.Reply, a.State, a.Question, a.Waiter = byWait, needsYou, "q", os.Getpid()
		return true
	}); err != nil {
		t.Fatal(err)
	}
	hook("Stop", `,"last_assistant_message":"I asked. What is next?"`)
	wait(started)
	hook("UserPromptSubmit", "")
	if a, _ := findAgent("s-1"); !a.waits() {
		t.Errorf("the question fell: %+v", a)
	}
	// It will go on by itself.
	hook("Stop", `,"last_assistant_message":"Tests are running.","background_tasks":[{}]`)
	if started.Waiter != "" {
		t.Error("told of a session that is still at work")
	}
	if sent() != 4 {
		t.Fatalf("sent %d, want nothing more", sent())
	}
}

func TestHooksLeaveTheRestOfTheSettings(t *testing.T) {
	const mine = `{
  "model": "opus",
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "a && b > c"
          }
        ]
      }
    ]
  },
  "permissions": {
    "deny": [
      "Read(.env)"
    ]
  },
  "apple": 1
}
`
	const command = "'/opt/termulaa'"
	on, err := withHooks([]byte(mine), command)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Command string }
		}
		Permissions struct{ Allow, Deny []string }
	}
	if err := json.Unmarshal(on, &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Hooks) != 4 || len(s.Hooks["Stop"]) != 2 || s.Hooks["Stop"][1].Hooks[0].Command != command+" notify hook" || s.Hooks["Notification"][0].Matcher == "" ||
		len(s.Permissions.Allow) != 1 || len(s.Permissions.Deny) != 1 {
		t.Fatalf("settings:\n%s", on)
	}
	if again, _ := withHooks(on, command); string(again) != string(on) {
		t.Errorf("a second install changed them:\n%s", again)
	}
	if off, _ := withHooks(on, ""); string(off) != mine {
		t.Errorf("uninstall left:\n%s", off)
	}
	if fresh, err := withHooks(nil, command); err != nil || !strings.Contains(string(fresh), command) {
		t.Errorf("no settings yet: %v\n%s", err, fresh)
	}
	if _, err := withHooks([]byte(`{"hooks": // mine`), command); err == nil {
		t.Error("settings it cannot read were rewritten")
	}
}

func TestInstallAsksFirst(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out, errb bytes.Buffer
	if code := runNotifyInstall(nil, strings.NewReader("y\n"), &out, &errb); code == 0 {
		t.Fatal("installed without Claude Code")
	}
	if err := os.Mkdir(filepath.Dir(claudeSettingsPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	installed := func() bool { had, _ := hooksInstalled(); return had }
	if runNotifyInstall(nil, strings.NewReader("\n"), &out, &errb); installed() {
		t.Fatal("installed without a yes")
	}
	if code := runNotifyInstall(nil, strings.NewReader("y\n"), &out, &errb); code != 0 || !installed() {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if code := runNotifyUninstall(&out, &errb); code != 0 || installed() {
		t.Fatalf("uninstall: exit %d: %s", code, errb.String())
	}
}

// TestHooksOf017: they run on computers until install is run again, and must end
// at once and quietly; asyncRewake woke the session for anything else.
func TestHooksOf017(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := os.Mkdir(filepath.Dir(claudeSettingsPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	const older = `{"hooks":{
		"Stop":[{"hooks":[{"type":"command","command":"/opt/termulaa notify hook","timeout":20}]},
			{"hooks":[{"type":"command","command":"/opt/termulaa notify listen","timeout":86400,"asyncRewake":true}]}],
		"PermissionRequest":[{"hooks":[{"type":"command","command":"/opt/termulaa notify hook","timeout":86400}]},
			{"hooks":[{"type":"command","command":"mine"}]}]}}`
	if err := os.WriteFile(claudeSettingsPath(), []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := runNotify([]string{"listen"}, &out, &errb); code != 0 || out.Len()+errb.Len() > 0 {
		t.Fatalf("listen: exit %d: %s%s", code, &out, &errb)
	}
	in := `{"hook_event_name":"PermissionRequest","session_id":"s-1","tool_name":"Bash"}`
	if code := runNotifyHook(strings.NewReader(in), &errb); code != 0 || errb.Len() > 0 {
		t.Fatalf("permission: exit %d: %s", code, &errb)
	}
	if _, ok := loadAgent(agentPath("s-1")); ok {
		t.Fatal("a permission was listed at once")
	}

	if had, current := hooksInstalled(); !had || current {
		t.Fatalf("older hooks: installed %v, current %v", had, current)
	}
	if code := runNotifyInstall(nil, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "up to date") {
		t.Fatalf("exit %d: %s%s", code, &out, &errb)
	}
	data, _ := os.ReadFile(claudeSettingsPath())
	if _, current := hooksInstalled(); !current || strings.Contains(string(data), "/opt/termulaa") || !strings.Contains(string(data), `"mine"`) {
		t.Fatalf("after install:\n%s", data)
	}
	if err := os.WriteFile(claudeSettingsPath(), []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	runNotifyUninstall(&out, &errb)
	if data, _ = os.ReadFile(claudeSettingsPath()); strings.Contains(string(data), "termulaa") || !strings.Contains(string(data), `"mine"`) {
		t.Fatalf("after uninstall:\n%s", data)
	}
}
