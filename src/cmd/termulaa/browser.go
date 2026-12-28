package main

// The browser agents drive with Playwright and the person watches and controls
// (docs/browser.md): a Chrome for each profile in use (browserprofile.go). It is
// spoken to over a pipe, so there is no debugging port: everything passes here.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

const browserWriteWait = 15 * time.Second

type cdpMessage struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

// cdpPeer is who holds a DevTools session: an agent's connection or a viewer.
type cdpPeer interface {
	event(b *browser, s *cdpSession, m cdpMessage)
	hangUp()
}

type cdpSession struct {
	id   string
	peer cdpPeer
	tab  string // the page it is in; "" for an agent's root session
}

type browserTab struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Owner string `json:"-"` // the agent's key
	Name  string `json:"agent"`
	seq   int
}

type browserHold struct {
	key    string // the page that holds it, which may lose its connection a while
	from   string // the tab that was taken: windows it opens are held with it
	expiry *time.Timer
}

type browserAsk struct {
	id, tab, why string
	done         chan bool
}

// What the fields below hold is under browserMu, as is everything of an agent's
// connection and a viewer's.
type browser struct {
	profile string
	out     *os.File
	cmd     *exec.Cmd
	closed  chan struct{}

	next     int
	calls    map[int]func(cdpMessage)
	sessions map[string]*cdpSession
	tabs     map[string]*browserTab
	order    []string
	holds    map[string]*browserHold
	asks     []*browserAsk
	agents   map[*browserAgent]bool
	creating int           // tabs being made, whose owner is not known yet
	unowned  []func() bool // new tabs an agent heard of before then: tells it, once it can
	gone     bool
	front    string // termulaa's own tab
}

var (
	browserMu      sync.Mutex
	browsers       = map[string]*browser{} // the running ones, by profile
	browserViewers = map[*browserViewer]bool{}
	browserTabs    int // how many there have been

	browserStart sync.Mutex // held while one starts, or all close
)

