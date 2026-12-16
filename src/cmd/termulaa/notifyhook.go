package main

// The hooks that let Claude Code reach the phone: `termulaa notify install`
// adds them to its settings, and `termulaa notify hook` is what they run. When
// a session stops, or asks for permission, a waiter tells the phone three
// minutes later unless the session was answered at the computer by then. See
// docs/notify.md. The same hooks keep the list of agents (agenthook.go).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const hookDelay = 3 * time.Minute

// hookInput is what Claude Code gives a hook on stdin.
type hookInput struct {
	Event       string            `json:"hook_event_name"`
	SessionID   string            `json:"session_id"`
	Title       string            `json:"session_title"` // with a prompt, if it was given one
	Transcript  string            `json:"transcript_path"`
	CWD         string            `json:"cwd"`
	LastMessage string            `json:"last_assistant_message"`
	Background  []json.RawMessage `json:"background_tasks"`
	Message     string            `json:"message"`
	Prompt      string            `json:"prompt"`
	Tool        string            `json:"tool_name"`
	ToolInput   json.RawMessage   `json:"tool_input"`
	AgentID     string            `json:"agent_id"` // a subagent's
}

// waiting is a notification about a session that has not gone yet, or that has
// and can still be taken back.
type waiting struct {
	Message    notifyMessage `json:"message"`
	Transcript string        `json:"transcript"`
	Size       int64         `json:"size"` // of the transcript when the session stopped
	Waiter     string        `json:"waiter"`
	Sent       bool          `json:"sent"`
}

func waitingPath(session string) string {
	return filepath.Join(termulaaHome(), "notify", session+".json")
}

func (w waiting) save() error {
	path := waitingPath(w.Message.Key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	tmp := path + "." + w.Waiter
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadWaiting(session string) (w waiting, ok bool) {
	data, err := os.ReadFile(waitingPath(session))
	return w, err == nil && json.Unmarshal(data, &w) == nil
}

// startWaiter runs `termulaa notify wait` on its own, past the hook's end. A
// variable so tests can watch it.
var startWaiter = func(w waiting) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "notify", "wait", w.Message.Key, w.Waiter)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

func runNotifyHook(stdin io.Reader, stdout, stderr io.Writer) int {
	var in hookInput
	if err := json.NewDecoder(stdin).Decode(&in); err != nil || !isValidID(in.SessionID) {
		fmt.Fprintln(stderr, "termulaa: notify hook is for Claude Code to run, with a hook's JSON on stdin")
		return exitUsage
	}
	ask, err := in.tellAgents()
	if err != nil {
		fmt.Fprintln(stderr, "termulaa:", err) // the phone is told all the same
	}
	var m notifyMessage
	switch in.Event {
	case "PermissionRequest": // the phone hears of it by its Notification
		if ask != "" {
			if err := in.answerPermission(ask, stdout); err != nil {
				return fail(stderr, err)
			}
		}
		return 0
	case "Stop":
		m = stopMessage(in.LastMessage)
		if m.Title == "" || m.Level == "info" && len(in.Background) > 0 {
			return 0 // it goes on by itself when its background work is done
		}
	case "Notification":
		m = notifyMessage{Level: "decision", Title: clipRunes(in.Message, notifyTitleMax)}
	default: // answered at the computer, or over
		if w, ok := loadWaiting(in.SessionID); ok {
			os.Remove(waitingPath(in.SessionID))
			if w.Sent {
				if err := sendNotify(notifyMessage{V: 1, Cancel: in.SessionID}); err != nil {
					return fail(stderr, err)
				}
			}
		}
		return 0
	}
	if loadFullConfig().NoPhone {
		return 0
	}
	m.V, m.Key, m.From, m.Machine, m.Pane = 1, in.SessionID, senderName(in.SessionID), machineLabel(), plainPane(replyPane())
	w := waiting{Message: m, Transcript: in.Transcript, Waiter: generateID()}
	if fi, err := os.Stat(in.Transcript); err == nil {
		w.Size = fi.Size()
	}
	if err := w.save(); err != nil {
		return fail(stderr, err)
	}
	if err := startWaiter(w); err != nil {
		return fail(stderr, err)
	}
	return 0
}

// runNotifyWait sends a session's notification if, hookDelay later, it is still
// the one to send.
func runNotifyWait(session, waiter string, delay time.Duration, stderr io.Writer) int {
	time.Sleep(delay)
	w, ok := loadWaiting(session)
	if !ok || w.Waiter != waiter {
		return 0
	}
	if wentOn(w.Transcript, w.Size) {
		os.Remove(waitingPath(session))
		return 0
	}
	if err := sendNotify(w.Message); err != nil {
		os.Remove(waitingPath(session))
		return fail(stderr, err)
	}
	w.Sent = true
	if err := w.save(); err != nil {
		return fail(stderr, err)
	}
	return 0
}

// wentOn says whether a transcript has a prompt or a tool's result after from:
// a permission given at the computer shows up only there.
func wentOn(transcript string, from int64) bool {
	f, err := os.Open(transcript)
	if err != nil {
		return false
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return false
	}
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		var entry struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.Type == "user" {
			return true
		}
		if err != nil {
			return false
		}
	}
}

