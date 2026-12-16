package main

// `termulaa notify`: a notification to the phone app, end to end encrypted.
// The message is JSON, age-encrypted to the public key the app made, then
// base64, POSTed to the app's secret ntfy topic. The app holds the private
// key, so anyone who can send still cannot read. See docs/notify.md.

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
)

// notifyMessage is the plaintext the app decrypts. Field names are the wire
// contract with PushMessage in android/…/push/Wire.kt.
type notifyMessage struct {
	V      int    `json:"v"`
	Level  string `json:"level,omitempty"`
	From   string `json:"from,omitempty"`
	Title  string `json:"title,omitempty"`
	Body   string `json:"body,omitempty"`
	Link   string `json:"link,omitempty"`
	Key    string `json:"key,omitempty"`
	Cancel string `json:"cancel,omitempty"`
	// Machine and Pane say where to answer: the termulaa agent's label and the
	// sender's tmux pane or termulaa session, which the app types a reply into
	// (docs/call.md).
	Machine string `json:"machine,omitempty"`
	Pane    string `json:"pane,omitempty"`
}

// The limits keep the base64 ciphertext well under ntfy's 4096-byte message
// size, past which ntfy turns a message into an attachment.
const (
	notifyTitleMax = 200  // characters
	notifyBodyMax  = 1500 // bytes of UTF-8
)

var notifyLevels = map[string]bool{"info": true, "decision": true, "blocker": true}

// notifyConfig is one phone: where to post and whom to encrypt to. notify.env
// holds one.
type notifyConfig struct {
	Endpoint  string `json:"endpoint"`  // https://ntfy.sh/<topic>
	Recipient string `json:"recipient"` // age1…
}

// notifyEnvPath is where notify.env lives: the keykosh folder when there is
// one, else ~/.termulaa.
func notifyEnvPath() string {
	if root := os.Getenv("KEYKOSH_ROOT"); root != "" {
		return filepath.Join(root, "termulaa", "notify.env")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".termulaa", "notify.env")
}