func browserProgram() (string, error) {
	if p := os.Getenv("TERMULAA_BROWSER"); p != "" {
		return p, nil
	}
	if runtime.GOOS == "darwin" {
		p := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Chrome on this machine")
}

// openBrowser returns the profile's running browser, started if need be.
func openBrowser(profile string) (*browser, error) {
	if err := profileExists(profile); err != nil {
		return nil, err
	}
	browserStart.Lock()
	defer browserStart.Unlock()
	browserMu.Lock()
	b := browsers[profile]
	browserMu.Unlock()
	if b != nil {
		return b, nil
	}
	program, err := browserProgram()
	if err != nil {
		return nil, err
	}
	// A Chrome from before a restart may still be closing the profile.
	for range 10 {
		if b, err = startBrowser(program, profile); err == nil {
			return b, nil
		}
		time.Sleep(time.Second)
	}
	return nil, err
}

func closeBrowsers() {
	browserStart.Lock()
	defer browserStart.Unlock()
	browserMu.Lock()
	var open []*browser
	for _, b := range browsers {
		open = append(open, b)
		b.send("", "Browser.close", nil, nil)
	}
	browserMu.Unlock()
	late := time.After(10 * time.Second)
	for _, b := range open {
		select {
		case <-b.closed:
		case <-late:
			return
		}
	}
}

// Many sites' sign-ins are session cookies, which only a Chrome that goes on
// where it left off keeps. It guards that setting: it is made on its own page.
const jsKeepSessions = `Promise.all([['session.restore_on_startup',1],['credentials_enable_service',false]].map(([k,v])=>chrome.settingsPrivate.setPref(k,v)))`

func (b *browser) keepSessions() error {
	r, err := b.call("", "Target.createTarget", map[string]any{"url": "chrome://settings/"})
	var tab struct{ TargetID string }
	if err != nil || json.Unmarshal(r, &tab) != nil {
		return err
	}
	// It stays, in front: an extension may reload the front tab when Chrome starts
	// (CrowdStrike's does), which would break off an agent's first page.
	b.front = tab.TargetID
	r, err = b.call("", "Target.attachToTarget", map[string]any{"targetId": tab.TargetID, "flatten": true})
	var at struct{ SessionID string }
	if err != nil || json.Unmarshal(r, &at) != nil {
		return err
	}
	for range 50 {
		r, err = b.call(at.SessionID, "Runtime.evaluate", map[string]any{"expression": jsKeepSessions, "awaitPromise": true})
		if err != nil || !strings.Contains(string(r), "exceptionDetails") {
			return err
		}
		time.Sleep(100 * time.Millisecond) // the page is not there yet
	}
	return errors.New("its settings page did not open")
}

// Sites refuse a Chrome that calls itself headless for lack of a window, so it
// gives the name it has with one. That it is automated it still says
// (navigator.webdriver).
const userAgent = "Mozilla/5.0 (%s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%s.0.0.0 Safari/537.36"

func chromeMajor(program string) string {
	out, _ := exec.Command(program, "--version").Output()
	for _, word := range strings.Fields(string(out)) {
		if major, _, ok := strings.Cut(word, "."); ok {
			return major
		}
	}
	return ""
}

func startBrowser(program, profile string) (*browser, error) {
	dir := filepath.Join(profileDir(profile), "chrome")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	toR, toW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fromR, fromW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// Without a window: one behind others on a Mac's desktop is drawn late or
	// not at all, and nobody sits there.
	args := []string{"--headless=new", "--user-data-dir=" + dir, "--remote-debugging-pipe",
		"--no-first-run", "--no-default-browser-check", "--no-startup-window", "--window-size=1280,887", "--hide-crash-restore-bubble",
		// The keychain is locked to what runs in the background, and Chrome then
		// keeps no cookie at all. The profile's folder is what guards them.
		"--use-mock-keychain", "--password-store=basic"}
	platform := "X11; Linux x86_64"
	if runtime.GOOS == "darwin" {
		platform = "Macintosh; Intel Mac OS X 10_15_7"
	}
	if v := chromeMajor(program); v != "" {
		args = append(args, "--user-agent="+fmt.Sprintf(userAgent, platform, v))
	}
	cmd := exec.Command(program, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // a Ctrl+C here is not for it: closeBrowser lets it save
	cmd.ExtraFiles = []*os.File{toR, fromW}
	err = cmd.Start()
	toR.Close()
	fromW.Close()
	if err != nil {
		toW.Close()
		fromR.Close()
		return nil, err
	}
	b := &browser{profile: profile, out: toW, cmd: cmd, closed: make(chan struct{}), calls: map[int]func(cdpMessage){}, sessions: map[string]*cdpSession{},
		tabs: map[string]*browserTab{}, holds: map[string]*browserHold{}, agents: map[*browserAgent]bool{}}
	go b.read(fromR)
	if _, err := b.call("", "Browser.getVersion", nil); err != nil {
		_ = cmd.Process.Kill()
		<-b.closed
		return nil, errors.New("Chrome did not start")
	}
	if err := b.keepSessions(); err != nil {
		log.Printf("browser: session cookies will not outlive it: %v", err)
	}
	if _, err := b.call("", "Target.setDiscoverTargets", map[string]any{"discover": true}); err != nil {
		return nil, err
	}
	browserMu.Lock()
	defer browserMu.Unlock()
	if b.gone {
		return nil, errors.New("Chrome closed")
	}
	browsers[profile] = b
	return b, nil
}

func (b *browser) read(in *os.File) {
	r := bufio.NewReaderSize(in, 1<<20)
	for {
		line, err := r.ReadBytes(0)
		if err != nil {
			break
		}
		var m cdpMessage
		if json.Unmarshal(line[:len(line)-1], &m) != nil {
			continue
		}
		browserMu.Lock()
		if m.ID != 0 {
			if f := b.calls[m.ID]; f != nil {
				delete(b.calls, m.ID)
				f(m)
			}
		} else if m.SessionID == "" {
			b.onTarget(m)
		} else if s := b.sessions[m.SessionID]; s != nil {
			s.peer.event(b, s, m)
		}
		browserMu.Unlock()
	}
	browserMu.Lock()
	b.gone = true
	for id, f := range b.calls {
		delete(b.calls, id)
		f(cdpMessage{Error: json.RawMessage(`{"code":-32000,"message":"the browser closed"}`)})
	}
	if browsers[b.profile] == b {
		delete(browsers, b.profile)
	}
	for v := range browserViewers {
		if v.b == b {
			v.leave()
		}
	}
	for a := range b.agents {
		a.hangUp()
	}
	for _, a := range b.asks {
		close(a.done)
	}
	b.asks = nil
	tellViewers()
	browserMu.Unlock()
	b.out.Close()
	in.Close()
	_ = b.cmd.Wait()
	log.Printf("browser: %s closed", b.profile)
	close(b.closed)
}

// send writes to Chrome; then, if any, gets the answer under browserMu, which the
// caller holds.
func (b *browser) send(session, method string, params any, then func(cdpMessage)) {
	raw, ok := params.(json.RawMessage)
	if !ok && params != nil {
		raw, _ = json.Marshal(params)
	}
	b.next++
	if then != nil {
		b.calls[b.next] = then
	}
	data, _ := json.Marshal(cdpMessage{ID: b.next, Method: method, Params: raw, SessionID: session})
	// macOS suspends apps when memory runs out, and leaves one without a window so.
	_ = b.cmd.Process.Signal(syscall.SIGCONT)
	if _, err := b.out.Write(append(data, 0)); err != nil && then != nil {
		delete(b.calls, b.next)
		then(cdpMessage{Error: json.RawMessage(`{"code":-32000,"message":"the browser closed"}`)})
	}
}

// call waits for the answer. Never under browserMu.
func (b *browser) call(session, method string, params any) (json.RawMessage, error) {
	done := make(chan cdpMessage, 1)
	browserMu.Lock()
	b.send(session, method, params, func(m cdpMessage) { done <- m })
	browserMu.Unlock()
	select {
	case m := <-done:
		if m.Error != nil {
			var e struct{ Message string }
			_ = json.Unmarshal(m.Error, &e)
			return nil, errors.New(e.Message)
		}
		return m.Result, nil
	case <-time.After(20 * time.Second):
		return nil, errors.New("the browser did not answer")
	}
}

type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	OpenerID string `json:"openerId"`
}

func (b *browser) onTarget(m cdpMessage) {
	var p struct {
		TargetInfo targetInfo `json:"targetInfo"`
		TargetID   string     `json:"targetId"`
	}
	_ = json.Unmarshal(m.Params, &p)
	switch m.Method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		if p.TargetInfo.Type != "page" || p.TargetInfo.TargetID == b.front || strings.HasPrefix(p.TargetInfo.URL, "devtools:") {
			return
		}
		t := b.tab(p.TargetInfo)
		t.Title, t.URL = p.TargetInfo.Title, p.TargetInfo.URL
		b.closeStrays()
	case "Target.targetDestroyed":
		if b.tabs[p.TargetID] == nil {
			return
		}
		delete(b.tabs, p.TargetID)
		b.order = remove(b.order, p.TargetID)
		delete(b.holds, p.TargetID)
		for _, a := range b.asks {
			if a.tab == p.TargetID {
				b.settle(a.id, false)
				break
			}
		}
	default:
		return
	}
	tellViewers()
}