var (
	codeOrLink = regexp.MustCompile("(?s)```.*?(```|$)|`[^`\n]*`|https?://\\S+")
	sentence   = regexp.MustCompile(`[^.!?\n]+(?:[.!?]+(?:\S[^.!?\n]*[.!?]*)*)?`)
	markup     = strings.NewReplacer("**", "", "__", "", "`", "", "#", "", "|", " ")
)

// stopMessage says what a session's last reply comes to: the last question in
// it, else its first sentence. The whole reply is the body.
func stopMessage(reply string) notifyMessage {
	m := notifyMessage{Level: "info", Body: clipBytes(strings.TrimSpace(reply), notifyBodyMax)}
	for _, s := range sentences(codeOrLink.ReplaceAllString(reply, " ")) {
		if strings.HasSuffix(s, "?") {
			m.Level, m.Title = "decision", s
		} else if m.Title == "" {
			m.Title = s
		}
	}
	m.Title = clipRunes(m.Title, notifyTitleMax)
	return m
}

func sentences(text string) (out []string) {
	for _, s := range sentence.FindAllString(text, -1) {
		if s = strings.TrimLeft(strings.Join(strings.Fields(markup.Replace(s)), " "), "-*>• "); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// clipRunes cuts s to at most n characters, at a word.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n-1])
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return cut + "…"
}

// ── Claude Code's settings ─────────────────────────────────────────────────

// claudeHook is one entry of Claude Code's hooks: what to run on an event, and
// for which kinds of it.
type claudeHook struct {
	event, matcher string
	args           string
	timeout        int // seconds
	wakes          bool
}

// waitLimit is how long a hook waits for an answer from the website or the
// phone: a day.
const waitLimit = 24 * 60 * 60

var claudeHooks = []claudeHook{
	{event: "Stop", args: hookArgs, timeout: 20},
	{event: "Stop", args: listenArgs, timeout: waitLimit, wakes: true},
	{event: "PermissionRequest", args: hookArgs, timeout: waitLimit},
	{event: "Notification", matcher: "permission_prompt|elicitation_dialog", args: hookArgs, timeout: 20},
	{event: "UserPromptSubmit", args: hookArgs, timeout: 20},
	{event: "SessionEnd", args: hookArgs, timeout: 20},
}

// entry is the hook as Claude Code's settings have it, with the termulaa to run.
func (h claudeHook) entry(termulaa string) json.RawMessage {
	var e object
	if h.matcher != "" {
		e.set("matcher", plainJSON(h.matcher))
	}
	e.set("hooks", joinJSON([]json.RawMessage{plainJSON(struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
		Wakes   bool   `json:"asyncRewake,omitempty"`
	}{"command", termulaa + h.args, h.timeout, h.wakes})}))
	return e.json()
}

