package main

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// refusingServer takes only the token "good" and records when it was asked.
type refusingServer struct {
	*httptest.Server
	mu      sync.Mutex
	refused []time.Time
	open    int
}

func newRefusingServer(t *testing.T) *refusingServer {
	t.Helper()
	s := &refusingServer{}
	up := websocket.Upgrader{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			s.mu.Lock()
			s.refused = append(s.refused, time.Now())
			s.mu.Unlock()
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		s.mu.Lock()
		s.open++
		s.mu.Unlock()
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *refusingServer) counts() (refused, open int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.refused), s.open
}

func setRefusedWaits(t *testing.T, first, most, poll time.Duration) {
	a, b, c := firstRefusedWait, maxRefusedWait, rePairedPoll
	firstRefusedWait, maxRefusedWait, rePairedPoll = first, most, poll
	t.Cleanup(func() { firstRefusedWait, maxRefusedWait, rePairedPoll = a, b, c })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestRefusedAgentStaysUpAndAsksLessAndLess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setRefusedWaits(t, 100*time.Millisecond, 400*time.Millisecond, 20*time.Millisecond)
	s := newRefusingServer(t)

	done := make(chan error, 1)
	go func() {
		done <- runTunnelAgent(TunnelConfig{Server: s.URL, Token: "gone", Target: "127.0.0.1:1", Tunnels: 4})
	}()

	waitFor(t, "five refusals", func() bool { n, _ := s.counts(); return n >= 5 })
	s.mu.Lock()
	at := append([]time.Time(nil), s.refused...)
	s.mu.Unlock()
	for i, want := range []time.Duration{100, 200, 400, 400} {
		if gap := at[i+1].Sub(at[i]); gap < want*time.Millisecond {
			t.Errorf("wait %d was %s, want at least %dms: one request each time, and longer each time", i, gap, want)
		}
	}
	select {
	case err := <-done:
		t.Fatalf("the agent exited (%v); a service manager would start it again at once", err)
	default:
	}

	if err := saveRCState(rcState{Server: s.URL, Token: "good"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "all four tunnels after pairing again", func() bool { _, n := s.counts(); return n == 4 })
}

func TestRefusedAgentNoticesANewPairingDuringALongWait(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setRefusedWaits(t, time.Hour, time.Hour, 20*time.Millisecond)
	s := newRefusingServer(t)
	go runTunnelAgent(TunnelConfig{Server: s.URL, Token: "gone", Target: "127.0.0.1:1", Tunnels: 2})
	waitFor(t, "the first refusal", func() bool { n, _ := s.counts(); return n == 1 })
	time.Sleep(50 * time.Millisecond)
	if err := saveRCState(rcState{Server: s.URL, Token: "good"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both tunnels", func() bool { _, n := s.counts(); return n == 2 })
	if n, _ := s.counts(); n != 1 {
		t.Fatalf("asked %d times with the refused token, want 1", n)
	}
}
