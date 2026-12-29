package main

// Remote-control (rc) reverse tunnel agent — a dumb byte pump. It never
// starts the terminal server and never touches the loopback bind: it dials
// OUT to the rendezvous, holds a small pool of smux tunnels, and
// splices each incoming stream to the local termulaa on 127.0.0.1.

import (
	"bufio"
	"context"
	crand "crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xtaci/smux"
)

const (
	// defaultRCServer is the reference rendezvous. Any server implementing
	// docs/rc-protocol.md works: override with -rc-server (persisted to
	// ~/.termulaa/rc.json) to point at your own implementation.
	//
	// This is the rendezvous host (where /rc and /rc/tunnel live), NOT the
	// host a browser opens the terminal on. A rendezvous may serve the viewer
	// from a different hostname; the agent never needs to know it.
	defaultRCServer   = "https://termulaa.debkosh.com"
	defaultRCTunnels  = 4
	maxRCTunnels      = 8
	initialBackoff    = time.Second
	maxBackoff        = 30 * time.Second
	stableConnAge     = 30 * time.Second
	handshakeTimeout  = 15 * time.Second
	localDialTimeout  = 10 * time.Second
	tunnelPath        = "/rc/tunnel"
	holdPath          = "/rc/waiting"
	holdSilence       = 100 * time.Second // the rendezvous pings every 30
	pairPath          = "/rc"
	redeemPath        = "/rc/api/redeem"
	redeemTimeout     = 30 * time.Second
	spliceCopyBufSize = 32 * 1024

	// refusedHeader on a 401 says what is wrong with the token (§2).
	refusedHeader  = "Termulaa-Refused"
	refusedExpired = "expired"
	refusedInvalid = "invalid"

	// supersededCloseReason is the machine-readable reason in the rendezvous's
	// close frame (code 1008) when another agent took over this token — a
	// terminal signal, per the rc protocol (§8).
	supersededCloseReason = "superseded"
)

// A rendezvous that says a token is invalid is not asked again. One that says
// expired holds a waiting connection until the owner extends the pairing. A 401
// or 403 without either word may come from a proxy on the way, so it is asked
// again, soon only three times a day. Exiting instead would have the service
// manager start the agent again, and ask again, within seconds.
var (
	firstRefusedWait = time.Minute
	maxRefusedWait   = 8 * time.Hour
	rePairedPoll     = 5 * time.Second
)

// TunnelConfig is the runtime configuration for the rc agent.
type TunnelConfig struct {
	Server   string // rendezvous base URL, e.g. https://termulaa.debkosh.com
	Target   string // local termulaa address, e.g. 127.0.0.1:17380
	Token    string // tunnel token (overrides the saved one when set)
	Code     string // one-time pairing code, redeemed for a token
	Label    string // agent label shown on the rendezvous (default: hostname)
	Tunnels  int    // pool size: number of concurrent smux tunnels
	Takeover bool   // disconnect another live agent holding this token
	Insecure *bool  // skip TLS verification (dev only); nil = use saved value
	SaveOnly bool   // persist the settings and return without dialing
}

// rcState is persisted to ~/.termulaa/rc.json.
type rcState struct {
	Server   string `json:"server"`
	Token    string `json:"token"`
	Label    string `json:"label,omitempty"`
	Insecure bool   `json:"insecure,omitempty"`
}

func rcStatePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".termulaa", "rc.json")
}

func loadRCState() rcState {
	var st rcState
	data, err := os.ReadFile(rcStatePath())
	if err != nil {
		return st
	}
	json.Unmarshal(data, &st)
	return st
}

func saveRCState(st rcState) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(rcStatePath()), 0700)
	return os.WriteFile(rcStatePath(), data, 0600)
}

