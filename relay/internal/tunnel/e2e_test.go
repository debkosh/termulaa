package tunnel

// End-to-end test of the rendezvous: a real HTTP server running the tunnel
// handler, a fake agent (WebSocket + smux.Server, spliced to a local backend
// exactly like termulaa -rc), and a viewer driving both a plain HTTP request
// and a WebSocket upgrade through the proxy. The backend asserts it received
// LOOPBACK Host/Origin values — the property that lets an unmodified termulaa
// accept proxied traffic.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xtaci/smux"
)

const (
	testUserID = "user-1"
	testURL    = "https://relay.example"

	// testRelayCSP stands in for the relay's own CSP (no 'unsafe-inline' — it
	// would break termulaa's UI if it reached proxied responses).
	testRelayCSP = "default-src 'self'; script-src 'self' 'unsafe-eval'"

	// testUserHeader lets a request impersonate a different signed-in
	// user in the rig's auth stub.
	testUserHeader = "X-Test-User"
)

type rig struct {
	t       *testing.T
	handler *Handler
	server  *httptest.Server
	key     []byte
	authed  atomic.Bool
	paired  atomic.Pointer[bool] // the viewer is a phone, still paired or not
}

// newRig assembles the tunnel handler as the server does: terminals
// are routed OUTSIDE the security-header middleware, which stamps the relay's CSP
// on everything that flows through the normal mux.
func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, key: []byte("e2e-secret")}
	r.authed.Store(true)
	auth := func(w http.ResponseWriter, req *http.Request) (string, bool) {
		if !r.authed.Load() {
			return "", false
		}
		if uid := req.Header.Get(testUserHeader); uid != "" {
			return uid, true
		}
		return testUserID, true
	}
	r.handler = New(r.key, Site{URL: testURL, User: auth,
		Paired: func(*http.Request) func() bool {
			if r.paired.Load() == nil {
				return nil
			}
			return func() bool { return *r.paired.Load() }
		},
		Header: func(_ *http.Request, machine string) string { return "<header>" + machine + "</header>" },
		Seen:   func(AgentID, AgentInfo) {}})
	mux := http.NewServeMux()
	r.handler.Mount(mux)
	// Stand-in for the relay's own routes: they must stay reachable on the
	// main host and must NOT be reachable through the viewer surface.
	mux.HandleFunc("/api/tabs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("relay-own-api"))
	})
	withHeaders := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Security-Policy", testRelayCSP)
		w.Header().Set("X-Frame-Options", "DENY")
		mux.ServeHTTP(w, req)
	})
	r.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, TerminalPrefix) {
			r.handler.ServeTerminal(w, req)
			return
		}
		withHeaders(w, req)
	}))
	t.Cleanup(r.server.Close)
	return r
}

func (r *rig) mintToken() string {
	r.t.Helper()
	token, _, err := MintToken(r.key, testUserID, "e2e", time.Hour)
	if err != nil {
		r.t.Fatalf("mint: %v", err)
	}
	return token
}