// claudeAllow lets a session on a phone call answer without stopping to ask.
const claudeAllow = "Bash(termulaa notify:*)"

const (
	hookArgs   = " notify hook"
	listenArgs = " notify listen"
)

func claudeSettingsPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "settings.json")
}

// hasClaude says whether Claude Code has been run here.
func hasClaude() bool {
	fi, err := os.Stat(filepath.Dir(claudeSettingsPath()))
	return err == nil && fi.IsDir()
}

// object is a JSON object that keeps its order, so that only what termulaa adds
// to someone's settings changes.
type object struct {
	keys   []string
	values map[string]json.RawMessage
}

func (o *object) UnmarshalJSON(data []byte) error {
	o.keys, o.values = nil, map[string]json.RawMessage{}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return errors.New("not a JSON object")
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return err
		}
		o.set(k.(string), v)
	}
	return nil
}

func (o *object) set(key string, v json.RawMessage) {
	if o.values == nil {
		o.values = map[string]json.RawMessage{}
	}
	if _, had := o.values[key]; !had {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

func (o *object) drop(key string) {
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			return
		}
	}
}

func (o object) json() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(plainJSON(k))
		b.WriteByte(':')
		b.Write(o.values[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}

// plainJSON is v in JSON with <, > and & left as they are.
func plainJSON(v any) json.RawMessage {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v) // strings and slices of JSON
	return bytes.TrimSpace(b.Bytes())
}

func joinJSON(items []json.RawMessage) json.RawMessage {
	parts := make([][]byte, len(items))
	for i, item := range items {
		parts[i] = item
	}
	return append(append([]byte{'['}, bytes.Join(parts, []byte{','})...), ']')
}

// ourHook is the termulaa that one of an event's entries runs, or "" if the
// entry is not ours.
func ourHook(entry json.RawMessage) string {
	var e struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(entry, &e) != nil {
		return ""
	}
	for _, h := range e.Hooks {
		for _, args := range []string{hookArgs, listenArgs} {
			if termulaa, ok := strings.CutSuffix(h.Command, args); ok && strings.Contains(termulaa, "termulaa") {
				return termulaa
			}
		}
	}
	return ""
}