// closeStrays closes the tabs Chrome brings back when it starts, late and with
// its first window. They are nobody's: an agent's tab has an owner from its
// making, and so has a window that one opened.
func (b *browser) closeStrays() {
	if b.creating > 0 {
		return
	}
	for _, id := range b.order {
		if b.tabs[id].Owner == "" {
			delete(b.tabs, id)
			b.order = remove(b.order, id)
			b.send("", "Target.closeTarget", map[string]any{"targetId": id}, nil)
		}
	}
}

func remove(list []string, id string) []string {
	out := list[:0:0]
	for _, v := range list {
		if v != id {
			out = append(out, v)
		}
	}
	return out
}

// tab is the page's, made on first sight. A window a page opens, as a sign-in
// often does, is its agent's too.
func (b *browser) tab(t targetInfo) *browserTab {
	tab := b.tabs[t.TargetID]
	if tab == nil {
		browserTabs++
		tab = &browserTab{ID: t.TargetID, URL: t.URL, Title: t.Title, seq: browserTabs}
		b.tabs[t.TargetID] = tab
		b.order = append(b.order, t.TargetID)
	}
	if opener := b.tabs[t.OpenerID]; opener != nil && tab.Owner == "" {
		tab.Owner, tab.Name = opener.Owner, opener.Name
		if h := b.holds[t.OpenerID]; h != nil {
			b.holds[t.TargetID] = h
		}
	}
	return tab
}