// muxConfig MUST stay byte-identical with the server side (relay/); a mismatch causes
// silent stalls (see the tunnel contract).
func muxConfig() *smux.Config {
	c := smux.DefaultConfig()
	c.Version = 2
	c.KeepAliveInterval = 10 * time.Second
	c.KeepAliveTimeout = 30 * time.Second
	c.MaxFrameSize = 32 * 1024
	c.MaxReceiveBuffer = 4 * 1024 * 1024
	c.MaxStreamBuffer = 512 * 1024
	return c
}

// rcDialer is the single construction point for the WebSocket dialer; every
// dial path must use it so TLS settings can never diverge between paths.
func rcDialer(insecure bool) *websocket.Dialer {
	d := &websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: handshakeTimeout,
	}
	if insecure {
		d.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return d
}

// runTunnelAgent is the entry point for `termulaa -rc`. It blocks until the
// process is signalled or another agent holds the token; with SaveOnly it
// returns as soon as the settings are on disk, so a service can be paired
// without a foreground run.
func runTunnelAgent(cfg TunnelConfig) error {
	if cfg.Code != "" && cfg.Token != "" {
		return errors.New("-rc-code and -rc-token cannot be used together")
	}
	st := loadRCState()
	if cfg.Server != "" {
		st.Server = cfg.Server
	}
	if cfg.Token != "" {
		st.Token = strings.TrimSpace(cfg.Token)
	}
	cfg.Label = strings.TrimSpace(cfg.Label)
	if cfg.Label != "" {
		st.Label = cfg.Label
	}
	if cfg.Insecure != nil {
		st.Insecure = *cfg.Insecure
	}
	if st.Server == "" {
		st.Server = defaultRCServer
	}
	if cfg.Target == "" {
		cfg.Target = fmt.Sprintf("127.0.0.1:%d", loadFullConfig().Port)
	}
	if cfg.Label == "" {
		cfg.Label = st.Label
	}
	// The hostname fallback is deliberately not persisted: only a label the
	// user chose goes to rc.json, so a renamed host keeps tracking its name.
	if cfg.Label == "" {
		if hn, err := os.Hostname(); err == nil && hn != "" {
			cfg.Label = hn
		} else {
			cfg.Label = "termulaa"
		}
	}
	if cfg.Tunnels == 0 {
		cfg.Tunnels = defaultRCTunnels
	}
	if cfg.Tunnels < 1 || cfg.Tunnels > maxRCTunnels {
		return fmt.Errorf("-rc-tunnels must be between 1 and %d", maxRCTunnels)
	}

	// A socket target still names the server's port: the rendezvous
	// rewrites Host to 127.0.0.1:<port>, which the server checks.
	port := strconv.Itoa(loadFullConfig().Port)
	if !isSocketTarget(cfg.Target) {
		var err error
		if _, port, err = net.SplitHostPort(cfg.Target); err != nil {
			return fmt.Errorf("invalid target %q (want host:port or a socket path): %w", cfg.Target, err)
		}
	}
	if _, err := wsURL(st.Server, tunnelPath, nil); err != nil {
		return err
	}

	if cfg.Code != "" {
		tok, err := redeemCode(st.Server, cfg.Code, cfg.Label, st.Insecure)
		if err != nil {
			return err
		}
		st.Token = tok
	}
	if strings.TrimSpace(st.Token) == "" {
		tok, err := promptForToken(st.Server)
		if err != nil {
			return err
		}
		st.Token = tok
	}
	if err := saveRCState(st); err != nil {
		if cfg.SaveOnly {
			return fmt.Errorf("could not save %s: %w", rcStatePath(), err)
		}
		log.Printf("rc: warning: could not save state: %v", err)
	}
	if cfg.SaveOnly {
		log.Printf("rc: saved pairing for %q with %s to %s", cfg.Label, st.Server, rcStatePath())
		return nil
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if st.Insecure {
		log.Printf("rc: WARNING: TLS verification disabled (-rc-insecure); dev use only")
	}
	log.Printf("rc: agent %q starting; rendezvous=%s target=%s tunnels=%d",
		cfg.Label, st.Server, cfg.Target, cfg.Tunnels)

	dialer := rcDialer(st.Insecure)
	// One random instance id per PROCESS, shared by every tunnel in the pool.
	// It is how the rendezvous tells "this agent reconnecting" from "another
	// agent with the same token" (rc protocol §8); a fresh process gets a
	// fresh id, so a killed agent's restart never collides with its corpse.
	instance := newInstanceID()

	pairingEnds := make(chan time.Time)
	go watchPairing(sigCtx, pairingEnds, time.Hour, cfg.Label, st.Server)

	wait := firstRefusedWait
	for {
		status := newPoolStatus(cfg.Tunnels)
		err := runPool(sigCtx, tunnelParams{
			dialer:   dialer,
			server:   st.Server,
			token:    st.Token,
			label:    cfg.Label,
			port:     port,
			target:   cfg.Target,
			instance: instance,
			takeover: cfg.Takeover,
			status:   status,
			ends:     pairingEnds,
		})
		var ae *authError
		if !errors.As(err, &ae) {
			if err == nil {
				log.Println("rc: shutting down")
			}
			return err
		}
		if status.wasAccepted() {
			wait = firstRefusedWait
		}
		var again <-chan time.Time
		var next string
		held := false
		waitCtx, stopWaiting := context.WithCancel(sigCtx)
		switch ae.reason {
		case refusedInvalid:
			next = "not asking again"
		case refusedExpired:
			next = "waiting for you to extend it"
			ended := make(chan time.Time, 1)
			again = ended
			go func(wait time.Duration) {
				began := time.Now()
				asked := holdWaiting(waitCtx, dialer, st.Server, st.Token)
				held = asked || time.Since(began) >= stableConnAge
				if !asked {
					sleep(waitCtx, wait)
				}
				ended <- time.Now()
			}(wait)
		default:
			next = "asking again in " + wait.String()
			again = time.After(wait)
		}
		log.Printf("rc: %v; %s\n     to pair this machine again, open %s%s",
			ae, next, strings.TrimRight(st.Server, "/"), pairPath)
		paired, ok := waitRefused(sigCtx, again)
		stopWaiting()
		if ok {
			log.Printf("rc: paired again with %s", paired.Server)
			st.Server, st.Token = paired.Server, paired.Token
			wait = firstRefusedWait
			continue
		}
		if wait = min(wait*2, maxRefusedWait); sigCtx.Err() == nil && held {
			wait = firstRefusedWait
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// holdWaiting holds a connection that carries nothing while this machine's
// pairing is expired. It is true once the rendezvous asks for the token again.
func holdWaiting(ctx context.Context, dialer *websocket.Dialer, server, token string) bool {
	u, err := wsURL(server, holdPath, nil)
	if err != nil {
		return false
	}
	ws, _, err := dialer.DialContext(ctx, u, http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		return false
	}
	defer ws.Close()
	defer context.AfterFunc(ctx, func() { ws.Close() })()
	alive := func() { ws.SetReadDeadline(time.Now().Add(holdSilence)) }
	alive()
	pong := ws.PingHandler()
	ws.SetPingHandler(func(data string) error { alive(); return pong(data) })
	for {
		if _, _, err := ws.NextReader(); err != nil {
			return websocket.IsCloseError(err, websocket.CloseNormalClosure)
		}
	}
}

// waitRefused waits until a refused token is to be tried again, or a new
// pairing is saved, which it returns.
func waitRefused(ctx context.Context, again <-chan time.Time) (rcState, bool) {
	refused := loadRCState()
	poll := time.NewTicker(rePairedPoll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return rcState{}, false
		case <-again:
			return rcState{}, false
		case <-poll.C:
			st := loadRCState()
			if st.Token != "" && (st.Token != refused.Token || st.Server != refused.Server) {
				return st, true
			}
		}
	}
}

// runPool runs the pool until ctx ends (nil) or a tunnel meets a terminal
// condition. The first tunnel goes alone and the rest follow once it is
// accepted, so a refused machine costs the rendezvous one request.
func runPool(parent context.Context, p tunnelParams) error {
	ctx, fail := context.WithCancelCause(parent)
	defer fail(nil)
	var wg sync.WaitGroup
	for i := 0; i < p.status.total; i++ {
		p.index = i
		wg.Add(1)
		go func(p tunnelParams) {
			defer wg.Done()
			if p.index > 0 {
				select {
				case <-p.status.accepted:
				case <-ctx.Done():
					return
				}
			}
			runTunnel(ctx, fail, p)
		}(p)
	}
	wg.Wait()
	if parent.Err() != nil {
		return nil
	}
	return context.Cause(ctx)
}

type tunnelParams struct {
	dialer   *websocket.Dialer
	server   string
	token    string
	label    string
	port     string
	target   string
	index    int
	instance string
	takeover bool
	status   *poolStatus
	ends     chan<- time.Time // told when the pairing ends, on each connect
}

// newInstanceID returns the process's random, unguessable agent-instance id.
// Never derived from the token or the host: a restarted process must present
// a brand-new identity.
func newInstanceID() string {
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		panic("rc: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// poolStatus tracks live tunnels so logs always show pool health at a glance.
type poolStatus struct {
	mu       sync.Mutex
	live     int
	total    int
	once     sync.Once
	accepted chan struct{} // closed when the first tunnel is accepted
}

func newPoolStatus(total int) *poolStatus {
	return &poolStatus{total: total, accepted: make(chan struct{})}
}

func (p *poolStatus) wasAccepted() bool {
	select {
	case <-p.accepted:
		return true
	default:
		return false
	}
}

func (p *poolStatus) up(idx int) {
	p.mu.Lock()
	p.live++
	live := p.live
	p.mu.Unlock()
	p.once.Do(func() { close(p.accepted) })
	log.Printf("rc: tunnel %d connected (%d/%d tunnels up)", idx, live, p.total)
}

func (p *poolStatus) down(idx int, err error) {
	p.mu.Lock()
	p.live--
	live := p.live
	p.mu.Unlock()
	log.Printf("rc: tunnel %d lost: %v (%d/%d tunnels up)", idx, err, live, p.total)
}

// authError marks a refused token: the pool stops. reason is the rendezvous's
// final word, "expired" or "invalid", and empty when it gave none.
type authError struct{ status, reason string }

func (e *authError) Error() string {
	if e.reason != "" {
		return "the rendezvous says this machine's pairing is " + e.reason
	}
	return "rendezvous rejected the token: " + e.status
}

// conflictError marks a terminal handshake refusal: another agent is already
// connected with this token (do not retry, do not disturb it).
type conflictError struct {
	label   string
	tunnels int
	age     time.Duration
}

func (e *conflictError) Error() string {
	who := "another agent"
	if e.label != "" {
		who = fmt.Sprintf("%q (%d tunnels, up %s)", e.label, e.tunnels, formatAge(e.age))
	}
	return "another agent is already connected with this token: " + who
}

// errSuperseded marks the terminal close signal sent when another agent took
// over this token (do not retry).
var errSuperseded = errors.New("another agent connected with this token and took over")

func formatAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
}

// runTunnel keeps one pooled tunnel alive, reconnecting with jittered
// exponential backoff. Terminal conditions — a refused token, a conflict with
// another live agent, being superseded by one — fail the whole pool via
// fail(): every tunnel stops, nothing keeps retrying in the background.
func runTunnel(ctx context.Context, fail context.CancelCauseFunc, p tunnelParams) {
	backoff := initialBackoff
	for ctx.Err() == nil {
		start := time.Now()
		err := dialAndServeTunnel(ctx, p)
		if ctx.Err() != nil {
			return
		}
		var ae *authError
		if errors.As(err, &ae) {
			fail(ae)
			return
		}
		var ce *conflictError
		if errors.As(err, &ce) {
			fail(fmt.Errorf("%v\n     it may be a stray `termulaa -rc` in another shell, a service unit, or another machine\n     stop that agent first, or re-run with -rc-takeover to disconnect it,\n     or mint a separate token for this agent at %s%s",
				ce, strings.TrimRight(p.server, "/"), pairPath))
			return
		}
		if errors.Is(err, errSuperseded) {
			fail(fmt.Errorf("disconnected: %v\n     if that was not you, mint a fresh token for this agent at %s%s",
				err, strings.TrimRight(p.server, "/"), pairPath))
			return
		}
		if time.Since(start) >= stableConnAge {
			backoff = initialBackoff
		}
		delay := jitter(backoff)
		log.Printf("rc: tunnel %d: reconnecting in %s (%v)", p.index, delay.Round(time.Millisecond), err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		backoff = nextBackoff(backoff)
	}
}

func nextBackoff(d time.Duration) time.Duration {
	d *= 2
	if d > maxBackoff {
		d = maxBackoff
	}
	return d
}

// jitter spreads retries across the pool so tunnels never reconnect in
// lockstep after a rendezvous restart.
func jitter(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.5 + rand.Float64()))
}

func dialAndServeTunnel(ctx context.Context, p tunnelParams) error {
	q := url.Values{
		"agent":    {p.label},
		"session":  {strconv.Itoa(p.index)},
		"port":     {p.port},
		"instance": {p.instance},
	}
	if p.takeover {
		q.Set("takeover", "1")
	}
	u, err := wsURL(p.server, tunnelPath, q)
	if err != nil {
		return err
	}
	header := http.Header{"Authorization": {"Bearer " + p.token}}
	ws, resp, err := p.dialer.DialContext(ctx, u, header)
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			return &authError{status: resp.Status, reason: resp.Header.Get(refusedHeader)}
		}
		if resp != nil && resp.StatusCode == http.StatusConflict {
			return parseConflict(resp)
		}
		return err
	}
	p.status.up(p.index)
	// A server that does not say leaves the header out.
	if ends, err := time.Parse(time.RFC3339, resp.Header.Get(pairingEndsHeader)); err == nil {
		select {
		case p.ends <- ends:
		case <-ctx.Done():
		}
	}
	err = serveTunnel(ctx, ws, p.target)
	p.status.down(p.index, err)
	return err
}

// parseConflict reads the rendezvous's 409 body describing the live agent
// that already holds the token. The dialer surfaces the first KB of a failed
// handshake's body, which is more than the small JSON object needs; a body
// that does not parse still yields a terminal conflictError.
func parseConflict(resp *http.Response) *conflictError {
	var body struct {
		Label         string `json:"label"`
		Tunnels       int    `json:"tunnels"`
		ConnectedSecs int64  `json:"connected_secs"`
	}
	if resp.Body != nil {
		_ = json.NewDecoder(resp.Body).Decode(&body)
	}
	return &conflictError{
		label:   body.Label,
		tunnels: body.Tunnels,
		age:     time.Duration(body.ConnectedSecs) * time.Second,
	}
}

// serveTunnel runs one smux tunnel over an established WebSocket: accept
// streams, splice each to the local termulaa. Blocks until the tunnel dies.
// A close frame carrying the SUPERSEDED signal is surfaced as errSuperseded;
// smux swallows the close code, so it is captured at the WebSocket layer.
func serveTunnel(ctx context.Context, ws *websocket.Conn, target string) error {
	var superseded atomic.Bool
	echoClose := ws.CloseHandler()
	ws.SetCloseHandler(func(code int, text string) error {
		if code == websocket.ClosePolicyViolation && text == supersededCloseReason {
			superseded.Store(true)
		}
		return echoClose(code, text)
	})

	conn := newWSConn(ws)
	defer conn.Close()

	sess, err := smux.Server(conn, muxConfig())
	if err != nil {
		return err
	}
	defer sess.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			sess.Close()
		case <-done:
		}
	}()

	for {
		stream, err := sess.AcceptStream()
		if err != nil {
			if superseded.Load() {
				return errSuperseded
			}
			return err
		}
		go serveStream(stream, target)
	}
}

