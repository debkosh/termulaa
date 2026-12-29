package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/debkosh/termulaa/relay/internal/pairing"
	"github.com/debkosh/termulaa/src/cmd/termulaa/ui"
	"github.com/gorilla/websocket"
	"github.com/xtaci/smux"
)

// Site is the website the machines belong to.
type Site struct {
	URL string // the address people open, where they sign in
	// User says whose browser or phone a request is from.
	User func(w http.ResponseWriter, r *http.Request) (userID string, ok bool)
	// Paired gives a check of whether the phone a request is from is still
	// paired, or nil when it is not from one.
	Paired func(r *http.Request) func() bool
	// Header is the HTML above a machine's terminal, or "" for none.
	Header func(r *http.Request, machine string) string
	// Seen hears of a machine when it connects, now and then while it stays, and
	// when it leaves.
	Seen func(id AgentID, info AgentInfo)
}

// Handler is the relay for `termulaa -rc` (docs/rc-protocol.md): machines hold
// tunnels open at /rc/tunnel, the small API under /rc/api pairs and lists them,
// and /rc/t/<agent>/ is a machine's terminal, for its owner.
type Handler struct {
	hub      *Hub
	key      []byte
	site     Site
	files    http.Handler
	proxy    *httputil.ReverseProxy
	upgrader websocket.Upgrader
	// codes holds pending one-time pairing codes (POST /rc/api/codes), each
	// remembering the token ttl it will be redeemed for; redeemLimiter
	// throttles the unauthenticated POST /rc/api/redeem per client IP.
	codes         *pairing.Store[time.Duration]
	redeemLimiter *pairing.Limiter
}

// New makes the relay. key signs the machines' tokens.
func New(key []byte, site Site) *Handler {
	hub := NewHub()
	return &Handler{
		hub:           hub,
		key:           key,
		site:          site,
		files:         http.FileServerFS(ui.Files),
		proxy:         newProxy(hub),
		codes:         pairing.NewStore[time.Duration](),
		redeemLimiter: pairing.NewLimiter(redeemAttemptsPerWindow, redeemWindow),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  32 * 1024,
			WriteBufferSize: 32 * 1024,
			// The endpoint is bearer-token authenticated and dialed by a
			// non-browser agent; browser origin checks do not apply.
			CheckOrigin: func(*http.Request) bool { return true },
		},
	}
}

// Mount registers everything but the terminals (see ServeTerminal).
func (h *Handler) Mount(mux *http.ServeMux) {
	mux.HandleFunc("/rc", h.page)
	mux.HandleFunc("/rc/api/tokens", h.mintAPI)
	mux.HandleFunc("/rc/api/codes", h.codesAPI)
	mux.HandleFunc("/rc/api/redeem", h.redeemAPI)
	mux.HandleFunc("/rc/api/agents", h.agentsAPI)
	mux.HandleFunc("/rc/tunnel", h.serveTunnel)
}

// page sends /rc, the address the agent prints, to the machines.
func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	http.Redirect(w, r, h.site.URL+"/terminals", http.StatusFound)
}

// MachineUser says whose machine a request is from, by its tunnel token.
func (h *Handler) MachineUser(r *http.Request) (userID string, ok bool) {
	token, ok := bearerToken(r)
	if !ok {
		return "", false
	}
	claims, err := ParseToken(h.key, token)
	if err != nil {
		return "", false
	}
	return claims.UserID, true
}

// Machines are the user's connected machines.
func (h *Handler) Machines(userID string) []AgentStatus { return h.hub.AgentsForUser(userID) }

// Code makes a one-time code that pairs a machine for a year.
func (h *Handler) Code(userID string) (string, time.Time, error) {
	code, expires, err := h.codes.Mint(userID, DefaultCodeTokenTTL, DefaultCodeLife)
	return pairing.Group(code), expires, err
}

// --- Agent endpoint -----------------------------------------------------

