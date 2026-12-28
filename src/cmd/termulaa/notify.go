package main

// `termulaa notify`: a notification to the phone app, end to end encrypted.
// The message is JSON, age-encrypted to the public key the app made, then
// base64, POSTed to the app's secret ntfy topic. The app holds the private
// key, so anyone who can send still cannot read. See docs/notify.md.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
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
	// Machine is where to answer, by the termulaa agent's label, and Pane the tmux
	// pane or termulaa session there that the answer is typed into.
	Machine string `json:"machine,omitempty"`
	Pane    string `json:"pane,omitempty"`
	// Reply is how it is answered, left out when the rest says it: see replyBy.
	Reply string `json:"reply,omitempty"`
	// Command is for the person to run. The app reads it with the thread.
	Command string `json:"-"`
}

func (m notifyMessage) replyBy() string {
	switch {
	case m.Reply != "":
		return m.Reply
	case m.Pane != "":
		return byTerminal
	case m.Link != "":
		return byLink
	}
	return byNone
}

// answerBy says how a message is answered, "" for what there is, and where. A
// command comes with a terminal to run it in.
func (m *notifyMessage) answerBy(reply string) error {
	if m.Command != "" && m.Link == "" {
		m.Link = "terminal"
	}
	pane, socket := replyPane()
	switch reply {
	case "":
		if reply = byNone; pane != "" {
			reply = byTerminal
		} else if m.Link != "" {
			reply = byLink
		}
	case byTerminal:
		if pane == "" {
			return errors.New("a reply by terminal is typed into tmux or a termulaa terminal, and this runs in neither: use wait")
		}
	case byLink:
		if m.Link == "" {
			return errors.New("a reply by link needs the link (-link) to the page it is given on: add it, or use wait")
		}
	case byWait, byNone:
	default:
		return fmt.Errorf("a reply is by wait, terminal, link or none, not %q", reply)
	}
	m.Machine = machineLabel()
	if reply == byTerminal {
		m.Pane = plainPane(pane, socket)
	}
	if m.replyBy() != reply {
		m.Reply = reply
	}
	return nil
}

// openLink makes the link of a message that brings the person to something here: a
// new "terminal", or the "browser" agents share.
func (m *notifyMessage) openLink() error {
	if m.Link != "terminal" && m.Link != "browser" {
		return nil
	}
	machine := strings.TrimSuffix(browserLink(), "/browser")
	if machine == "" {
		return errors.New("they reach it through a termulaa server, and this machine is not paired with one: add it from the server's Terminals page")
	}
	if m.Link == "browser" {
		m.Link = machine + "/browser"
		return nil
	}
	body, _ := json.Marshal(map[string]string{"name": "For " + m.From})
	res, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/api/tabs", loadFullConfig().Port), "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var tab struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&tab); err != nil || !isValidID(tab.ID) {
		return fmt.Errorf("termulaa opened no terminal: %s", res.Status)
	}
	m.Link = machine + "/tab/" + tab.ID
	return nil
}

