package main

// The person's side of the browser: a page that shows a tab as pictures and,
// while they hold it, sends their taps and typing (ui/browser.js).

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// browserHoldFor is how long a tab stays the person's with no page open on it:
// a phone drops the page when they look up a code in another app.
const browserHoldFor = 5 * time.Minute

type browserViewer struct {
	key     string // the page's own, the same when it connects again
	conn    *websocket.Conn
	b       *browser // whose tab is shown
	out     chan viewerFrame
	once    sync.Once
	tab     string
	session string
	frames  map[string]bool // sessions of frames from other sites
	w, h    int
	looks   int           // the last tap or key that may have moved the focus
	field   *browserFocus // and where it was then, once told
}

type viewerFrame struct {
	kind int
	data []byte
}

func (v *browserViewer) hangUp() { v.once.Do(func() { close(v.out) }) }

func (v *browserViewer) push(kind int, data []byte) {
	defer func() { _ = recover() }() // it hung up
	select {
	case v.out <- viewerFrame{kind, data}:
	default:
		v.hangUp()
	}
}

func (v *browserViewer) tell(m map[string]any) {
	data, _ := json.Marshal(m)
	v.push(websocket.TextMessage, data)
}

// tellViewers sends every page the tabs, who has them and what is asked.
func tellViewers() {
	type tab struct {
		*browserTab
		Profile string `json:"profile"`
		Held    string `json:"held,omitempty"` // "you" or "other"
		Ask     string `json:"ask,omitempty"`
		Why     string `json:"why,omitempty"`
	}
	for v := range browserViewers {
		tabs := []tab{}
		for _, b := range browsers {
			for _, id := range b.order {
				t := tab{browserTab: b.tabs[id], Profile: b.profile}
				if h := b.holds[id]; h != nil {
					t.Held = "other"
					if h.key == v.key {
						t.Held = "you"
					}
				}
				for _, a := range b.asks {
					if a.tab == id {
						t.Ask, t.Why = a.id, a.why
					}
				}
				tabs = append(tabs, t)
			}
		}
		slices.SortFunc(tabs, func(a, b tab) int { return a.seq - b.seq })
		v.tell(map[string]any{"t": "tabs", "tabs": tabs, "tab": v.tab})
	}
}

