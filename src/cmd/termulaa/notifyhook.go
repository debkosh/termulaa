package main

// The hooks that let Claude Code reach the phone: `termulaa notify install`
// adds them to its settings, and `termulaa notify hook` is what they run. When
// a session stops, or asks for permission, a waiter tells the phone three
// minutes later unless the session was answered at the computer by then. See
// docs/notify.md.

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
	Transcript  string            `json:"transcript_path"`
	CWD         string            `json:"cwd"`
	LastMessage string            `json:"last_assistant_message"`
	Background  []json.RawMessage `json:"background_tasks"`
	Message     string            `json:"message"`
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

func runNotifyHook(stdin io.Reader, stderr io.Writer) int {
	var in hookInput
	if err := json.NewDecoder(stdin).Decode(&in); err != nil || !isValidID(in.SessionID) {
		fmt.Fprintln(stderr, "termulaa: notify hook is for Claude Code to run, with a hook's JSON on stdin")
		return exitUsage
	}
	var m notifyMessage
	switch in.Event {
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
	m.V, m.Key, m.From, m.Machine, m.Pane = 1, in.SessionID, defaultFrom(), machineLabel(), replyPane()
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
	for _, s := range sentence.FindAllString(codeOrLink.ReplaceAllString(reply, " "), -1) {
		s = strings.TrimLeft(strings.Join(strings.Fields(markup.Replace(s)), " "), "-*>• ")
		if s == "" {
			continue
		}
		if strings.HasSuffix(s, "?") {
			m.Level, m.Title = "decision", s
		} else if m.Title == "" {
			m.Title = s
		}
	}
	m.Title = clipRunes(m.Title, notifyTitleMax)
	return m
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

// claudeHooks are the events `termulaa notify hook` is run on, and for which
// kinds of them.
var claudeHooks = []struct{ event, matcher string }{
	{"Stop", ""},
	{"Notification", "permission_prompt|elicitation_dialog"},
	{"UserPromptSubmit", ""},
	{"SessionEnd", ""},
}

// claudeAllow lets a session on a phone call answer without stopping to ask.
const claudeAllow = "Bash(termulaa notify:*)"

const hookArgs = " notify hook"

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

// isOurHook says whether one of an event's entries runs `termulaa notify hook`.
func isOurHook(entry json.RawMessage) bool {
	var e struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(entry, &e) != nil {
		return false
	}
	for _, h := range e.Hooks {
		if strings.HasSuffix(h.Command, hookArgs) && strings.Contains(h.Command, "termulaa") {
			return true
		}
	}
	return false
}

// withHooks returns Claude Code's settings with termulaa's hooks running
// command, or without them when command is "". The rest stays as it was.
func withHooks(settings []byte, command string) ([]byte, error) {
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
	list := func(o *object, key string, ours func(json.RawMessage) bool, add json.RawMessage) error {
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
		if command != "" {
			now = append(now, add)
		}
		if len(now) == 0 {
			o.drop(key)
		} else {
			o.set(key, joinJSON(now))
		}
		return nil
	}
	for _, h := range claudeHooks {
		var entry object
		if h.matcher != "" {
			entry.set("matcher", plainJSON(h.matcher))
		}
		entry.set("hooks", joinJSON([]json.RawMessage{plainJSON(struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		}{"command", command, 20})}))
		if err := list(&hooks, h.event, isOurHook, entry.json()); err != nil {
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
	command := ""
	if on {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		command = strings.TrimSpace(shellQuotePath(exe)) + hookArgs
	}
	path := claudeSettingsPath()
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // some keep it in a dotfiles repo
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	settings, err := withHooks(old, command)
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

func hooksInstalled() bool {
	data, _ := os.ReadFile(claudeSettingsPath())
	var s struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	_ = json.Unmarshal(data, &s)
	for _, entry := range s.Hooks["Stop"] {
		if isOurHook(entry) {
			return true
		}
	}
	return false
}

func runNotifyInstall(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlags("notify", stderr)
	yes := fs.Bool("yes", false, "")
	if code, done := parse(fs, args); done {
		return code
	}
	if !hasClaude() {
		return fail(stderr, errors.New("Claude Code has not been used here: there is no ~/.claude"))
	}
	if hooksInstalled() {
		fmt.Fprintln(stdout, "Claude Code already tells your phone.")
		return 0
	}
	if !*yes {
		fmt.Fprintf(stdout, `Claude Code can tell your phone when a session finishes or needs you, and you
have not answered it here within three minutes. This adds to %s:
  hooks that run "termulaa notify hook" when a session stops, asks for
  permission, gets a prompt or ends, and
  leave for sessions to run "termulaa notify" without asking.
"termulaa notify uninstall" takes them out again. Add them? [y/N] `, claudeSettingsPath())
		answer, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Nothing was changed.")
			return 0
		}
	}
	if err := setHooks(true); err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, "Added. Sessions started from now on tell your phone.")
	return 0
}

func runNotifyUninstall(stdout, stderr io.Writer) int {
	if hooksInstalled() {
		if err := setHooks(false); err != nil {
			return fail(stderr, err)
		}
	}
	fmt.Fprintln(stdout, "Claude Code does not tell your phone.")
	return 0
}