// viewerRequest sends an HTTP request addressed to the view host (or any
// other host) through the test server, without following redirects.
func (r *rig) request(host, path string, mutate func(*http.Request)) *http.Response {
	r.t.Helper()
	req, err := http.NewRequest(http.MethodGet, r.server.URL+path, nil)
	if err != nil {
		r.t.Fatalf("new request: %v", err)
	}
	req.Host = host
	if mutate != nil {
		mutate(req)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		r.t.Fatalf("request %s%s: %v", host, path, err)
	}
	return resp
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

// --- fake termulaa backend ----------------------------------------------

// backend is the loopback HTTP+WebSocket server standing in for termulaa. It
// enforces termulaa's actual guard: loopback-only Host and Origin.
type backend struct {
	t      *testing.T
	server *httptest.Server
	port   string
	addr   string
}

func startBackend(t *testing.T) *backend {
	t.Helper()
	b := &backend{t: t}
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && u.Hostname() == "localhost"
	}}
	mux := http.NewServeMux()
	guard := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			// termulaa's DNS-rebinding stance: reject any non-loopback Host.
			if r.Host != "localhost:"+b.port {
				t.Errorf("backend saw non-loopback Host %q", r.Host)
				http.Error(w, "misdirected", http.StatusMisdirectedRequest)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://localhost:"+b.port {
				t.Errorf("backend saw non-loopback Origin %q", origin)
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			if got := r.Header.Get("X-Forwarded-Host"); got != "" {
				t.Errorf("X-Forwarded-Host leaked to backend: %q", got)
			}
			if got := r.Header.Get("X-Forwarded-Proto"); got != "" {
				t.Errorf("X-Forwarded-Proto leaked to backend: %q", got)
			}
			next(w, r)
		}
	}
	mux.HandleFunc("/api/hello", guard(func(w http.ResponseWriter, r *http.Request) {
		// A machine that tries to be a page of the relay's.
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Security-Policy", "script-src *")
		w.Header().Set("Set-Cookie", "session=mine")
		_, _ = fmt.Fprintf(w, "hello from termulaa via %s", r.Host)
	}))
	mux.HandleFunc("/api/tabs", guard(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("termulaa-tabs"))
	}))
	mux.HandleFunc("/api/echo-req", guard(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"path":    r.URL.Path,
			"prefix":  r.Header.Get("X-Forwarded-Prefix"),
			"cookies": len(r.Cookies()),
		})
	}))
	mux.HandleFunc("/hidden", func(http.ResponseWriter, *http.Request) { t.Error("the machine was asked for /hidden") })
	mux.HandleFunc("/ws/echo", guard(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("backend upgrade: %v", err)
			return
		}
		defer ws.Close()
		for {
			mt, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if err := ws.WriteMessage(mt, msg); err != nil {
				return
			}
		}
	}))
	b.server = httptest.NewServer(mux)
	t.Cleanup(b.server.Close)
	b.addr = strings.TrimPrefix(b.server.URL, "http://")
	_, b.port, _ = net.SplitHostPort(b.addr)
	return b
}

// --- fake agent ----------------------------------------------------------

// agent mimics termulaa -rc: a pool of outbound WebSocket tunnels, each an
// smux.Server whose accepted streams are spliced byte-for-byte to the local
// backend. It parses no HTTP. Every tunnel of one agent carries the same
// per-process instance id.
type agent struct {
	t        *testing.T
	instance string
	mu       sync.Mutex
	conns    []*websocket.Conn
}

func newInstance(t *testing.T) string {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(b[:])
}

// dialTunnel performs one agent handshake with the rendezvous.
func dialTunnel(r *rig, token, rawQuery string) (*websocket.Conn, *http.Response, error) {
	wsBase := "ws" + strings.TrimPrefix(r.server.URL, "http")
	header := http.Header{"Authorization": {"Bearer " + token}}
	return websocket.DefaultDialer.Dial(wsBase+"/rc/tunnel?"+rawQuery, header)
}

func tunnelQuery(label, instance string, session int, port string, takeover bool) string {
	q := url.Values{
		"agent":   {label},
		"session": {strconv.Itoa(session)},
		"port":    {port},
	}
	if instance != "" {
		q.Set("instance", instance)
	}
	if takeover {
		q.Set("takeover", "1")
	}
	return q.Encode()
}

func startAgent(t *testing.T, r *rig, token string, backendAddr, backendPort string, tunnels int) *agent {
	t.Helper()
	a := &agent{t: t, instance: newInstance(t)}
	for i := 0; i < tunnels; i++ {
		ws, resp, err := dialTunnel(r, token, tunnelQuery("e2e-box", a.instance, i, backendPort, false))
		if err != nil {
			t.Fatalf("agent dial tunnel %d: %v (resp=%v)", i, err, resp)
		}
		a.mu.Lock()
		a.conns = append(a.conns, ws)
		a.mu.Unlock()
		sess, err := smux.Server(newWSConn(ws), muxConfig())
		if err != nil {
			t.Fatalf("agent smux %d: %v", i, err)
		}
		go func() {
			for {
				stream, err := sess.AcceptStream()
				if err != nil {
					return
				}
				go splice(stream, backendAddr)
			}
		}()
	}
	t.Cleanup(a.close)
	// The handler registers the tunnel after the upgrade returns; wait for
	// the pool to be fully visible.
	waitFor(t, func() bool { return r.handler.hub.Tunnels(TokenAgentID(token)) == tunnels },
		"agent pool registration")
	return a
}