// withHooks returns Claude Code's settings with hooks that run termulaa, or
// without them when termulaa is "". The rest stays as it was.
func withHooks(settings []byte, termulaa string) ([]byte, error) {
	var root, hooks, permissions object
	if len(bytes.TrimSpace(settings)) > 0 {
		if err := json.Unmarshal(settings, &root); err != nil {
			return nil, err
		}
	}
	read := func(o *object, from object, key string) error {
		if v, ok := from.values[key]; ok {
			return json.Unmarshal(v, o)
		}
		return nil
	}
	if err := errors.Join(read(&hooks, root, "hooks"), read(&permissions, root, "permissions")); err != nil {
		return nil, err
	}
	// list is an array of o's without the items ours picks, and with add.
	list := func(o *object, key string, ours func(json.RawMessage) bool, add ...json.RawMessage) error {
		var had, now []json.RawMessage
		if v, ok := o.values[key]; ok {
			if err := json.Unmarshal(v, &had); err != nil {
				return err
			}
		}
		for _, item := range had {
			if !ours(item) {
				now = append(now, item)
			}
		}
		if termulaa != "" {
			now = append(now, add...)
		}
		if len(now) == 0 {
			o.drop(key)
		} else {
			o.set(key, joinJSON(now))
		}
		return nil
	}
	entries := map[string][]json.RawMessage{}
	for _, h := range claudeHooks {
		entries[h.event] = append(entries[h.event], h.entry(termulaa))
	}
	for _, h := range claudeHooks {
		isOurs := func(v json.RawMessage) bool { return ourHook(v) != "" }
		if err := list(&hooks, h.event, isOurs, entries[h.event]...); err != nil {
			return nil, err
		}
	}
	allow := plainJSON(claudeAllow)
	isOurs := func(v json.RawMessage) bool { return bytes.Equal(v, allow) }
	if err := list(&permissions, "allow", isOurs, allow); err != nil {
		return nil, err
	}
	for _, part := range []struct {
		key string
		o   object
	}{{"hooks", hooks}, {"permissions", permissions}} {
		if len(part.o.keys) > 0 {
			root.set(part.key, part.o.json())
		} else {
			root.drop(part.key)
		}
	}
	var out bytes.Buffer
	if err := json.Indent(&out, root.json(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// setHooks adds termulaa's hooks to Claude Code's settings, or takes them out.
func setHooks(on bool) error {
	termulaa := ""
	if on {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		termulaa = strings.TrimSpace(shellQuotePath(exe))
	}
	path := claudeSettingsPath()
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // some keep it in a dotfiles repo
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	settings, err := withHooks(old, termulaa)
	if err != nil {
		return fmt.Errorf("%s: %w; nothing was changed", path, err)
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp := path + ".termulaa"
	if err := os.WriteFile(tmp, settings, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// hooksInstalled says whether Claude Code runs any of termulaa's hooks, and
// whether they are the ones of this version.
func hooksInstalled() (any, current bool) {
	data, _ := os.ReadFile(claudeSettingsPath())
	var s struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	_ = json.Unmarshal(data, &s)
	current = true
	for _, h := range claudeHooks {
		found := false
		for _, entry := range s.Hooks[h.event] {
			if termulaa := ourHook(entry); termulaa != "" {
				any = true
				found = found || sameJSON(entry, h.entry(termulaa))
			}
		}
		current = current && found
	}
	return any, any && current
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func runNotifyInstall(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlags("notify", stderr)
	yes := fs.Bool("yes", false, "")
	noPhone := fs.Bool("no-phone", false, "")
	if code, done := parse(fs, args); done {
		return code
	}
	if !hasClaude() {
		return fail(stderr, errors.New("Claude Code has not been used here: there is no ~/.claude"))
	}
	had, current := hooksInstalled()
	if !had && !*yes {
		phone := ", and tell your phone when one finishes or needs you and you have\nnot answered it here within three minutes"
		if *noPhone {
			phone = ""
		}
		fmt.Fprintf(stdout, `Claude Code can show its sessions on your termulaa server and phone, where you
can answer them%s. This adds to %s:
  hooks that run "termulaa notify hook" and "termulaa notify listen" when a
  session stops, asks for permission, gets a prompt or ends, and
  leave for sessions to run "termulaa notify" without asking.
"termulaa notify uninstall" takes them out again. Add them? [y/N] `, phone, claudeSettingsPath())
		answer, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Nothing was changed.")
			return 0
		}
	}
	if !current {
		if err := setHooks(true); err != nil {
			return fail(stderr, err)
		}
	}
	if cfg := loadFullConfig(); cfg.NoPhone != *noPhone {
		cfg.NoPhone = *noPhone
		if err := saveFullConfig(cfg); err != nil {
			return fail(stderr, err)
		}
	}
	switch {
	case current:
		fmt.Fprintln(stdout, "Claude Code already tells termulaa about its sessions.")
	case had:
		fmt.Fprintln(stdout, "Brought up to date. Sessions started from now on can be answered from your server and phone.")
	default:
		fmt.Fprintln(stdout, "Added. Sessions started from now on show on your server and phone.")
	}
	if *noPhone {
		fmt.Fprintln(stdout, "They do not notify your phone; \"termulaa notify\" still does.")
	}
	return 0
}

func runNotifyUninstall(stdout, stderr io.Writer) int {
	if had, _ := hooksInstalled(); had {
		if err := setHooks(false); err != nil {
			return fail(stderr, err)
		}
	}
	fmt.Fprintln(stdout, "Claude Code does not tell termulaa about its sessions.")
	return 0
}
