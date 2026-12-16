package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// agentRig is a Claude Code session without a terminal, and the API beside it.
type agentRig struct {
	t          *testing.T
	transcript string
	api        http.Handler
}

func newAgentRig(t *testing.T) *agentRig {
	t.Helper()
	for k, v := range map[string]string{
		"HOME": t.TempDir(), "KEYKOSH_ROOT": "", "TMUX_PANE": "", sessionEnv: "",
		"CLAUDECODE": "1", "CLAUDE_PROJECT_DIR": "/src/shop", "CLAUDE_PID": fmt.Sprint(os.Getpid()),
		"CLAUDE_CODE_SESSION_ATTENDED": "1", "CLAUDE_CODE_ENTRYPOINT": "claude-desktop", "CLAUDE_CODE_SESSION_ID": "",
	} {
		t.Setenv(k, v)
	}
	old := startWaiter
	startWaiter = func(waiting) error { return nil }
	t.Cleanup(func() { startWaiter = old })
	mux := http.NewServeMux()
	registerAgentRoutes(mux, &SessionManager{sessions: map[string]*Session{}})
	r := &agentRig{t: t, transcript: filepath.Join(t.TempDir(), "s.jsonl"), api: mux}
	r.write(`{"type":"user","message":{"content":"go"}}`)
	return r
}