// show turns the page to a tab.
func (v *browserViewer) show(tab string) {
	var b *browser
	for _, other := range browsers {
		if other.tabs[tab] != nil {
			b = other
		}
	}
	if b == nil || v.tab == tab && v.session != "" {
		return
	}
	v.leave()
	v.b, v.tab = b, tab
	b.send("", "Target.attachToTarget", map[string]any{"targetId": tab, "flatten": true}, func(m cdpMessage) {
		var r struct{ SessionID string }
		if json.Unmarshal(m.Result, &r) != nil || r.SessionID == "" {
			return
		}
		if v.tab != tab || !browserViewers[v] {
			b.send("", "Target.detachFromTarget", map[string]any{"sessionId": r.SessionID}, nil)
			return
		}
		v.session = r.SessionID
		b.sessions[v.session] = &cdpSession{id: v.session, peer: v, tab: tab}
		do := func(method string, params map[string]any) { b.send(v.session, method, params, nil) }
		do("Page.enable", nil)
		do("Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true})
		do("Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true})
		do("Page.startScreencast", map[string]any{"format": "jpeg", "quality": 70, "maxWidth": 1920, "maxHeight": 1920})
		b.named(tab)
	})
	tellViewers()
}

// named learns a tab's title, which Chrome does not tell of when it changes.
func (b *browser) named(tab string) {
	b.send("", "Target.getTargetInfo", map[string]any{"targetId": tab}, func(m cdpMessage) {
		var r struct{ TargetInfo targetInfo }
		if t := b.tabs[tab]; t != nil && json.Unmarshal(m.Result, &r) == nil && r.TargetInfo.TargetID != "" {
			t.Title, t.URL = r.TargetInfo.Title, r.TargetInfo.URL
			tellViewers()
		}
	})
}

func (v *browserViewer) leave() {
	if b := v.b; b != nil && v.session != "" {
		b.send("", "Target.detachFromTarget", map[string]any{"sessionId": v.session}, nil)
		delete(b.sessions, v.session)
		for id := range v.frames {
			delete(b.sessions, id)
		}
	}
	v.b, v.session, v.tab, v.frames, v.w = nil, "", "", map[string]bool{}, 0
}

func (v *browserViewer) event(b *browser, s *cdpSession, m cdpMessage) {
	switch m.Method {
	case "Page.screencastFrame":
		var p struct {
			Data      []byte
			SessionID int
			Metadata  struct{ DeviceWidth, DeviceHeight float64 }
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		if w, h := int(p.Metadata.DeviceWidth), int(p.Metadata.DeviceHeight); w != v.w || h != v.h {
			v.w, v.h = w, h
			v.tell(map[string]any{"t": "size", "w": w, "h": h})
		}
		// Its number goes first; the page sends it back once it is drawn, and
		// only then does Chrome send more.
		n := p.SessionID
		v.push(websocket.BinaryMessage, append([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, p.Data...))
	case "Page.loadEventFired":
		b.named(s.tab)
	case "Page.javascriptDialogOpening":
		var p struct{ Type, Message, DefaultPrompt string }
		_ = json.Unmarshal(m.Params, &p)
		v.tell(map[string]any{"t": "dialog", "type": p.Type, "message": p.Message, "text": p.DefaultPrompt})
	case "Page.javascriptDialogClosed":
		v.tell(map[string]any{"t": "dialog"})
	case "Target.attachedToTarget":
		var p struct{ SessionID string }
		_ = json.Unmarshal(m.Params, &p)
		b.sessions[p.SessionID] = &cdpSession{id: p.SessionID, peer: v, tab: s.tab}
		v.frames[p.SessionID] = true
		b.send(p.SessionID, "Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true}, nil)
	case "Target.detachedFromTarget":
		var p struct{ SessionID string }
		_ = json.Unmarshal(m.Params, &p)
		delete(b.sessions, p.SessionID)
		delete(v.frames, p.SessionID)
	}
}

func (b *browser) holder(v *browserViewer) bool {
	h := b.holds[v.tab]
	return h != nil && h.key == v.key
}

// jsFocused is the field that has the focus: its type, which says what keyboard
// it wants, and where it is. When that is in a frame of another site, it is the
// frame, whose own session has the rest.
const jsFocused = `(()=>{let e=document.activeElement,x=0,y=0,field;for(;;){if(e&&e.shadowRoot&&e.shadowRoot.activeElement)e=e.shadowRoot.activeElement;
else if(e&&e.tagName=='IFRAME'){const r=e.getBoundingClientRect();x+=r.x;y+=r.y;try{e=e.contentDocument.activeElement}catch(_){return {frame:true,x,y}}}else break}
if(!e||e.readOnly||e.disabled)return null;
if(e.isContentEditable||e.tagName=='TEXTAREA')field='text';
else if(e.tagName!='INPUT'||/^(button|submit|reset|checkbox|radio|range|color|file|image|hidden)$/.test(e.type))return null;
else field=e.inputMode=='numeric'||e.autocomplete=='one-time-code'?'numeric':e.type;
const r=e.getBoundingClientRect();return {field,x:x+r.x,y:y+r.y,w:r.width,h:r.height}})()`

// jsFirstField is where a phone looks first: the middle of the first box to fill in.
const jsFirstField = `(()=>{for(const e of document.querySelectorAll('input,textarea,iframe')){const r=e.getBoundingClientRect();
if(r.width>60&&r.height>12&&r.top>=0&&r.bottom<=innerHeight&&!/^(checkbox|radio|button|submit|hidden)$/.test(e.type)&&e.checkVisibility())return [r.x+r.width/2,r.y+r.height/2]}})()`

// jsSelect is the list under a point, which Chrome would open outside the page
// where no picture shows it.
const jsSelect = `(x,y)=>{let d=document,e;for(;;){e=d.elementFromPoint(x,y);if(e&&e.tagName=='IFRAME'){const r=e.getBoundingClientRect();try{if(e.contentDocument){d=e.contentDocument;x-=r.x;y-=r.y;continue}}catch(_){}}break}
return e&&e.closest&&e.closest('select')}`

func evaluate(js string) map[string]any {
	return map[string]any{"expression": js, "returnByValue": true}
}

func evaluated(m cdpMessage, v any) {
	var r struct {
		Result struct{ Value json.RawMessage }
	}
	_ = json.Unmarshal(m.Result, &r)
	_ = json.Unmarshal(r.Result.Value, v)
}

type browserFocus struct {
	Field      string
	Frame      bool
	X, Y, W, H float64
}

type viewerInput struct {
	T       string
	ID      string
	OK      bool
	N       int
	X, Y    float64
	DX, DY  float64
	Type    string
	Button  string
	Buttons int
	Mods    int
	Text    string
	Key     string
	Code    string
	VK      int
	Index   int
}

func (v *browserViewer) handle(in viewerInput) {
	if in.T == "tab" {
		v.show(in.ID)
		return
	}
	b := v.b
	if b == nil {
		return
	}
	switch in.T {
	case "drawn":
		if v.session != "" {
			b.send(v.session, "Page.screencastFrameAck", map[string]any{"sessionId": in.N}, nil)
		}
		return
	case "take":
		if b.tabs[v.tab] == nil {
			return
		}
		if h := b.holds[v.tab]; h != nil {
			h.expiry.Stop()
		}
		tab := v.tab
		h := &browserHold{key: v.key, from: tab}
		h.expiry = time.AfterFunc(browserHoldFor, func() { b.lapse(tab, h) })
		b.holds[tab] = h
		tellViewers()
		b.send(v.session, "Runtime.evaluate", evaluate(jsFirstField), func(m cdpMessage) {
			var at []float64
			if evaluated(m, &at); len(at) == 2 {
				v.tell(map[string]any{"t": "aim", "x": at[0], "y": at[1]})
			}
		})
		return
	case "release":
		if b.holder(v) {
			b.release(v.tab)
			tellViewers()
		}
		return
	case "answer":
		tab := ""
		for _, a := range b.asks {
			if a.id == in.ID {
				tab = a.tab
			}
		}
		if h := b.holds[tab]; h != nil && h.key == v.key {
			b.release(tab)
		}
		b.settle(in.ID, in.OK)
		tellViewers()
		return
	}
	if !b.holder(v) || v.session == "" {
		return
	}
	b.holds[v.tab].expiry.Reset(browserHoldFor)
	do := func(method string, params map[string]any) { b.send(v.session, method, params, nil) }
	mouse := func(kind string, n int) {
		do("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": in.X, "y": in.Y, "button": cmp.Or(in.Button, "none"),
			"buttons": in.Buttons, "clickCount": n, "modifiers": in.Mods})
	}
	switch in.T {
	case "tap":
		point, _ := json.Marshal([]float64{in.X, in.Y})
		js := `(p=>{const s=(` + jsSelect + `)(...p);return s&&!s.disabled?{options:[...s.options].map(o=>o.label),index:s.selectedIndex}:null})(` + string(point) + `)`
		b.send(v.session, "Runtime.evaluate", evaluate(js), func(m cdpMessage) {
			var list *struct {
				Options []string `json:"options"`
				Index   int      `json:"index"`
			}
			evaluated(m, &list)
			if list != nil {
				v.tell(map[string]any{"t": "list", "x": in.X, "y": in.Y, "options": list.Options, "index": list.Index})
				return
			}
			in.Button = cmp.Or(in.Button, "left")
			in.Buttons = 0
			mouse("mouseMoved", 0)
			for n := 1; n <= max(in.N, 1); n++ {
				mouse("mousePressed", n)
				mouse("mouseReleased", n)
			}
			v.follow()
		})
	case "pick":
		where, _ := json.Marshal([]float64{in.X, in.Y})
		index, _ := json.Marshal(in.Index)
		do("Runtime.evaluate", evaluate(`(p=>{const s=(`+jsSelect+`)(...p);if(s){s.focus();s.selectedIndex=`+string(index)+
			`;s.dispatchEvent(new Event('input',{bubbles:true}));s.dispatchEvent(new Event('change',{bubbles:true}))}})(`+string(where)+`)`))
	case "mouse":
		if slices.Contains([]string{"mouseMoved", "mousePressed", "mouseReleased"}, in.Type) {
			mouse(in.Type, in.N)
		}
	case "wheel":
		do("Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": in.X, "y": in.Y, "deltaX": in.DX, "deltaY": in.DY, "modifiers": in.Mods})
	case "text":
		do("Input.insertText", map[string]any{"text": in.Text})
	case "key":
		p := map[string]any{"type": "rawKeyDown", "key": in.Key, "code": in.Code, "windowsVirtualKeyCode": in.VK, "modifiers": in.Mods}
		if in.Text != "" {
			p["type"], p["text"] = "keyDown", in.Text
		}
		if c := map[string]string{"a": "selectAll", "z": "undo", "x": "cut", "c": "copy", "v": "paste"}[strings.ToLower(in.Key)]; c != "" && in.Mods&6 != 0 {
			p["commands"] = []string{c}
		}
		do("Input.dispatchKeyEvent", p)
		do("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": in.Key, "code": in.Code, "windowsVirtualKeyCode": in.VK, "modifiers": in.Mods})
		if in.Key == "Tab" || in.Key == "Enter" {
			v.follow()
		}
	case "dialog":
		do("Page.handleJavaScriptDialog", map[string]any{"accept": in.OK, "promptText": in.Text})
	case "reload":
		do("Page.reload", nil)
	case "back", "forward":
		b.send(v.session, "Page.getNavigationHistory", nil, func(m cdpMessage) {
			var h struct {
				CurrentIndex int
				Entries      []struct{ ID int }
			}
			_ = json.Unmarshal(m.Result, &h)
			to := h.CurrentIndex - 1
			if in.T == "forward" {
				to += 2
			}
			if to >= 0 && to < len(h.Entries) {
				do("Page.navigateToHistoryEntry", map[string]any{"entryId": h.Entries[to].ID})
			}
		})
	case "go":
		if u, err := webAddress(in.Text); err == nil {
			do("Page.navigate", map[string]any{"url": u})
		}
	}
}

// follow tells the page where the focus goes after a tap or a key. A site may
// move it a while later, as between an email and its password.
func (v *browserViewer) follow() {
	v.looks++
	look := v.looks
	v.field = nil
	for _, after := range []time.Duration{120 * time.Millisecond, 500 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second} {
		time.AfterFunc(after, func() { v.sayFocus(look) })
	}
}

// sayFocus tells the page whether to open the keyboard. A sign-in is often a
// frame of another site, which only its own session can look into.
func (v *browserViewer) sayFocus(look int) {
	browserMu.Lock()
	defer browserMu.Unlock()
	b := v.b
	if b == nil || v.session == "" || look != v.looks {
		return
	}
	sessions := []string{v.session}
	for id := range v.frames {
		sessions = append(sessions, id)
	}
	left := len(sessions)
	var field, frame browserFocus
	for _, s := range sessions {
		b.send(s, "Runtime.evaluate", evaluate(jsFocused), func(m cdpMessage) {
			var f browserFocus
			if evaluated(m, &f); f.Field != "" {
				field = f
			} else if f.Frame {
				frame = f
			}
			if left--; left == 0 && look == v.looks {
				if v.field != nil && (field.Field == "" || field == *v.field) {
					return
				}
				v.field = &field
				v.tell(map[string]any{"t": "focus", "field": field.Field, "x": field.X + frame.X, "y": field.Y + frame.Y, "w": field.W, "h": field.H})
			}
		})
	}
}

// lapse ends a hold that nobody has used for a while. An open question keeps it:
// the agent waits for the answer anyway.
func (b *browser) lapse(tab string, h *browserHold) {
	browserMu.Lock()
	defer browserMu.Unlock()
	if b.holds[tab] != h {
		return
	}
	for _, a := range b.asks {
		if a.tab == tab {
			h.expiry.Reset(browserHoldFor)
			return
		}
	}
	b.release(tab)
	tellViewers()
}

func webAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err == nil && (u.Scheme != "http" && u.Scheme != "https" || u.Host == "") {
		err = &url.Error{Op: "open", URL: s, Err: http.ErrNotSupported}
	}
	return s, err
}

func (v *browserViewer) serve() {
	armReadDeadline(v.conn)
	v.conn.SetReadLimit(wsMaxMessageSize)
	go func() {
		ping := time.NewTicker(wsPingInterval)
		defer ping.Stop()
		defer v.conn.Close()
		for {
			var err error
			select {
			case f, ok := <-v.out:
				if !ok {
					return
				}
				v.conn.SetWriteDeadline(time.Now().Add(browserWriteWait))
				err = v.conn.WriteMessage(f.kind, f.data)
			case <-ping.C:
				err = v.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(browserWriteWait))
			}
			if err != nil {
				return
			}
		}
	}()
	browserMu.Lock()
	browserViewers[v] = true
	tellViewers()
	browserMu.Unlock()
	for {
		var in viewerInput
		_, data, err := v.conn.ReadMessage()
		if err != nil {
			break
		}
		if json.Unmarshal(data, &in) != nil {
			continue
		}
		browserMu.Lock()
		v.handle(in)
		browserMu.Unlock()
	}
	browserMu.Lock()
	v.leave()
	delete(browserViewers, v)
	v.hangUp()
	browserMu.Unlock()
}