// splice is the agent's whole data plane: dial loopback, pump bytes.
func splice(stream net.Conn, backendAddr string) {
	local, err := net.Dial("tcp", backendAddr)
	if err != nil {
		_ = stream.Close()
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(local, stream); done <- struct{}{} }()
	go func() { _, _ = io.Copy(stream, local); done <- struct{}{} }()
	<-done
	_ = stream.Close()
	_ = local.Close()
}

// killTunnel severs one pooled connection abruptly, as a network drop would.
func (a *agent) killTunnel(i int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_ = a.conns[i].UnderlyingConn().Close()
}

func (a *agent) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, ws := range a.conns {
		_ = ws.Close()
	}
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// --- the tests -----------------------------------------------------------

// TestPoolSurvivesLostTunnels: with tunnels of its pool gone, a machine is
// still served, and the list says how many it has left.
func TestPoolSurvivesLostTunnels(t *testing.T) {
	r := newRig(t)
	b := startBackend(t)
	token := r.mintToken()
	host := r.server.Listener.Addr().String()
	base := TerminalPrefix + string(TokenAgentID(token))
	a := startAgent(t, r, token, b.addr, b.port, 3)

	echoOnce := func() {
		ws, resp2, err := websocket.DefaultDialer.Dial("ws://"+host+base+"/ws/echo", http.Header{"Origin": {"http://" + host}})
		if err != nil {
			t.Fatalf("viewer websocket dial: %v (resp=%v)", err, resp2)
		}
		defer ws.Close()
		if err := ws.WriteMessage(websocket.TextMessage, []byte("ping over tunnel")); err != nil {
			t.Fatalf("ws write: %v", err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, msg, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("ws read: %v", err)
		}
		if string(msg) != "ping over tunnel" {
			t.Errorf("echo = %q", msg)
		}
	}
	echoOnce()

	// Multi-tunnel pool resilience: kill members one at a time; the pool at
	// reduced strength must keep serving both HTTP and WebSocket traffic.
	id := TokenAgentID(token)
	for _, kill := range []int{0, 1} {
		a.killTunnel(kill)
		waitFor(t, func() bool { return r.handler.hub.Tunnels(id) == 2-kill },
			"dead tunnel reaped")
		resp := r.request(host, base+"/api/hello", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET after killing tunnel %d: status %d", kill, resp.StatusCode)
		}
		resp.Body.Close()
		echoOnce()
	}

	// Live status: the page API reports the surviving pool truthfully.
	resp := r.request(host, "/rc/api/agents", nil)
	var status struct {
		Agents []struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Tunnels int    `json:"tunnels"`
		} `json:"agents"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("agents api decode: %v", err)
	}
	resp.Body.Close()
	if len(status.Agents) != 1 || status.Agents[0].Tunnels != 1 ||
		status.Agents[0].Label != "e2e-box" || status.Agents[0].ID != shortID(id) {
		t.Errorf("agents api = %+v, want one agent with 1 tunnel up", status)
	}
}

func TestTunnelHandshakeAuth(t *testing.T) {
	r := newRig(t)
	wsBase := "ws" + strings.TrimPrefix(r.server.URL, "http")

	expired := craftToken(r.key, Claims{UserID: "user-1", Label: "laptop", ExpiresAt: time.Now().Add(-time.Hour).Unix()})
	cases := []struct {
		name    string
		url     string
		header  http.Header
		want    int
		refused string
	}{
		{"no token", wsBase + "/rc/tunnel?port=1234", nil, http.StatusUnauthorized, ""},
		{"garbage token", wsBase + "/rc/tunnel?port=1234",
			http.Header{"Authorization": {"Bearer garbage"}}, http.StatusUnauthorized, "invalid"},
		{"expired token", wsBase + "/rc/tunnel?port=1234",
			http.Header{"Authorization": {"Bearer " + expired}}, http.StatusUnauthorized, "expired"},
		{"missing port", wsBase + "/rc/tunnel",
			http.Header{"Authorization": {"Bearer " + r.mintToken()}}, http.StatusBadRequest, ""},
		{"bad port", wsBase + "/rc/tunnel?port=70000",
			http.Header{"Authorization": {"Bearer " + r.mintToken()}}, http.StatusBadRequest, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, resp, err := websocket.DefaultDialer.Dial(tc.url, tc.header)
			if err == nil {
				t.Fatal("handshake unexpectedly succeeded")
			}
			if resp == nil || resp.StatusCode != tc.want {
				t.Fatalf("status = %v, want %d", resp, tc.want)
			}
			if got := resp.Header.Get("Termulaa-Refused"); got != tc.refused {
				t.Errorf("Termulaa-Refused = %q, want %q", got, tc.refused)
			}
		})
	}
}

func TestMintAPI(t *testing.T) {
	r := newRig(t)
	mainHost := r.server.Listener.Addr().String()

	mint := func(bodyJSON string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, r.server.URL+"/rc/api/tokens",
			strings.NewReader(bodyJSON))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Host = mainHost
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("mint request: %v", err)
		}
		return resp
	}

	resp := mint(`{"label":"my laptop","ttl":45}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mint status = %d", resp.StatusCode)
	}
	var minted struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatalf("mint decode: %v", err)
	}
	resp.Body.Close()
	claims, err := ParseToken(r.key, minted.Token)
	if err != nil {
		t.Fatalf("minted token does not verify: %v", err)
	}
	if claims.UserID != testUserID || claims.Label != "my laptop" {
		t.Errorf("claims = %+v", claims)
	}
	expires, err := time.Parse(time.RFC3339, minted.ExpiresAt)
	if err != nil {
		t.Fatalf("expires_at %q: %v", minted.ExpiresAt, err)
	}
	if got := time.Until(expires); got < 44*24*time.Hour || got > 46*24*time.Hour {
		t.Errorf("ttl 45 days: expiry %v away", got.Round(time.Hour))
	}

	// A pairing meant to outlive routine expiry is honoured rather than
	// clamped back to a few months.
	resp = mint(`{"ttl":10000}`)
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatalf("long mint decode: %v", err)
	}
	resp.Body.Close()
	expires, _ = time.Parse(time.RFC3339, minted.ExpiresAt)
	if got := time.Until(expires); got < 9999*24*time.Hour {
		t.Errorf("ttl 10000 days was clamped: expiry %v away", got.Round(time.Hour))
	}

	// Beyond the cap it is still clamped.
	resp = mint(`{"ttl":99999}`)
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatalf("clamped mint decode: %v", err)
	}
	resp.Body.Close()
	expires, _ = time.Parse(time.RFC3339, minted.ExpiresAt)
	if got := time.Until(expires); got > MaxTokenTTL+24*time.Hour {
		t.Errorf("ttl 99999 days not clamped: expiry %v away", got.Round(time.Hour))
	}

	// Unauthenticated requests are refused.
	r.authed.Store(false)
	resp = mint(`{}`)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated mint status = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// TestManagementPage: /rc, which the agent prints, leads to the machines.