// notifyPhones are the phones to send to: the one set up here by hand, else
// every phone of this machine's owner that has notifications on, as the server
// the machine is paired with knows them.
func notifyPhones() ([]notifyConfig, error) {
	c, err := loadNotifyConfig(notifyEnvPath())
	if err == nil {
		return []notifyConfig{c}, nil
	}
	st := loadRCState()
	if !errors.Is(err, os.ErrNotExist) || st.Token == "" {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(st.Server, "/")+"/rc/api/notify", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+st.Token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%s no longer knows this machine; pair it again from %s%s", st.Server, st.Server, pairPath)
	}
	var out struct {
		Phones []notifyConfig `json:"phones"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); resp.StatusCode != http.StatusOK || err != nil {
		return nil, fmt.Errorf("%s answered %s without a list of phones: is it a termulaa server?", st.Server, resp.Status)
	}
	if len(out.Phones) == 0 {
		return nil, errors.New("no phone has notifications on: turn them on in the termulaa app's settings")
	}
	return out.Phones, nil
}

// sendNotify seals m to each phone and posts it.
func sendNotify(m notifyMessage) error {
	phones, err := notifyPhones()
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range phones {
		sealed, err := sealNotify(m, p.Recipient)
		if err == nil {
			err = postNotify(p.Endpoint, sealed)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func loadNotifyConfig(path string) (notifyConfig, error) {
	f, err := os.Open(path)
	if err != nil {
		return notifyConfig{}, fmt.Errorf("%w, and this machine is not paired with a server: add it from your server's Terminals page, or run `termulaa notify setup <line>` with the line the phone app shows", err)
	}
	defer f.Close()
	var c notifyConfig
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		switch k {
		case "NOTIFY_ENDPOINT":
			c.Endpoint = v
		case "NOTIFY_RECIPIENT":
			c.Recipient = v
		}
	}
	if c.Endpoint == "" || c.Recipient == "" {
		return c, fmt.Errorf("%s: needs NOTIFY_ENDPOINT and NOTIFY_RECIPIENT", path)
	}
	return c, nil
}

// parseSetupLine reads the phone app's setup line: "<endpoint> <age1…>".
func parseSetupLine(line string) (notifyConfig, error) {
	parts := strings.Fields(line)
	if len(parts) != 2 {
		return notifyConfig{}, errors.New("the setup line is two words: the endpoint and the age key")
	}
	u, err := url.Parse(parts[0])
	if err != nil || u.Scheme != "https" || u.Host == "" || len(strings.Trim(u.Path, "/")) < 16 {
		return notifyConfig{}, fmt.Errorf("not an https topic URL: %q", parts[0])
	}
	if _, err := age.ParseX25519Recipient(parts[1]); err != nil {
		return notifyConfig{}, fmt.Errorf("not an age public key: %w", err)
	}
	return notifyConfig{Endpoint: parts[0], Recipient: parts[1]}, nil
}

// sealNotify encrypts m to the recipient and returns the base64 body.
func sealNotify(m notifyMessage, recipient string) (string, error) {
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	w, err := age.Encrypt(&out, r)
	if err != nil {
		return "", err
	}
	if _, err := w.Write(plain); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(out.Bytes()), nil
}

func postNotify(endpoint, body string) error {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Post(endpoint, "text/plain", strings.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%s answered %s: %s", endpoint, resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

// defaultFrom names the sender: the tmux window, if someone named it, else the
// folder a Claude Code session works in, else the host.
func defaultFrom() string {
	if pane := os.Getenv("TMUX_PANE"); pane != "" {
		out, err := exec.Command("tmux", "display", "-p", "-t", pane, "#{?automatic-rename,,#W}").Output()
		if s := strings.TrimSpace(string(out)); err == nil && s != "" {
			return s
		}
	}
	if os.Getenv("CLAUDECODE") != "" {
		dir := os.Getenv("CLAUDE_PROJECT_DIR")
		if dir == "" {
			dir, _ = os.Getwd()
		}
		return filepath.Base(dir)
	}
	h, _ := os.Hostname()
	return h
}

// senderName names a notification as the list of agents does: by its session's
// title, if it has one.
func senderName(session string) string {
	a, _ := loadAgent(agentPath(session))
	if a.retitle(); a.Title != "" {
		return a.Title
	}
	return defaultFrom()
}

// machineLabel is this machine's name on the rendezvous, as the tunnel
// gives it: the saved label, else the host name.
func machineLabel() string {
	if l := strings.TrimSpace(loadRCState().Label); l != "" {
		return l
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "termulaa"
}

// clipBytes cuts s to at most n bytes on a character boundary.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n -= len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func runNotify(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "setup":
			return runNotifySetup(args[1:], stdout, stderr)
		case "install":
			return runNotifyInstall(args[1:], os.Stdin, stdout, stderr)
		case "uninstall":
			return runNotifyUninstall(stdout, stderr)
		case "hook":
			return runNotifyHook(os.Stdin, stdout, stderr)
		case "listen":
			return runNotifyListen(os.Stdin, stderr)
		case "wait":
			if len(args) == 3 {
				return runNotifyWait(args[1], args[2], hookDelay, stderr)
			}
		}
	}
	fs := newFlags("notify", stderr)
	body := fs.String("body", "", "")
	from := fs.String("from", "", "")
	link := fs.String("link", "", "")
	key := fs.String("key", "", "")
	cancel := fs.String("cancel", "", "")
	// Flags may follow the level and title: pull the two positionals out.
	var pos []string
	rest := args
	for len(rest) > 0 {
		if code, done := parse(fs, rest); done {
			return code
		}
		rest = fs.Args()
		if len(rest) > 0 {
			pos = append(pos, rest[0])
			rest = rest[1:]
		}
	}

	var m notifyMessage
	switch {
	case *cancel != "":
		if len(pos) != 0 {
			fmt.Fprint(stderr, helpFor("notify"))
			return exitUsage
		}
		m = notifyMessage{V: 1, Cancel: *cancel}
	case len(pos) == 2 && notifyLevels[pos[0]] && strings.TrimSpace(pos[1]) != "":
		// The title is read aloud whole; cutting it would drop the end of a
		// question ("…Yes?" heard as "Y"). Refuse instead, and say why.
		if n := len([]rune(strings.TrimSpace(pos[1]))); n > notifyTitleMax {
			fmt.Fprintf(stderr, "termulaa: the title is %d characters; the limit is %d, because it is spoken. Shorten it and put the details in -body.\n", n, notifyTitleMax)
			return exitUsage
		}
		m = notifyMessage{V: 1, Level: pos[0], Title: strings.TrimSpace(pos[1]),
			Body: clipBytes(*body, notifyBodyMax), From: *from, Link: *link, Key: *key}
		if m.From == "" {
			m.From = senderName(os.Getenv("CLAUDE_CODE_SESSION_ID"))
		}
		if m.Key == "" {
			m.Key = os.Getenv("CLAUDE_CODE_SESSION_ID") // a session is one agent, whoever tells of it
		}
		if m.Key == "" {
			m.Key = m.From
		}
		m.Machine = machineLabel()
		m.Pane = plainPane(replyPane())
	default:
		fmt.Fprint(stderr, helpFor("notify"))
		return exitUsage
	}

	if err := m.tellAgents(*body, *from != ""); err != nil {
		fmt.Fprintln(stderr, "termulaa:", err) // the phone is told all the same
	}
	if err := sendNotify(m); err != nil {
		return fail(stderr, err)
	}
	return 0
}

// tellAgents puts a notification in the list of agents (docs/agents.md), with
// its body in full. named says whether the caller chose the name.
func (m notifyMessage) tellAgents(body string, named bool) error {
	if m.Cancel != "" {
		if _, ok := loadAgent(agentPath(m.Cancel)); !ok {
			return nil
		}
		return changeAgent(m.Cancel, func(a *agentFile) bool {
			if a.State != needsYou || a.Dialog != nil {
				return false
			}
			a.State = finished
			return true
		})
	}
	return changeAgent(m.Key, func(a *agentFile) bool {
		if named || a.Name == "" {
			a.Name, a.Named = m.From, named
		}
		if a.Folder == "" {
			a.Folder, _ = os.Getwd()
		}
		if os.Getenv("CLAUDE_CODE_SESSION_ID") == m.Key {
			a.Agent = "Claude Code"
		}
		if m.Link != "" {
			a.Link = m.Link
		}
		if pane, socket := replyPane(); pane != "" {
			a.Pane, a.Socket = pane, socket
		}
		state := needsYou
		if m.Level == "info" {
			state = finished
		}
		a.say(state, agentMessage{Who: "agent", Level: m.Level, Title: m.Title, Body: strings.TrimSpace(body)})
		return true
	})
}

func runNotifySetup(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, helpFor("notify"))
		return exitUsage
	}
	c, err := parseSetupLine(strings.Join(args, " "))
	if err != nil {
		return fail(stderr, err)
	}
	path := notifyEnvPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fail(stderr, err)
	}
	data := fmt.Sprintf("NOTIFY_ENDPOINT=%s\nNOTIFY_RECIPIENT=%s\n", c.Endpoint, c.Recipient)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, "wrote", path)
	return 0
}