// The SUPERSEDED close signal (rc protocol §8): sent to every tunnel of an
// agent instance displaced by an explicit takeover, so the displaced agent can
// tell "my token was taken over — stop" from an ordinary network drop it
// should retry. The reason string is machine-readable and MUST NOT change.
const (
	supersededCloseCode   = websocket.ClosePolicyViolation // 1008
	supersededCloseReason = "superseded"
)

// pairingEndsHeader tells the agent when its token stops working (rc protocol
// §7), so it can warn its owner: to the agent the token is opaque.
const pairingEndsHeader = "Termulaa-Pairing-Ends"

// refusedHeader says that a 401 is final, "expired" or "invalid", so the agent
// stops asking (rc protocol §2).
const refusedHeader = "Termulaa-Refused"

// seenInterval bounds how wrong "offline since" is when the relay itself stops.
const seenInterval = 5 * time.Minute

// pairedInterval is how long a terminal may outlive its phone's pairing.
const pairedInterval = 3 * time.Second

// instancePattern bounds the agent-chosen instance id (rc protocol §2).
// Empty is a legacy agent that predates the parameter.
var instancePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{0,64}$`)

// serveTunnel is the agent's outbound WebSocket endpoint. After the bearer
// token checks out, the connection becomes one smux session — one tunnel in
// the agent's pool — with the relay as the smux client (it starts work when
// a browser arrives; the agent accepts streams and splices them locally).
func (h *Handler) serveTunnel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token, ok := bearerToken(r)
	if !ok {
		http.Error(w, "missing bearer token", http.StatusUnauthorized)
		return
	}
	claims, err := ParseToken(h.key, token)
	if errors.Is(err, ErrExpiredToken) {
		log.Printf("rc: refused agent %s (%q) of user %s: its pairing expired %s",
			shortID(TokenAgentID(token)), claims.Label, claims.UserID, claims.Expiry().UTC().Format(time.RFC3339))
		w.Header().Set(refusedHeader, "expired")
		http.Error(w, "expired token", http.StatusUnauthorized)
		return
	}
	if err != nil {
		log.Printf("rc: refused agent %s: invalid token", shortID(TokenAgentID(token)))
		w.Header().Set(refusedHeader, "invalid")
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	port, err := strconv.Atoi(q.Get("port"))
	if err != nil || port < 1 || port > 65535 {
		http.Error(w, "invalid port", http.StatusBadRequest)
		return
	}
	label := strings.TrimSpace(q.Get("agent"))
	if label == "" {
		label = claims.Label
	}
	// The session index identifies this tunnel's slot in the agent's pool; a
	// re-registration of the same slot replaces its stale predecessor.
	sessionIdx, err := strconv.Atoi(q.Get("session"))
	if err != nil || sessionIdx < 0 {
		sessionIdx = 0
	}
	instance := q.Get("instance")
	if !instancePattern.MatchString(instance) {
		http.Error(w, "invalid instance", http.StatusBadRequest)
		return
	}
	takeover := q.Get("takeover") == "1"
	id := TokenAgentID(token)

	// Conflict check (rc protocol §8): a live pool held by a DIFFERENT agent
	// instance refuses the handshake unless the newcomer carries the explicit
	// takeover marker. Incumbent reaps dead tunnels first, so a restarted
	// agent (whose predecessor's sockets are gone) is never refused.
	if inc, held := h.hub.Incumbent(id, instance); held && !takeover {
		log.Printf("rc: agent %s (%q) tunnel %d refused: token held by another instance (%q, %d tunnels, up %s)",
			shortID(id), label, sessionIdx, inc.Info.Label, inc.Tunnels,
			time.Since(inc.ConnectedAt).Round(time.Second))
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":          "conflict",
			"label":          inc.Info.Label,
			"tunnels":        inc.Tunnels,
			"connected_at":   inc.ConnectedAt.UTC().Format(time.RFC3339),
			"connected_secs": int64(time.Since(inc.ConnectedAt).Seconds()),
		})
		return
	}

	ws, err := h.upgrader.Upgrade(w, r, http.Header{
		pairingEndsHeader: {claims.Expiry().UTC().Format(time.RFC3339)},
	})
	if err != nil {
		// Upgrade has already written the HTTP error.
		return
	}
	conn := newWSConn(ws)
	carrier := newNotifyConn(conn)
	sess, err := smux.Client(carrier, muxConfig())
	if err != nil {
		log.Printf("rc: agent %s smux setup failed: %v", shortID(id), err)
		_ = conn.Close()
		return
	}
	// A displacing takeover must be distinguishable from a network drop, or
	// the loser retries forever (a close of the smux carrier alone surfaces
	// as a generic 1006). Send the SUPERSEDED close frame first; the session
	// close that follows wakes this handler's select for teardown.
	supersede := func() {
		_ = ws.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(supersededCloseCode, supersededCloseReason),
			time.Now().Add(2*time.Second))
	}
	info := AgentInfo{UserID: claims.UserID, Label: label, Port: port, PairingEnds: claims.Expiry()}
	release := h.hub.Register(id, instance, sessionIdx, info, sess, supersede)
	h.site.Seen(id, info)
	if takeover {
		log.Printf("rc: agent %s (%q) instance %s took over the token", shortID(id), label, shortInstance(instance))
	}
	log.Printf("rc: agent %s (%q) tunnel %d connected (%d tunnels up)",
		shortID(id), label, sessionIdx, h.hub.Tunnels(id))
	// A tunnel does not outlive its token: close it at expiry so the agent's
	// reconnect hits the handshake check and is refused (rc protocol §8 —
	// tokens are re-checked on every reconnect, never trusted from a previous
	// acceptance).
	expiryTimer := time.AfterFunc(time.Until(claims.Expiry()), func() { _ = sess.Close() })
	defer expiryTimer.Stop()

	// Hold the handler until the session dies — either smux notices (its
	// keepalive detects silent stalls) or the carrier fails hard, which
	// notifyConn reports immediately. Then drop the tunnel from the pool at
	// once so pool state never lags reality.
	seen := time.NewTicker(seenInterval)
	defer seen.Stop()
	for up := true; up; {
		select {
		case <-sess.CloseChan():
			up = false
		case <-carrier.dead:
			up = false
		case <-seen.C:
			h.site.Seen(id, info)
		}
	}
	_ = sess.Close()
	release()
	h.site.Seen(id, info)
	_ = conn.Close()
	log.Printf("rc: agent %s (%q) tunnel %d disconnected (%d tunnels up)",
		shortID(id), label, sessionIdx, h.hub.Tunnels(id))
}

func bearerToken(r *http.Request) (string, bool) {
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(auth[len(prefix):]), true
}

// --- Terminals ----------------------------------------------------------

// TerminalPrefix is where a machine's terminal is: /rc/t/<agent>/...
const TerminalPrefix = "/rc/t/"

var agentIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ServeTerminal serves /rc/t/<agent>/ to the machine's owner. The pages are the
// relay's own (package ui); only api/ and ws/ under them are the machine's. The
// caller routes it around its security headers and body limit: the terminal has
// a policy of its own, and streams are long.
func (h *Handler) ServeTerminal(w http.ResponseWriter, r *http.Request) {
	idStr, sub, hasSlash := strings.Cut(strings.TrimPrefix(r.URL.Path, TerminalPrefix), "/")
	if !agentIDPattern.MatchString(idStr) {
		http.NotFound(w, r)
		return
	}
	if !hasSlash {
		// Canonical form carries the trailing slash so the page's <base>
		// resolves relative URLs under the prefix.
		u := *r.URL
		u.Path += "/"
		http.Redirect(w, r, u.String(), http.StatusMovedPermanently)
		return
	}
	userID, ok := h.site.User(w, r)
	if !ok {
		serveSignInPage(w, h.site.URL+"/auth/login?return_to="+url.QueryEscape(r.URL.Path))
		return
	}
	// The terminal shares the relay's origin, so termulaa's own Origin allowlist is
	// neutralized by the loopback rewrite below. Enforce same-origin here:
	// a browser request from any other origin must not reach the shell.
	if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	id := AgentID(idStr)
	info, connected := h.hub.Lookup(id)
	if connected && info.UserID != userID {
		// Not this user's agent. 404, not 403 — do not confirm existence.
		http.NotFound(w, r)
		return
	}
	if !connected {
		serveAgentOffline(w)
		return
	}
	prefix := TerminalPrefix + idStr
	if at := path.Clean("/" + sub); !strings.HasPrefix(at, "/api/") && !strings.HasPrefix(at, "/ws/") {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if page := ui.Page("/" + sub); page != "" {
			w.Header().Set("Cache-Control", "no-store")
			ui.WritePage(w, page, prefix+"/", h.site.Header(r, info.Label))
			return
		}
		http.StripPrefix(prefix, h.files).ServeHTTP(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if paired := h.site.Paired(r); paired != nil && websocket.IsWebSocketUpgrade(r) {
		go h.closeUnpaired(ctx, cancel, paired)
	}
	r2 := r.Clone(withViewer(ctx, id))
	r2.URL.Path = "/" + sub
	r2.URL.RawPath = strings.TrimPrefix(r2.URL.RawPath, prefix)
	h.proxy.ServeHTTP(w, r2)
}

// closeUnpaired ends an open terminal once the phone it is on is un-paired: the
// session is otherwise asked for only when a connection opens.
func (h *Handler) closeUnpaired(ctx context.Context, cancel func(), paired func() bool) {
	tick := time.NewTicker(pairedInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !paired() {
				cancel()
				return
			}
		}
	}
}

// sameOrigin reports whether a browser-sent Origin header names this
// deployment's own origin, mirroring isHTTPS's view of the scheme.
func sameOrigin(origin string, r *http.Request) bool {
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return strings.EqualFold(origin, scheme+"://"+r.Host)
}

// isHTTPS is direct TLS, or what the proxy in front says.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// --- API ----------------------------------------------------------------

// mintAPI mints one token for the logged-in user. Body:
//
//	{"label": "my laptop", "ttl": 30}
//
// ttl is in days; absent or zero selects the 30-day default, and anything
// above the cap (36500 days, i.e. effectively never) is clamped.
func (h *Handler) mintAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	userID, ok := h.site.User(w, r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	var body struct {
		Label string `json:"label"`
		TTL   int    `json:"ttl"` // days
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.TTL < 0 {
		jsonError(w, http.StatusBadRequest, "ttl must be positive")
		return
	}
	label := strings.TrimSpace(body.Label)
	if len(label) > 64 {
		label = label[:64]
	}
	h.mintAndRespond(w, userID, label, time.Duration(body.TTL)*24*time.Hour, "minted")
}

// mintAndRespond mints a token and writes the mint response — shared by the
// signed-in mint and the code redeem, so both hand out identical tokens.
func (h *Handler) mintAndRespond(w http.ResponseWriter, userID, label string, ttl time.Duration, how string) {
	token, expires, err := MintToken(h.key, userID, label, ttl)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "mint failed")
		return
	}
	log.Printf("rc: %s tunnel token for agent %s (%q, expires %s)",
		how, shortID(TokenAgentID(token)), label, expires.UTC().Format(time.RFC3339))
	writeJSON(w, http.StatusOK, map[string]string{
		"token":      token,
		"expires_at": expires.UTC().Format(time.RFC3339),
		"open_url":   TerminalPrefix + string(TokenAgentID(token)) + "/",
	})
}

// One-time pairing codes: a machine without a browser session pairs by
// redeeming a short code made on the Terminals page, instead of
// having a long token pasted into it.
const (
	// DefaultCodeLife is how long a code stays valid when its mint names no
	// code_ttl; MaxCodeLife caps what the user may pick.
	DefaultCodeLife = 24 * time.Hour
	MaxCodeLife     = 30 * 24 * time.Hour
	// DefaultCodeTokenTTL is the life of a token redeemed from a code whose
	// mint named no ttl: a machine paired this way is meant to stay paired.
	DefaultCodeTokenTTL = 365 * 24 * time.Hour

	redeemAttemptsPerWindow = 10
	redeemWindow            = time.Minute
)

const errInvalidCode = "invalid or expired code"

// codesAPI mints a one-time pairing code. Body (optional):
//
//	{"ttl": 365, "code_ttl": 24}
//
// ttl is the life in days of the token the code will be redeemed for; absent
// or zero selects a year. code_ttl is the life in hours of the code itself;
// absent or zero selects a day. Either above its cap is clamped. A user may
// hold any number of codes; each works once.
func (h *Handler) codesAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	userID, ok := h.site.User(w, r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	var body struct {
		TTL     int `json:"ttl"`      // days
		CodeTTL int `json:"code_ttl"` // hours
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		jsonError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.TTL < 0 || body.CodeTTL < 0 {
		jsonError(w, http.StatusBadRequest, "ttl must be positive")
		return
	}
	ttl := time.Duration(body.TTL) * 24 * time.Hour
	if ttl == 0 {
		ttl = DefaultCodeTokenTTL
	}
	ttl = min(ttl, MaxTokenTTL)
	life := time.Duration(body.CodeTTL) * time.Hour
	if life == 0 {
		life = DefaultCodeLife
	}
	life = min(life, MaxCodeLife)
	code, expires, err := h.codes.Mint(userID, ttl, life)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "mint failed")
		return
	}
	log.Printf("rc: minted a pairing code (expires %s)", expires.UTC().Format(time.RFC3339))
	writeJSON(w, http.StatusOK, map[string]string{
		"code":       pairing.Group(code),
		"expires_at": expires.UTC().Format(time.RFC3339),
	})
}

// redeemAPI trades a pairing code for a tunnel token. No auth — the code is
// the credential — so it is throttled per client IP, and every miss is the
// same 401: a caller learns nothing about which part failed. Body:
//
//	{"code": "ABC-DEF-GHJ", "label": "build box"}
func (h *Handler) redeemAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !h.redeemLimiter.Allow(pairing.ClientIP(r)) {
		jsonError(w, http.StatusTooManyRequests, "too many attempts; try again in a minute")
		return
	}
	var body struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	userID, ttl, ok := h.codes.Redeem(body.Code)
	if !ok {
		jsonError(w, http.StatusUnauthorized, errInvalidCode)
		return
	}
	label := strings.TrimSpace(body.Label)
	if len(label) > 64 {
		label = label[:64]
	}
	h.mintAndRespond(w, userID, label, ttl, "redeemed a pairing code for a")
}

// agentsAPI lists the user's currently connected agents. Counts are live pool
// state straight from the hub — an agent with no live tunnel is absent, never
// shown with stale data.
func (h *Handler) agentsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	userID, ok := h.site.User(w, r)
	if !ok {
		jsonError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	type agentView struct {
		ID          string `json:"id"` // first 8 hex chars of sha256(token)
		Label       string `json:"label"`
		Port        int    `json:"port"`
		Tunnels     int    `json:"tunnels"`
		ConnectedAt string `json:"connected_at"`
		URL         string `json:"url"`
	}
	statuses := h.hub.AgentsForUser(userID)
	views := make([]agentView, 0, len(statuses))
	for _, s := range statuses {
		v := agentView{
			ID:          shortID(s.ID),
			Label:       s.Info.Label,
			Port:        s.Info.Port,
			Tunnels:     s.Tunnels,
			ConnectedAt: s.ConnectedAt.UTC().Format(time.RFC3339),
			URL:         TerminalPrefix + string(s.ID) + "/",
		}
		views = append(views, v)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"agents":    views,
		"view_host": "", // a relay with terminals on a host of their own would name it
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
