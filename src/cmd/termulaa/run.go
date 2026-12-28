package main

// A command an agent needs the person for, as it asks for a password: they start
// it and type into it on a page of its own, and the agent is told how it ended
// (docs/run.md). None of it is saved.

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	runKept   = 10 * time.Minute // how long the page can still say how it ended
	runLook   = 100 * time.Millisecond
	runOutput = 1 << 20
	runMask   = "••••••"
)

type run struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Why     string `json:"why"`
	Folder  string `json:"folder"`

	mu     sync.Mutex
	state  string // "asked", then "running" and "ended", or "declined" or "gone"
	sess   *Session
	from   int64    // the agent is given the output from here on
	secret [][]byte // what was typed unseen, to keep out of that output
	over   chan struct{}
}

type runs struct {
	mu    sync.Mutex
	byID  map[string]*run
	shell string
}

func (rs *runs) get(w http.ResponseWriter, r *http.Request) *run {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	one := rs.byID[r.PathValue("id")]
	if one == nil {
		http.Error(w, "it is no longer there", http.StatusNotFound)
	}
	return one
}

// start runs the command. Not before: sudo, for one, gives up after five minutes.
func (one *run) start(shell string, cols, rows int) error {
	one.mu.Lock()
	defer one.mu.Unlock()
	if one.state != "asked" {
		return nil // another page of theirs was first
	}
	s, err := NewCommandSession(one.ID, shell, one.Command, one.Folder, cols, rows, "", 0, runOutput)
	if err != nil {
		return err
	}
	one.sess, one.state = s, "running"
	go func() {
		<-s.Done()
		one.end("ended")
	}()
	return nil
}

func (one *run) end(state string) {
	one.mu.Lock()
	defer one.mu.Unlock()
	if one.state == "asked" || one.state == "running" {
		one.state = state
		close(one.over)
	}
}

// typeLine sends a line in one piece, and one meant to stay unseen only while the
// command keeps it so: earlier or later the terminal would print it.
func (one *run) typeLine(text string, hidden bool) bool {
	one.mu.Lock()
	defer one.mu.Unlock()
	if one.sess == nil || !one.sess.IsAlive() || hidden != (one.sess.typing() == typingHidden) {
		return false
	}
	if hidden && text != "" {
		one.secret = append(one.secret, []byte(text))
	}
	one.sess.outMu.Lock()
	_, one.from = one.sess.scrollback.Dump()
	one.sess.outMu.Unlock()
	one.sess.WriteInput([]byte(text + "\r"))
	return true
}

func (one *run) result() map[string]any {
	one.mu.Lock()
	defer one.mu.Unlock()
	res := map[string]any{"state": one.state}
	if one.state == "ended" {
		out, _ := one.sess.scrollback.Since(one.from)
		for _, s := range one.secret {
			out = bytes.ReplaceAll(out, s, []byte(runMask))
		}
		res["code"], res["output"] = one.sess.ExitCode, out
	}
	one.secret = nil
	return res
}

func registerRunRoutes(mux *http.ServeMux, shell string) {
	rs := &runs{byID: map[string]*run{}, shell: shell}
	mux.HandleFunc("GET /run/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !isValidID(r.PathValue("id")) {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}
		serveUIPage(w, r)
	})
	mux.HandleFunc("POST /api/run", func(w http.ResponseWriter, r *http.Request) {
		one := &run{state: "asked", over: make(chan struct{})}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(one) != nil || one.Command == "" {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if st, err := os.Stat(one.Folder); err != nil || !st.IsDir() {
			http.Error(w, "no such folder: "+one.Folder, http.StatusBadRequest)
			return
		}
		one.ID = generateID()
		rs.mu.Lock()
		rs.byID[one.ID] = one
		rs.mu.Unlock()
		jsonResponse(w, one)
	})
	mux.HandleFunc("GET /api/run/{id}", func(w http.ResponseWriter, r *http.Request) {
		if one := rs.get(w, r); one != nil {
			one.mu.Lock()
			defer one.mu.Unlock()
			code := 0
			if one.state == "ended" {
				code = one.sess.ExitCode
			}
			jsonResponse(w, map[string]any{"name": one.Name, "command": one.Command, "why": one.Why, "folder": one.Folder, "state": one.state, "code": code})
		}
	})
	// The agent holds this open: once it is gone, so is what it asked for.
	mux.HandleFunc("POST /api/run/{id}/wait", func(w http.ResponseWriter, r *http.Request) {
		one := rs.get(w, r)
		if one == nil {
			return
		}
		_, _ = io.Copy(io.Discard, r.Body) // or its going away is not noticed
		select {
		case <-one.over:
			jsonResponse(w, one.result())
		case <-r.Context().Done():
			one.end("gone")
			one.mu.Lock()
			s := one.sess
			one.secret = nil
			one.mu.Unlock()
			if s != nil {
				s.Kill()
			}
		}
		time.AfterFunc(runKept, func() {
			rs.mu.Lock()
			delete(rs.byID, one.ID)
			rs.mu.Unlock()
		})
	})
	mux.HandleFunc("POST /api/run/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		one := rs.get(w, r)
		if one == nil {
			return
		}
		var size struct{ Cols, Rows int }
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&size)
		if err := one.start(rs.shell, min(max(size.Cols, 20), 500), min(max(size.Rows, 5), 200)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/run/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		one := rs.get(w, r)
		if one == nil {
			return
		}
		one.mu.Lock()
		s := one.sess
		one.mu.Unlock()
		if s == nil {
			one.end("declined")
		} else {
			go s.Kill()
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /ws/run/{id}", func(w http.ResponseWriter, r *http.Request) {
		one := rs.get(w, r)
		if one == nil {
			return
		}
		one.mu.Lock()
		s := one.sess
		one.mu.Unlock()
		if s == nil {
			http.Error(w, "it has not started", http.StatusConflict)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Printf("run: upgrade failed: %v", err)
			return
		}
		one.serve(conn, s)
	})
}

func (one *run) serve(conn *websocket.Conn, s *Session) {
	conn.SetReadLimit(64 << 10)
	armReadDeadline(conn)
	c := newWSClient(conn, "", "")
	go func() { c.writePump(s); conn.Close() }()
	s.AttachClient(c)
	close(c.joined)
	defer func() { close(c.done); s.DetachClient(c); conn.Close() }()
	go func() {
		look := time.NewTicker(runLook)
		defer look.Stop()
		for last := ""; ; {
			if now := s.typing(); now != last {
				last = now
				msg, _ := json.Marshal(map[string]string{"type": "typing", "how": now})
				c.queueText(msg)
			}
			select {
			case <-look.C:
			case <-c.done:
				return
			case <-s.Done():
				return
			}
		}
	}()
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var in struct {
			Type, Text string
			Hidden     bool
		}
		if json.Unmarshal(msg, &in) != nil {
			continue
		}
		switch in.Type {
		case "ping":
			c.queueText(slices.Clone(pongMsg))
		case "line":
			if !one.typeLine(in.Text, in.Hidden) {
				c.queueText([]byte(`{"type":"refused"}`))
			}
		}
	}
}
