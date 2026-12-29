package tunnel

import (
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/debkosh/termulaa/relay/internal/pairing"
)

// waitingPing keeps a waiting machine's connection open through proxies.
const waitingPing = 30 * time.Second

// Expired is a machine that came with an expired pairing since the relay
// started.
type Expired struct {
	Waiting bool // it is connected, and back as soon as it is extended
	Asked   time.Time
	From    string // the address it asked from
}

// expired remembers them. They have no tunnel, so nothing can reach them.
type expired struct {
	mu   sync.Mutex
	byID map[AgentID]*expiredMachine
}

type expiredMachine struct {
	Expired
	waiting map[chan struct{}]bool
}

func newExpired() *expired { return &expired{byID: map[AgentID]*expiredMachine{}} }

func (e *expired) askedLocked(id AgentID, from string) *expiredMachine {
	m := e.byID[id]
	if m == nil {
		m = &expiredMachine{waiting: map[chan struct{}]bool{}}
		e.byID[id] = m
	}
	m.Asked, m.From = time.Now(), from
	return m
}

func (e *expired) asked(id AgentID, from string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.askedLocked(id, from)
}

// wait registers a waiting machine; again is closed when it should ask again.
func (e *expired) wait(id AgentID, from string) (again chan struct{}, leave func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, again := e.askedLocked(id, from), make(chan struct{})
	m.waiting[again] = true
	return again, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(m.waiting, again)
	}
}

func (e *expired) get(id AgentID) Expired {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.byID[id]
	if m == nil {
		return Expired{}
	}
	got := m.Expired
	got.Waiting = len(m.waiting) > 0
	return got
}

func (e *expired) settled(id AgentID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m := e.byID[id]; m != nil {
		for again := range m.waiting {
			close(again)
		}
		delete(e.byID, id)
	}
}

// Expired says when a machine whose pairing expired last asked.
func (h *Handler) Expired(id AgentID) Expired { return h.expired.get(id) }

// Settled has a waiting machine ask again, once its owner extended its pairing
// or forgot it.
func (h *Handler) Settled(id AgentID) { h.expired.settled(id) }

// claims is ParseToken with what the owner did since: an extended pairing
// lasts longer than its token says, and an expired one that was forgotten is
// not known any more.
func (h *Handler) claims(token string) (Claims, error) {
	claims, err := ParseToken(h.key, token)
	if h.site.Ends == nil || (err != nil && !errors.Is(err, ErrExpiredToken)) {
		return claims, err
	}
	ends, known := h.site.Ends(TokenAgentID(token), claims.Expiry())
	switch {
	case !known && err != nil:
		return claims, ErrInvalidToken
	case !known:
		return claims, nil
	}
	claims.ExpiresAt = ends.Unix()
	if !time.Now().Before(ends) {
		return claims, ErrExpiredToken
	}
	return claims, nil
}

// refuse says why a token does not work, which is final (rc protocol §2).
func refuse(w http.ResponseWriter, token string, claims Claims, err error) {
	why := "invalid"
	if errors.Is(err, ErrExpiredToken) {
		why = "expired"
	}
	log.Printf("rc: refused agent %s (%q, user %q): %s token", shortID(TokenAgentID(token)), claims.Label, claims.UserID, why)
	w.Header().Set(refusedHeader, why)
	http.Error(w, why+" token", http.StatusUnauthorized)
}

// serveWaiting holds a connection that carries nothing from a machine whose
// pairing expired, and closes it when the machine should ask again.
func (h *Handler) serveWaiting(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		http.Error(w, "missing bearer token", http.StatusUnauthorized)
		return
	}
	id := TokenAgentID(token)
	// Before the token is looked at, so that extending it meanwhile is noticed.
	again, leave := h.expired.wait(id, pairing.ClientIP(r))
	defer leave()
	claims, err := h.claims(token)
	if err != nil && !errors.Is(err, ErrExpiredToken) {
		h.Settled(id)
		refuse(w, token, claims, err)
		return
	}
	ws, upErr := h.upgrader.Upgrade(w, r, nil)
	if upErr != nil {
		return
	}
	defer ws.Close()
	if err != nil {
		h.holdWaiting(ws, again)
	}
	_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(2*time.Second))
}

func (h *Handler) holdWaiting(ws *websocket.Conn, again <-chan struct{}) {
	ws.SetReadLimit(1024)
	alive := func(string) error { return ws.SetReadDeadline(time.Now().Add(2*waitingPing + 15*time.Second)) }
	_ = alive("")
	ws.SetPongHandler(alive)
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		for {
			if _, _, err := ws.NextReader(); err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(waitingPing)
	defer ping.Stop()
	for {
		select {
		case <-again:
			return
		case <-gone:
			return
		case <-ping.C:
			if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)) != nil {
				return
			}
		}
	}
}