// titleFits refuses a title that is too long to be spoken. Cutting it would drop
// the end of a question ("…Yes?" heard as "Y").
func titleFits(title string) error {
	if n := len([]rune(title)); n > notifyTitleMax {
		return fmt.Errorf("the title is %d characters; the limit is %d, because it is spoken. Shorten it and put the details in the body", n, notifyTitleMax)
	}
	return nil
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
// every phone and browser of this machine's owner that has notifications on, as
// the server the machine is paired with knows them.
func notifyPhones() ([]notifyConfig, []pushBrowser, error) {
	c, err := loadNotifyConfig(notifyEnvPath())
	if err == nil {
		return []notifyConfig{c}, nil, nil
	}
	st := loadRCState()
	if !errors.Is(err, os.ErrNotExist) || st.Token == "" {
		return nil, nil, err
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(st.Server, "/")+"/rc/api/notify", nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+st.Token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, nil, fmt.Errorf("%s no longer knows this machine; pair it again from %s%s", st.Server, st.Server, pairPath)
	}
	var out struct {
		Phones   []notifyConfig `json:"phones"`
		Browsers []pushBrowser  `json:"browsers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); resp.StatusCode != http.StatusOK || err != nil {
		return nil, nil, fmt.Errorf("%s answered %s without a list of phones: is it a termulaa server?", st.Server, resp.Status)
	}
	if len(out.Phones)+len(out.Browsers) == 0 {
		return nil, nil, errors.New("no phone has notifications on: turn them on in the termulaa app")
	}
	return out.Phones, out.Browsers, nil
}

// sendNotify seals m to each phone and browser and posts it. It fails when nobody
// was told; one that is gone while others hear is only written down. A cancel is
// not for browsers: a push that shows nothing ends their subscription.
func sendNotify(m notifyMessage) error {
	phones, browsers, err := notifyPhones()
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range phones {
		sealed, err := sealNotify(m, p.Recipient)
		if err == nil {
			err = post(p.Endpoint, "text/plain", strings.NewReader(sealed))
		}
		errs = append(errs, err)
	}
	if m.Cancel == "" {
		for _, b := range browsers {
			errs = append(errs, b.send(m))
		}
	}
	err = errors.Join(errs...)
	if err != nil && slices.Contains(errs, nil) {
		fmt.Fprintln(os.Stderr, "termulaa: not everyone was told:", err)
		return nil
	}
	return err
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

func post(endpoint, kind string, body io.Reader) error {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Post(endpoint, kind, body)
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

// defaultFrom names the sender: the title of the Claude Code session that runs
// it, else the tmux window, if someone named it, else folder, else the host.
func defaultFrom(folder string) string {
	if a, _ := loadAgent(agentPath(claudeSession())); a.Title != "" {
		return a.Title
	}
	if pane := os.Getenv("TMUX_PANE"); pane != "" {
		out, err := exec.Command("tmux", "display", "-p", "-t", pane, "#{?automatic-rename,,#W}").Output()
		if s := strings.TrimSpace(string(out)); err == nil && s != "" {
			return s
		}
	}
	if folder != "" {
		return filepath.Base(folder)
	}
	h, _ := os.Hostname()
	return h
}

// claudeSession is the Claude Code session this runs in, which is one agent
// whoever tells of it, and claudeFolder the project it works in.
func claudeSession() string { return os.Getenv("CLAUDE_CODE_SESSION_ID") }
func claudeFolder() string  { return os.Getenv("CLAUDE_PROJECT_DIR") }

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
			return runNotifyHook(os.Stdin, stderr)
		case "listen": // a hook of 0.17, which must end at once and quietly
			return 0
		case "wait":
			if len(args) == 3 {
				return runNotifyWait(args[1], args[2], hookDelay, stderr)
			}
		}
	}
	fs := newFlags("notify", stderr)
	body := fs.String("body", "", "")
	command := fs.String("command", "", "")
	from := fs.String("from", "", "")
	link := fs.String("link", "", "")
	key := fs.String("key", "", "")
	cancel := fs.String("cancel", "", "")
	reply := fs.String("reply", "", "")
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

	if *cancel != "" && len(pos) == 0 {
		if err := settleAgent(*cancel); err != nil {
			fmt.Fprintln(stderr, "termulaa:", err) // the phone is told all the same
		}
		if err := sendNotify(notifyMessage{V: 1, Cancel: *cancel}); err != nil {
			return fail(stderr, err)
		}
		return 0
	}
	if *cancel != "" || len(pos) != 2 || !notifyLevels[pos[0]] || strings.TrimSpace(pos[1]) == "" {
		fmt.Fprint(stderr, helpFor("notify"))
		return exitUsage
	}
	m := notifyMessage{V: 1, Level: pos[0], Title: strings.TrimSpace(pos[1]),
		Body: clipBytes(*body, notifyBodyMax), From: *from, Link: *link, Key: *key,
		Command: strings.TrimSpace(*command)}
	if err := errors.Join(titleFits(m.Title), m.answerBy(*reply)); err != nil {
		fmt.Fprintln(stderr, "termulaa:", err)
		return exitUsage
	}
	if m.From == "" {
		m.From = defaultFrom(claudeFolder())
	}
	if m.Key == "" {
		m.Key = cmp.Or(claudeSession(), m.From)
	}

	if err := m.openLink(); err != nil {
		return fail(stderr, err)
	}

	warn := func(err error) { fmt.Fprintln(stderr, "termulaa:", err) }
	if m.Reply == byWait {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		answer, after, err := m.ask(ctx, *body, *from != "", warn)
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintln(stdout, answer)
		after()
		return 0
	}
	if _, err := m.tellAgents(*body, *from != "", ""); err != nil {
		warn(err) // the phone is told all the same
	}
	if err := sendNotify(m); err != nil {
		return fail(stderr, err)
	}
	return 0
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