// askLogin puts a page in front of the person, and waits for their word.
func (b *browser) askLogin(r *http.Request, address, why, key, name string) (ok bool, at string, err error) {
	u, _ := url.Parse(address)
	browserMu.Lock()
	tab := ""
	for _, id := range b.order { // the agent may be on that site already
		if at, err := url.Parse(b.tabs[id].URL); err == nil && b.tabs[id].Owner == key && at.Host == u.Host {
			tab = id
		}
	}
	made := make(chan string, 1)
	if tab == "" {
		b.create("", map[string]any{"url": address}, key, name, func(m cdpMessage) {
			var r struct{ TargetID string }
			_ = json.Unmarshal(m.Result, &r)
			made <- r.TargetID
		})
	} else {
		made <- tab
	}
	browserMu.Unlock()
	tab = <-made
	browserMu.Lock()
	if b.tabs[tab] == nil {
		browserMu.Unlock()
		return false, "", http.ErrServerClosed
	}
	a := &browserAsk{id: generateID(), tab: tab, why: why, done: make(chan bool, 1)}
	b.asks = append(b.asks, a)
	tellViewers()
	browserMu.Unlock()
	select {
	case ok = <-a.done:
	case <-r.Context().Done():
		err = r.Context().Err()
	}
	browserMu.Lock()
	defer browserMu.Unlock()
	b.settle(a.id, false)
	if ok {
		if err := noteSignIn(b.profile, u.Hostname()); err != nil {
			log.Printf("browser: %v", err)
		}
	}
	if t := b.tabs[tab]; t != nil {
		at = t.URL
	}
	tellViewers()
	return ok, at, err
}