// create opens a tab for an agent. Each has a window of its own, since Chrome
// draws only the front tab of a window. Call with browserMu held.
func (b *browser) create(session string, params map[string]any, key, name string, then func(cdpMessage)) {
	params["newWindow"], params["background"] = true, true
	b.creating++
	b.send(session, "Target.createTarget", params, func(m cdpMessage) {
		var r struct{ TargetID string }
		if json.Unmarshal(m.Result, &r) == nil && r.TargetID != "" {
			t := b.tab(targetInfo{TargetID: r.TargetID})
			t.Owner, t.Name = key, name
		}
		b.creating--
		later := b.unowned
		b.unowned = nil
		for _, tell := range later {
			if !tell() {
				b.unowned = append(b.unowned, tell)
			}
		}
		b.closeStrays()
		then(m)
		tellViewers()
	})
}

// release gives a tab back to its agent, and the windows it opened, with what the
// agent asked meanwhile. That is also the answer to one that asked for a sign-in.
func (b *browser) release(tab string) {
	h := b.holds[tab]
	if h == nil {
		return
	}
	h.expiry.Stop()
	for id, other := range b.holds {
		if other == h {
			delete(b.holds, id)
			for _, a := range slices.Clone(b.asks) {
				if a.tab == id {
					b.settle(a.id, true)
				}
			}
		}
	}
	for a := range b.agents {
		var still []cdpMessage
		waiting := a.waiting
		a.waiting = nil
		for _, m := range waiting {
			if b.holds[a.tabOf(b, m)] != nil {
				still = append(still, m)
			} else {
				a.pass(b, m)
			}
		}
		a.waiting = still
	}
}

func (b *browser) settle(id string, ok bool) {
	for i, a := range b.asks {
		if a.id == id {
			a.done <- ok
			b.asks = append(b.asks[:i:i], b.asks[i+1:]...)
			return
		}
	}
}

// browserAgent is one agent's connection. It speaks the DevTools protocol, as
// Playwright's connectOverCDP does, and is shown its own tabs only.
type browserAgent struct {
	key, name string
	root      string
	conn      *websocket.Conn
	out       chan []byte
	once      sync.Once
	waiting   []cdpMessage // for tabs the person holds
}

func (a *browserAgent) hangUp() { a.once.Do(func() { close(a.out) }) }

func (a *browserAgent) tell(m cdpMessage) {
	if m.SessionID == a.root {
		m.SessionID = ""
	}
	data, _ := json.Marshal(m)
	defer func() { _ = recover() }() // it hung up
	select {
	case a.out <- data:
	default:
		a.hangUp()
	}
}

// tabOf is the tab a message is about, "" for the browser as a whole.
func (a *browserAgent) tabOf(b *browser, m cdpMessage) string {
	if s := b.sessions[m.SessionID]; s != nil && s.tab != "" {
		return s.tab
	}
	var p struct{ TargetID string }
	_ = json.Unmarshal(m.Params, &p)
	return p.TargetID
}

// pass sends an agent's message to Chrome.
func (a *browserAgent) pass(b *browser, m cdpMessage) {
	id, session := m.ID, m.SessionID
	answer := func(r cdpMessage) {
		r.ID, r.SessionID = id, session
		if r.Result == nil && r.Error == nil {
			r.Result = json.RawMessage("{}")
		}
		a.tell(r)
	}
	refuse := func(why string) {
		e, _ := json.Marshal(map[string]any{"code": -32000, "message": why})
		answer(cdpMessage{Error: e})
	}
	if t := b.tabs[a.tabOf(b, m)]; t != nil && t.Owner != a.key {
		refuse("this tab is not yours")
		return
	}
	switch m.Method {
	case "Browser.close", "Browser.crash", "Browser.crashGpuProcess":
		refuse("the browser is shared, and stays open")
		return
	case "Target.createTarget":
		params := map[string]any{}
		_ = json.Unmarshal(m.Params, &params)
		b.create(session, params, a.key, a.name, answer)
		return
	}
	b.send(session, m.Method, m.Params, answer)
}

// quiet reports what an agent is still told of a tab the person holds: enough
// to follow where it goes, and nothing of what is typed or sent there.
func quiet(method string) bool {
	return method != "Page.screencastFrame" && !strings.HasPrefix(method, "Page.javascriptDialog") && (strings.HasPrefix(method, "Page.") || strings.HasPrefix(method, "Target.") ||
		strings.HasPrefix(method, "Inspector.") || strings.HasPrefix(method, "Runtime.executionContext"))
}