func TestManagementPage(t *testing.T) {
	r := newRig(t)
	mainHost := r.server.Listener.Addr().String()

	resp := r.request(mainHost, "/rc", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("/rc status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != testURL+"/terminals" {
		t.Errorf("/rc Location = %q, want %q", loc, testURL+"/terminals")
	}

	// The redirect itself needs no login — the page does.
	r.authed.Store(false)
	resp = r.request(mainHost, "/rc", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("unauthenticated /rc status = %d, want 302", resp.StatusCode)
	}

	// The JSON APIs behind the SPA page stay authenticated.
	resp = r.request(mainHost, "/rc/api/agents", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated agents api = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// TestEndToEnd drives a terminal at /rc/t/<agentID>/: the viewer's credential
// is their session, and only the agent's owner gets through.
func TestEndToEnd(t *testing.T) {
	r := newRig(t)
	b := startBackend(t)
	token := r.mintToken()
	startAgent(t, r, token, b.addr, b.port, 2)

	mainHost := r.server.Listener.Addr().String()
	id := string(TokenAgentID(token))
	base := TerminalPrefix + id

	// Missing trailing slash: canonical redirect so the page's <base>
	// resolves correctly.
	resp := r.request(mainHost, base, nil)
	if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != base+"/" {
		t.Errorf("no-slash redirect = %d %q, want 301 to %s/", resp.StatusCode, resp.Header.Get("Location"), base)
	}
	resp.Body.Close()

	// The pages are the relay's own, and a path that looks like the machine's
	// and is not does not reach it.
	for path, want := range map[string]string{
		"/": "<header>e2e-box</header>", "/settings": "<header>e2e-box</header>",
		"/tab/abc": `<base href="` + base + `/">`, "/app.js": "terminal-container",
	} {
		resp = r.request(mainHost, base+path, nil)
		if got := body(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(got, want) {
			t.Errorf("GET %s = %d, without %q", path, resp.StatusCode, want)
		}
	}
	for _, path := range []string{"/health", "/api", "/api/../hidden", "/ws/../hidden", "/api/%2e%2e/hidden"} {
		if resp = r.request(mainHost, base+path, nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, resp.StatusCode)
		}
		resp.Body.Close()
	}

	// Proxied HTTP: stripped path, loopback Host, and nothing that lets the
	// answer act as a page here.
	resp = r.request(mainHost, base+"/api/hello", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("proxied GET status = %d", resp.StatusCode)
	}
	if got := resp.Header.Values("Content-Security-Policy"); len(got) != 1 || got[0] != "default-src 'none'; sandbox" || resp.Header.Get("Set-Cookie") != "" {
		t.Errorf("proxied headers = %v", resp.Header)
	}
	if got := body(t, resp); got != "hello from termulaa via localhost:"+b.port {
		t.Errorf("proxied GET body = %q", got)
	}

	// The backend sees the STRIPPED path and none of the relay's cookies — the
	// session must never reach the agent's machine. The hostile same-name Origin is rewritten to
	// loopback by the Director (asserted inside the backend's guard).
	resp = r.request(mainHost, base+"/api/echo-req", func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "memd_session", Value: "secret-login"})
		req.Header.Set("Origin", "http://"+mainHost)
		req.Header.Set("X-Forwarded-Prefix", "/attacker/injected")
	})
	var echo struct {
		Path    string `json:"path"`
		Prefix  string `json:"prefix"`
		Cookies int    `json:"cookies"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&echo); err != nil {
		t.Fatalf("echo-req decode: %v", err)
	}
	resp.Body.Close()
	if echo.Path != "/api/echo-req" {
		t.Errorf("backend path = %q, want the prefix stripped", echo.Path)
	}
	if echo.Prefix != "" {
		t.Errorf("backend X-Forwarded-Prefix = %q, want none", echo.Prefix)
	}
	if echo.Cookies != 0 {
		t.Errorf("backend saw %d cookies, want 0 (the session must not leak)", echo.Cookies)
	}

	// WebSocket upgrade through the path proxy, with the browser's real
	// same-origin Origin header.
	dialer := websocket.Dialer{NetDial: func(network, addr string) (net.Conn, error) {
		return net.Dial("tcp", r.server.Listener.Addr().String())
	}}
	header := http.Header{"Origin": {"http://" + mainHost}}
	ws, resp2, err := dialer.Dial("ws://"+mainHost+base+"/ws/echo", header)
	if err != nil {
		t.Fatalf("viewer websocket dial: %v (resp=%v)", err, resp2)
	}
	if err := ws.WriteMessage(websocket.TextMessage, []byte("ping over path tunnel")); err != nil {
		t.Fatalf("ws write: %v", err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("ws read: %v", err)
	}
	if string(msg) != "ping over path tunnel" {
		t.Errorf("echo = %q", msg)
	}
	ws.Close()

	// Cross-origin browser requests must never reach the shell: termulaa's
	// own Origin check is neutralized by the loopback rewrite, so the relay
	// enforces same-origin before proxying.
	resp = r.request(mainHost, base+"/api/hello", func(req *http.Request) {
		req.Header.Set("Origin", "https://evil.example")
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin GET = %d, want 403", resp.StatusCode)
	}
	resp.Body.Close()

	// A different logged-in user does not reach this agent — and cannot even
	// confirm it exists.
	resp = r.request(mainHost, base+"/api/hello", func(req *http.Request) {
		req.Header.Set(testUserHeader, "user-2")
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("other user's GET = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()

	// No session, no terminal.
	r.authed.Store(false)
	resp = r.request(mainHost, base+"/api/hello", nil)
	got := body(t, resp)
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(got, "https://relay.example/auth/login?return_to="+url.QueryEscape(base+"/api/hello")) {
		t.Errorf("unauthenticated GET = %d %q, want the 401 sign-in page", resp.StatusCode, got)
	}
	r.authed.Store(true)

	// Malformed agent ids never reach the proxy.
	for _, p := range []string{"/rc/t/zzzz/", "/rc/t/" + strings.ToUpper(id) + "/", "/rc/t//hello"} {
		resp = r.request(mainHost, p, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, resp.StatusCode)
		}
		resp.Body.Close()
	}

	// A valid id whose agent never connected: honest offline page.
	otherID := string(TokenAgentID(r.mintToken()))
	resp = r.request(mainHost, TerminalPrefix+otherID+"/", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("offline agent = %d, want 503", resp.StatusCode)
	}
	resp.Body.Close()

	// the relay's own routes carry its own headers.
	resp = r.request(mainHost, "/api/tabs", nil)
	if got := resp.Header.Get("Content-Security-Policy"); got != testRelayCSP {
		t.Errorf("relay route CSP = %q, want its own", got)
	}
	if got := body(t, resp); got != "relay-own-api" {
		t.Errorf("main-host /api/tabs = %q, want the relay's own handler", got)
	}

	// The agents API links each agent straight to its terminal.
	resp = r.request(mainHost, "/rc/api/agents", nil)
	var status struct {
		Agents []struct {
			URL string `json:"url"`
		} `json:"agents"`
		ViewHost string `json:"view_host"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("agents api decode: %v", err)
	}
	resp.Body.Close()
	if len(status.Agents) != 1 || status.Agents[0].URL != base+"/" {
		t.Errorf("agents api = %+v, want url %s/", status, base)
	}
	if status.ViewHost != "" {
		t.Errorf("view_host = %q, want empty in path mode", status.ViewHost)
	}
}