func (r *agentRig) write(line string) {
	f, err := os.OpenFile(r.transcript, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

func (r *agentRig) input(event, rest string) io.Reader {
	return strings.NewReader(fmt.Sprintf(`{"hook_event_name":%q,"session_id":"s-1","cwd":"/src/shop","transcript_path":%q%s}`, event, r.transcript, rest))
}

func (r *agentRig) hook(event, rest string) string {
	r.t.Helper()
	var out, errb bytes.Buffer
	if code := runNotifyHook(r.input(event, rest), &out, &errb); code != 0 || errb.Len() > 0 {
		r.t.Fatalf("%s: exit %d: %s", event, code, errb.String())
	}
	return out.String()
}

// ask opens a permission dialog, whose hook answers on the channel.
func (r *agentRig) ask(command string) <-chan string {
	r.t.Helper()
	done := make(chan string, 1)
	go func() {
		done <- r.hook("PermissionRequest", `,"tool_name":"Bash","tool_input":{"command":"`+command+`","description":"Add a column"}`)
	}()
	r.until("an ask", func(a agentView) bool { return a.Ask != nil })
	return done
}

// listen is the background Stop hook: its exit code and what it says.
func (r *agentRig) listen() <-chan string {
	r.t.Helper()
	done := make(chan string, 1)
	go func() {
		var errb bytes.Buffer
		code := runNotifyListen(r.input("Stop", ""), &errb)
		done <- fmt.Sprint(code, " ", errb.String())
	}()
	return done
}

func (r *agentRig) call(method, path, body string, out any) int {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.api.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			r.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
	}
	return rec.Code
}

func (r *agentRig) agent() (a agentView) {
	r.t.Helper()
	r.call("GET", "/api/agents/s-1", "", &a)
	return a
}

func (r *agentRig) until(what string, ok func(a agentView) bool) {
	r.t.Helper()
	for range 200 {
		var list struct{ Agents []agentView }
		r.call("GET", "/api/agents", "", &list)
		if len(list.Agents) == 1 && ok(list.Agents[0]) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.t.Fatalf("no %s: %+v", what, r.agent())
}

func (r *agentRig) want(c <-chan string, want string) {
	r.t.Helper()
	select {
	case got := <-c:
		if want == "" && got != "" || !strings.Contains(got, want) {
			r.t.Fatalf("the hook said %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		r.t.Fatalf("the hook still waits; want %q", want)
	}
}

func TestAgentsFollowTheirSession(t *testing.T) {
	r := newAgentRig(t)
	r.hook("UserPromptSubmit", `,"prompt":"Fix the search\nand the tests"`)
	if a := r.agent(); a.State != working || a.Name != "shop" || a.Agent != "Claude Code" || a.Last != "Fix the search" ||
		a.Messages[0].Who != "you" || a.Messages[0].Body != "Fix the search\nand the tests" || a.CanReply {
		t.Fatalf("working: %+v", a)
	}
	r.hook("Stop", `,"last_assistant_message":"Tests are running.","background_tasks":[{}]`)
	if a := r.agent(); a.State != working {
		t.Fatalf("with background work: %+v", a)
	}
	r.hook("UserPromptSubmit", `,"prompt":"<task-notification>\ndone"`)
	if a := r.agent(); len(a.Messages) != 2 {
		t.Fatalf("Claude Code's own prompt is shown as yours: %+v", a.Messages)
	}
	r.hook("Stop", `,"last_assistant_message":"All pass. Shall I push?"`)
	if a := r.agent(); a.State != needsYou || a.Last != "Shall I push?" || a.Level != "decision" {
		t.Fatalf("asking: %+v", a)
	}
	r.hook("UserPromptSubmit", `,"prompt":"yes"`)
	r.hook("Stop", ",\"last_assistant_message\":\"I ran `make push`. It worked.\"")
	if a := r.agent(); a.State != finished || a.Last != "I ran make push." {
		t.Fatalf("finished: %+v", a)
	}
	// Stopped with Escape, which no hook tells.
	r.hook("UserPromptSubmit", `,"prompt":"and now"`)
	r.write(`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`)
	if a := r.agent(); a.State != finished {
		t.Fatalf("interrupted: %+v", a)
	}
	for i := range agentMessagesMax {
		r.hook("UserPromptSubmit", fmt.Sprintf(`,"prompt":"again %d"`, i))
	}
	if n := len(r.agent().Messages); n != agentMessagesMax {
		t.Fatalf("%d messages kept", n)
	}
	r.hook("SessionEnd", "")
	if c := r.call("GET", "/api/agents/s-1", "", nil); c != http.StatusNotFound {
		t.Fatalf("ended: %d", c)
	}
}

func TestPermissionIsAnsweredFromHere(t *testing.T) {
	r := newAgentRig(t)
	answer := func(allow bool) int {
		return r.call("POST", "/api/agents/s-1/answer", fmt.Sprintf(`{"ask":%q,"allow":%v}`, r.agent().Ask.ID, allow), nil)
	}
	done := r.ask("npm run migrate")
	a := r.agent()
	if a.State != needsYou || a.Ask.Title != "Wants to run a command: Add a column" || a.Ask.Detail != "npm run migrate" || !a.CanReply {
		t.Fatalf("asking: %+v", a)
	}
	// Claude Code's own reminder of the same dialog is not another message.
	r.hook("Notification", `,"message":"Claude needs your permission"`)
	if got := r.agent(); got.Ask == nil || len(got.Messages) != 1 {
		t.Fatalf("after its reminder: %+v", got)
	}
	if c := r.call("POST", "/api/agents/s-1/answer", `{"ask":"another","allow":true}`, nil); c != http.StatusConflict {
		t.Fatalf("another ask: %d", c)
	}
	if c := answer(true); c != http.StatusNoContent {
		t.Fatalf("allow: %d", c)
	}
	if c := r.call("POST", "/api/agents/s-1/answer", `{"ask":"`+a.Ask.ID+`","allow":false}`, nil); c != http.StatusConflict {
		t.Fatalf("a second answer: %d", c)
	}
	r.want(done, `"behavior":"allow"`)
	if a := r.agent(); a.State != working || a.Ask != nil || a.Last != "Allowed" {
		t.Fatalf("allowed: %+v", a)
	}

	done = r.ask("rm -r build")
	answer(false)
	r.want(done, `"behavior":"deny"`)

	// Words instead of a yes or no: not allowed, and why.
	done = r.ask("rm -r dist")
	if c := r.call("POST", "/api/agents/s-1/reply", `{"text":"Keep dist.\nUse tmp."}`, nil); c != http.StatusNoContent {
		t.Fatalf("reply: %d", c)
	}
	r.want(done, `Keep dist.\nUse tmp.`)
}

func TestPermissionAnsweredAtTheComputer(t *testing.T) {
	r := newAgentRig(t)
	use := func(id, command string) {
		r.write(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"description":"Add a column","command":"` + command + `"}}]}}`)
	}
	result := func(id string) {
		r.write(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `"}]}}`)
	}
	use("old", "make")
	result("old")
	use("other", "ls")
	use("this", "make")
	done := r.ask("make")
	result("other") // another tool of the same turn
	time.Sleep(3 * answerPoll)
	if r.agent().Ask == nil {
		t.Fatal("another tool's result ended the ask")
	}
	result("this")
	r.want(done, "")
	if a := r.agent(); a.State != working || a.Ask != nil {
		t.Fatalf("answered there: %+v", a)
	}

	// Out of time: the dialog stands, and only the computer can answer it.
	use("late", "make all")
	done = r.ask("make all")
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	r.want(done, "")
	if a := r.agent(); a.State != needsYou || a.Ask != nil || a.CanReply {
		t.Fatalf("out of time: %+v", a)
	}
	if c := r.call("POST", "/api/agents/s-1/reply", `{"text":"yes"}`, nil); c != http.StatusConflict {
		t.Fatalf("a reply to nobody: %d", c)
	}
	result("late")
	if a := r.agent(); a.State != working {
		t.Fatalf("answered there later: %+v", a)
	}
}