func (a *browserAgent) event(b *browser, s *cdpSession, m cdpMessage) {
	if s.tab != "" && b.holds[s.tab] != nil && !quiet(m.Method) {
		var p struct{ RequestID string }
		_ = json.Unmarshal(m.Params, &p)
		switch m.Method {
		case "Fetch.requestPaused": // the agent would have let it go on
			b.send(s.id, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID}, nil)
		case "Fetch.authRequired":
			b.send(s.id, "Fetch.continueWithAuth", map[string]any{"requestId": p.RequestID,
				"authChallengeResponse": map[string]string{"response": "Default"}}, nil)
		}
		return
	}
	switch m.Method {
	case "Target.attachedToTarget":
		var p struct {
			SessionID  string
			TargetInfo targetInfo
		}
		_ = json.Unmarshal(m.Params, &p)
		if s.tab != "" {
			b.sessions[p.SessionID] = &cdpSession{id: p.SessionID, peer: a, tab: s.tab}
			break
		}
		tell := func() bool {
			page := p.TargetInfo.Type == "page" && p.TargetInfo.TargetID != b.front
			if page && b.tab(p.TargetInfo).Owner == "" && b.creating > 0 {
				return false
			}
			if page && b.tab(p.TargetInfo).Owner == a.key {
				b.sessions[p.SessionID] = &cdpSession{id: p.SessionID, peer: a, tab: p.TargetInfo.TargetID}
				a.tell(m)
			} else {
				// Playwright has new windows wait for its word; one behind a
				// noopener link goes on waiting for an agent that has left it.
				b.send(p.SessionID, "Runtime.runIfWaitingForDebugger", nil, nil)
				b.send(s.id, "Target.detachFromTarget", map[string]any{"sessionId": p.SessionID}, nil)
			}
			return true
		}
		if !tell() {
			b.unowned = append(b.unowned, tell)
		}
		return
	case "Target.detachedFromTarget":
		var p struct{ SessionID string }
		_ = json.Unmarshal(m.Params, &p)
		if b.sessions[p.SessionID] == nil {
			return
		}
		delete(b.sessions, p.SessionID)
	case "Target.targetCreated", "Target.targetInfoChanged":
		var p struct{ TargetInfo targetInfo }
		_ = json.Unmarshal(m.Params, &p)
		if t := b.tabs[p.TargetInfo.TargetID]; t == nil || t.Owner != a.key {
			return
		}
	}
	a.tell(m)
}

func (a *browserAgent) serve(b *browser) {
	r, err := b.call("", "Target.attachToBrowserTarget", nil)
	var root struct{ SessionID string }
	if err != nil || json.Unmarshal(r, &root) != nil {
		a.conn.Close()
		return
	}
	a.root = root.SessionID
	browserMu.Lock()
	b.sessions[a.root] = &cdpSession{id: a.root, peer: a}
	b.agents[a] = true
	browserMu.Unlock()
	go func() {
		for data := range a.out {
			a.conn.SetWriteDeadline(time.Now().Add(browserWriteWait))
			if a.conn.WriteMessage(websocket.TextMessage, data) != nil {
				break
			}
		}
		a.conn.Close()
	}()
	for {
		_, data, err := a.conn.ReadMessage()
		if err != nil {
			break
		}
		var m cdpMessage
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		browserMu.Lock()
		if m.SessionID == "" {
			m.SessionID = a.root
		}
		if s := b.sessions[m.SessionID]; s == nil || s.peer != a {
			a.tell(cdpMessage{ID: m.ID, SessionID: m.SessionID, Error: json.RawMessage(`{"code":-32001,"message":"Session with given id not found."}`)})
		} else if b.holds[a.tabOf(b, m)] != nil && m.Method != "Runtime.runIfWaitingForDebugger" { // a new window or frame waits for that to load
			a.waiting = append(a.waiting, m)
		} else {
			a.pass(b, m)
		}
		browserMu.Unlock()
	}
	browserMu.Lock()
	delete(b.agents, a)
	for id, s := range b.sessions {
		if s.peer == a {
			delete(b.sessions, id)
		}
	}
	b.send("", "Target.detachFromTarget", map[string]any{"sessionId": a.root}, nil)
	a.hangUp()
	browserMu.Unlock()
}