func serveStream(stream net.Conn, target string) {
	defer stream.Close()
	network := "tcp"
	if isSocketTarget(target) {
		network = "unix"
	}
	local, err := net.DialTimeout(network, target, localDialTimeout)
	if err != nil {
		log.Printf("rc: local dial %s failed: %v", target, err)
		return
	}
	splice(stream, local)
}

// isSocketTarget reports whether target is a Unix socket path (-socket).
func isSocketTarget(target string) bool { return strings.HasPrefix(target, "/") }

// splice copies bytes both ways until either side closes, then closes both.
func splice(a, b io.ReadWriteCloser) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		copyBytes(a, b)
		a.Close()
		b.Close()
	}()
	copyBytes(b, a)
	a.Close()
	b.Close()
	<-done
}

func copyBytes(dst io.Writer, src io.Reader) {
	buf := make([]byte, spliceCopyBufSize)
	io.CopyBuffer(dst, src, buf)
}

// redeemCode trades a one-time pairing code for a tunnel token (rc protocol
// §7.1). The code goes as typed; the rendezvous normalises it.
func redeemCode(server, code, label string, insecure bool) (string, error) {
	base := strings.TrimRight(server, "/")
	body, _ := json.Marshal(map[string]string{"code": code, "label": label})
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	client := &http.Client{Timeout: redeemTimeout, Transport: tr}
	resp, err := client.Post(base+redeemPath, "application/json", strings.NewReader(string(body)))
	if err != nil {
		return "", fmt.Errorf("could not reach %s to redeem the code: %v", base, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var out struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
		Error     string `json:"error"`
	}
	json.Unmarshal(data, &out)
	switch {
	case resp.StatusCode == http.StatusOK && out.Token != "":
		log.Printf("rc: pairing code redeemed at %s; token expires %s", base, out.ExpiresAt)
		return out.Token, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return "", fmt.Errorf("the pairing code is invalid or expired; mint a new one at %s%s", base, pairPath)
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", fmt.Errorf("too many pairing attempts from this address; wait a minute and try again")
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return "", fmt.Errorf("%s does not offer pairing codes (%s); use a tunnel token from %s%s", base, resp.Status, base, pairPath)
	default:
		msg := out.Error
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		return "", fmt.Errorf("redeeming the pairing code at %s failed: %s %s", base, resp.Status, msg)
	}
}

// promptForToken tells the user where to mint a token and reads it from stdin.
func promptForToken(server string) (string, error) {
	base := strings.TrimRight(server, "/")
	fmt.Fprintf(os.Stderr, "\ntermulaa remote control\n")
	fmt.Fprintf(os.Stderr, "  1. Open %s%s in your browser and sign in.\n", base, pairPath)
	fmt.Fprintf(os.Stderr, "  2. Create a tunnel token and copy it.\n")
	fmt.Fprintf(os.Stderr, "  3. Paste it here.\n\n")
	fmt.Fprintf(os.Stderr, "Tunnel token: ")

	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("reading token: %w", err)
	}
	tok := strings.TrimSpace(line)
	if tok == "" {
		return "", fmt.Errorf("no token entered")
	}
	return tok, nil
}

// wsURL derives a WebSocket URL from the rendezvous base URL: https -> wss,
// http -> ws, path appended to any base path.
func wsURL(server, path string, q url.Values) (string, error) {
	u, err := url.Parse(strings.TrimRight(server, "/"))
	if err != nil {
		return "", fmt.Errorf("invalid rendezvous url %q: %w", server, err)
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("rendezvous url must be http(s): %q", server)
	}
	if u.Host == "" {
		return "", fmt.Errorf("invalid rendezvous url %q: missing host", server)
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	if q != nil {
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}