// TestNobodyIsKeptWaiting: where waiting would hold up a script, or hide a
// dialog, the hook only tells.
func TestNobodyIsKeptWaiting(t *testing.T) {
	const bash = `,"tool_name":"Bash","tool_input":{"command":"make"}`
	for name, c := range map[string]struct {
		rest string
		env  [2]string
	}{
		"claude -p":    {bash, [2]string{"CLAUDE_CODE_SESSION_ATTENDED", "0"}},
		"an SDK":       {bash, [2]string{"CLAUDE_CODE_ENTRYPOINT", "sdk-ts"}},
		"a subagent":   {bash + `,"agent_id":"a1"`, [2]string{"CLAUDECODE", "1"}},
		"a choice":     {`,"tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Dark or light?","options":[{"label":"Dark"}]}]}`, [2]string{"CLAUDECODE", "1"}},
		"old versions": {bash, [2]string{"CLAUDE_CODE_SESSION_ATTENDED", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAgentRig(t)
			t.Setenv(c.env[0], c.env[1])
			if out := r.hook("PermissionRequest", c.rest); out != "" {
				t.Errorf("decided %s", out)
			}
			if a := r.agent(); a.State != needsYou || a.Ask != nil || a.CanReply {
				t.Errorf("%+v", a)
			}
		})
	}
}

