package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestPairingWarnsOnceInItsLastWeek(t *testing.T) {
	r := newRelay(t)
	warn := func(end time.Time) error { return warnPairingEnds(end, "laptop", r.url) }
	day := 24 * time.Hour
	end := time.Now().Add(7*day - time.Hour).Truncate(time.Second)

	// No phone yet: it is not counted as told.
	if err := warn(end); err == nil {
		t.Fatal("told nobody, and said nothing")
	}
	id := r.phone("/phone")
	for _, not := range []time.Time{{}, time.Now().Add(-time.Hour), time.Now().Add(8 * day)} {
		if err := warn(not); err != nil || len(r.got["/phone"]) != 0 {
			t.Fatalf("end %v: sent %d, %v", not, len(r.got["/phone"]), err)
		}
	}
	for range 3 { // each a restart: only the disk remembers
		if err := warn(end); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.got["/phone"]) != 1 {
		t.Fatalf("sent %d times, want once", len(r.got["/phone"]))
	}
	m := open(t, id, r.got["/phone"][0])
	if m.Title != "The pairing of laptop ends in 7 days. Pair it again to keep reaching it." || m.Link != r.url+"/rc" || m.Pane != "" {
		t.Errorf("message: %+v", m)
	}
	if err := warn(end.Add(-5 * day)); err != nil || len(r.got["/phone"]) != 2 {
		t.Errorf("another pairing: sent %d, %v", len(r.got["/phone"]), err)
	}
}

// TestPairingEndReachesTheWatcher: the date comes with the tunnel, and a tunnel
// that then stays up is still warned about when its last week begins.
func TestPairingEndReachesTheWatcher(t *testing.T) {
	r := newRelay(t)
	r.phone("/phone")
	end := time.Now().Add(pairingWarning + 2*time.Second).Truncate(time.Second).Add(time.Second)
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ws, err := up.Upgrade(w, req, http.Header{pairingEndsHeader: {end.UTC().Format(time.RFC3339)}})
		if err != nil {
			return
		}
		defer ws.Close()
		_, _, _ = ws.ReadMessage() // until the agent leaves
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ends := make(chan time.Time)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		watchPairing(ctx, ends, 50*time.Millisecond, "laptop", r.url)
	}()
	dialed := make(chan error, 1)
	go func() {
		dialed <- dialAndServeTunnel(ctx, tunnelParams{dialer: rcDialer(false), server: srv.URL, token: "opaque", label: "laptop",
			port: "1", target: "127.0.0.1:1", status: &poolStatus{total: 1}, ends: ends})
	}()
	time.Sleep(time.Until(end.Add(-pairingWarning)) + 500*time.Millisecond)
	cancel()
	<-watched
	<-dialed
	if n := len(r.got["/phone"]); n != 1 {
		t.Fatalf("sent %d, want 1: %s", n, strings.Join(r.got["/phone"], " "))
	}
}