// TestMintOpenURL: the mint response carries the
// terminal's future URL, derived from the token.
func TestMintOpenURL(t *testing.T) {
	r := newRig(t)
	req, err := http.NewRequest(http.MethodPost, r.server.URL+"/rc/api/tokens",
		strings.NewReader(`{"label":"x","ttl":1}`))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("mint request: %v", err)
	}
	var minted struct {
		Token   string `json:"token"`
		OpenURL string `json:"open_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatalf("mint decode: %v", err)
	}
	resp.Body.Close()
	if want := TerminalPrefix + string(TokenAgentID(minted.Token)) + "/"; minted.OpenURL != want {
		t.Errorf("open_url = %q, want %q", minted.OpenURL, want)
	}
}

// A terminal that is open on a phone closes when the phone is un-paired.
func TestUnpairingClosesAnOpenTerminal(t *testing.T) {
	r := newRig(t)
	b := startBackend(t)
	token := r.mintToken()
	startAgent(t, r, token, b.addr, b.port, 1)
	yes, no := true, false
	r.paired.Store(&yes)
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+r.server.Listener.Addr().String()+TerminalPrefix+string(TokenAgentID(token))+"/ws/echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	says := func(what string) error {
		_ = ws.WriteMessage(websocket.TextMessage, []byte(what))
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, err := ws.ReadMessage()
		return err
	}
	time.Sleep(pairedInterval + time.Second)
	if err := says("still paired"); err != nil {
		t.Fatalf("a paired phone's terminal closed: %v", err)
	}
	r.paired.Store(&no)
	time.Sleep(pairedInterval + time.Second)
	if says("un-paired") == nil {
		t.Fatal("the terminal is still open")
	}
}