func TestReplyWakesASessionWithoutATerminal(t *testing.T) {
	r := newAgentRig(t)
	if err := os.MkdirAll(filepath.Dir(claudeSettingsPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	reply := func(text string) int { return r.call("POST", "/api/agents/s-1/reply", `{"text":"`+text+`"}`, nil) }
	canReply := func(a agentView) bool { return a.CanReply }

	// The hooks of an older termulaa never hand anything over.
	r.hook("UserPromptSubmit", `,"prompt":"go"`)
	if c := reply("lost"); c != http.StatusConflict {
		t.Fatalf("reply with no hook to hand it over: %d", c)
	}
	if err := setHooks(true); err != nil {
		t.Fatal(err)
	}

	// Once it stopped, a reply goes at once; the wake-up is a prompt too.
	r.hook("Stop", `,"last_assistant_message":"Done."`)
	done := r.listen()
	r.until("way to reply", canReply)
	if c := reply("now the docs"); c != http.StatusNoContent {
		t.Fatalf("reply: %d", c)
	}
	r.want(done, "now the docs")
	if a := r.agent(); a.State != working || a.Last != "now the docs" || !a.CanReply {
		t.Fatalf("replied: %+v", a)
	}

	// While it works replies are kept, through the wake-up and a prompt at the
	// computer, and go together at the next stop.
	reply("one")
	r.hook("UserPromptSubmit", `,"prompt":"<task-notification>"`)
	reply("two")
	r.hook("UserPromptSubmit", `,"prompt":"typed there"`)
	if c := reply("three"); c != http.StatusNoContent {
		t.Fatalf("reply while it works: %d", c)
	}
	r.hook("Stop", `,"last_assistant_message":"Done."`)
	r.want(r.listen(), "one\n\ntwo\n\nthree\n")
	r.hook("UserPromptSubmit", `,"prompt":"<task-notification>"`)

	// Not into a dialog only the computer can answer.
	r.hook("Notification", `,"message":"Pick one"`)
	if c := reply("yes"); c != http.StatusConflict || r.agent().CanReply {
		t.Fatalf("reply to a dialog: %d", c)
	}

	// A prompt at the computer ends the wait, with nothing handed over.
	r.hook("Stop", `,"last_assistant_message":"Done."`)
	done = r.listen()
	r.until("listener", func(agentView) bool { a, _ := loadAgent(agentPath("s-1")); return a.Listener != 0 })
	r.hook("UserPromptSubmit", `,"prompt":"never mind"`)
	r.want(done, "0 ")

	// Stopped there with Escape, no hook will hand anything over.
	r.write(`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`)
	if r.agent().CanReply {
		t.Fatal("interrupted, and it says one can reply")
	}
	r.write(`{"type":"user","message":{"content":"on"}}`)

	// The wait's time is over.
	done = r.listen()
	r.until("listener", func(agentView) bool { a, _ := loadAgent(agentPath("s-1")); return a.Listener != 0 })
	_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	r.want(done, "0 ")
	if r.agent().CanReply {
		t.Fatal("nobody listens, and it says one can reply")
	}

	// With a terminal, replies are typed; a script is not kept.
	t.Setenv(sessionEnv, "abc")
	r.want(r.listen(), "0 ")
	t.Setenv(sessionEnv, "")
	t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "0")
	r.want(r.listen(), "0 ")
}

func TestNotifyShowsAProgram(t *testing.T) {
	newRelay(t)
	r := &agentRig{t: t}
	mux := http.NewServeMux()
	registerAgentRoutes(mux, &SessionManager{sessions: map[string]*Session{}})
	r.api = mux
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv(sessionEnv, "")
	run := func(args ...string) { runClient(append([]string{"notify"}, args...), io.Discard, io.Discard) }
	get := func() (a agentView) {
		r.call("GET", "/api/agents/"+url.PathEscape("nightly/backup 1"), "", &a)
		return a
	}
	run("info", "Backed up 41 GB", "-from", "nightly/backup 1")
	if a := get(); a.ID != "nightly/backup 1" || a.Name != a.ID || a.State != finished || a.Agent != "" || a.CanReply {
		t.Fatalf("finished: %+v", a)
	}
	run("blocker", "The disk is full", "-from", "nightly/backup 1", "-body", "0 bytes left")
	if a := get(); a.State != needsYou || a.Level != "blocker" || a.Messages[1].Body != "0 bytes left" {
		t.Fatalf("blocked: %+v", a)
	}
	run("-cancel", "nightly/backup 1")
	if a := get(); a.State != finished {
		t.Fatalf("taken back: %+v", a)
	}
}

// TestAgentIsCalledByItsTitle: a session's own title is its name, in the list
// and in its notifications, and a rename between two prompts is followed.
func TestAgentIsCalledByItsTitle(t *testing.T) {
	r := newAgentRig(t)
	named := func(want string) {
		t.Helper()
		if got := r.agent().Name; got != want {
			t.Errorf("the list says %q, want %q", got, want)
		}
		if got := senderName("s-1"); got != want {
			t.Errorf("a notification says %q, want %q", got, want)
		}
	}
	r.hook("UserPromptSubmit", `,"prompt":"go"`)
	named("shop")
	r.hook("UserPromptSubmit", `,"prompt":"go","session_title":"Fix the basket"`)
	named("Fix the basket")
	r.write(`{"type":"custom-title","customTitle":"Fix the \"basket\"","sessionId":"s-1"}`)
	r.write(`{"type":"assistant","message":{"content":[{"type":"text","text":"{\"type\":\"custom-title\",\"customTitle\":\"no\"}"}]}}`)
	named(`Fix the "basket"`)
	r.hook("Stop", `,"last_assistant_message":"Done."`)
	named(`Fix the "basket"`)
}

// TestOnlyWhatThePersonSaidIsTheirs: the prompts are as Claude Code 2.1.348
// gives them to the hook.
func TestOnlyWhatThePersonSaidIsTheirs(t *testing.T) {
	r := newAgentRig(t)
	for _, prompt := range []string{
		"<cross-session-message from=\"uds:/tmp/cc-socks/9.sock\" from-name=\"Ready reply\" from-mode=\"prompting\">\nplease say PONG\n</cross-session-message>",
		"<task-notification>\n<task-id>a1</task-id>\n</task-notification>",
		"/greet Asha",
		"Look at this.\n\n<pasted_content id=\"d3c1\">\nthe log\n</pasted_content id=\"d3c1\">\n",
		"<div> does not close",
	} {
		r.hook("UserPromptSubmit", fmt.Sprintf(`,"prompt":%q`, prompt))
	}
	if a := r.agent(); a.State != working {
		t.Errorf("the agent is %s", a.State)
	}
	var said []string
	for _, m := range r.agent().Messages {
		said = append(said, m.Title+"|"+m.Body)
	}
	want := []string{"/greet Asha|", "Look at this.|Look at this.\n\nthe log", "<div> does not close|"}
	if !slices.Equal(said, want) {
		t.Errorf("listed %q, want %q", said, want)
	}
}