func registerBrowserRoutes(mux *http.ServeMux) {
	open := func(w http.ResponseWriter, profile string) *browser {
		b, err := openBrowser(cmp.Or(profile, sharedProfile))
		if errors.Is(err, errNoProfile) {
			http.Error(w, err.Error(), http.StatusNotFound)
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
		}
		return b
	}
	mux.HandleFunc("GET /browser", serveUIPage)
	mux.HandleFunc("GET /api/browser", func(w http.ResponseWriter, r *http.Request) {
		_, err := browserProgram()
		jsonResponse(w, map[string]bool{"available": err == nil})
	})
	mux.HandleFunc("GET /ws/browser/agent", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("as")
		if !isValidID(key) {
			http.Error(w, "say who you are: termulaa browser connect", http.StatusBadRequest)
			return
		}
		b := open(w, r.URL.Query().Get("profile"))
		if b == nil {
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		(&browserAgent{key: key, name: cmp.Or(r.URL.Query().Get("name"), key), conn: conn, out: make(chan []byte, 8192)}).serve(b)
	})
	mux.HandleFunc("GET /ws/browser/view", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("as")
		if !isValidID(key) {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		(&browserViewer{key: key, conn: conn, out: make(chan viewerFrame, 256), frames: map[string]bool{}}).serve()
	})
	mux.HandleFunc("POST /api/browser/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ URL, Why, As, Name, Profile string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil || !isValidID(in.As) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		address, err := webAddress(in.URL)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		b := open(w, in.Profile)
		if b == nil {
			return
		}
		ok, at, err := b.askLogin(r, address, in.Why, in.As, cmp.Or(in.Name, in.As))
		if err != nil {
			http.Error(w, "the browser closed", http.StatusServiceUnavailable)
			return
		}
		jsonResponse(w, map[string]any{"ok": ok, "url": at})
	})
}
