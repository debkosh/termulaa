package main

// A command an agent needs the person for, as it asks for a password: they start
// it and type into it on a page of its own, and the agent is told how it ended
// (docs/run.md). None of it is saved.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	runKept     = 10 * time.Minute // how long the page can still say how it ended
	runUnwaited = time.Minute
	runLook     = 100 * time.Millisecond
	runOutput   = 1 << 20
	runMask     = "••••••"
)

type run struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Why     string `json:"why"`
	Folder  string `json:"folder"`

	mu     sync.Mutex
	env    []string // the agent's, so that the command finds what it would
	state  string   // "asked", then "running" and "ended", or "declined" or "gone"
	waited bool     // the agent waits: only then can it start, and only once
	sess   *Session // while it runs
	code   int
	from   int64    // the agent is given the output from here on
	secret [][]byte // what was typed unseen, to keep out of that output
	out    []byte
	over   chan struct{}
}

type runs struct {
	mu    sync.Mutex
	byID  map[string]*run
	shell string
}

func (rs *runs) forget(one *run) {
	rs.mu.Lock()
	delete(rs.byID, one.ID)
	rs.mu.Unlock()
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
	if !one.waited {
		return errors.New("the session is not waiting for it")
	}
	cmd := exec.Command(shell, "-c", one.Command)
	cmd.Env = one.env
	s, err := startSession(one.ID, cmd, one.Command, shell, one.Folder, cols, rows, "", 0, runOutput, nil)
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

// end settles it, and lets go of the terminal and of what was typed.
func (one *run) end(state string) {
	one.mu.Lock()
	defer one.mu.Unlock()
	if one.state != "asked" && one.state != "running" {
		return
	}
	one.state = state
	if state == "ended" {
		one.code = one.sess.ExitCode
		one.out, _ = one.sess.scrollback.Since(one.from)
		for _, s := range one.secret {
			one.out = bytes.ReplaceAll(one.out, s, []byte(runMask))
		}
	}
	one.sess, one.secret, one.env = nil, nil, nil
	close(one.over)
}

// typeLine sends a line in one piece, and one meant to stay unseen only while the
// terminal does not print it: earlier or later it would.
func (one *run) typeLine(text string, hidden bool) bool {
	one.mu.Lock()
	defer one.mu.Unlock()
	if one.sess == nil || !one.sess.IsAlive() || hidden != (one.sess.typing() != typingShown) {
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
		in := struct {
			*run
			Env []string
		}{run: &run{state: "asked", over: make(chan struct{})}}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in) != nil || in.Command == "" {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		one := in.run
		one.env = in.Env
		if st, err := os.Stat(one.Folder); err != nil || !st.IsDir() {
			http.Error(w, "no such folder: "+one.Folder, http.StatusBadRequest)
			return
		}
		one.ID = generateID()
		rs.mu.Lock()
		rs.byID[one.ID] = one
		rs.mu.Unlock()
		time.AfterFunc(runUnwaited, func() {
			one.mu.Lock()
			waited := one.waited
			one.mu.Unlock()
			if !waited {
				rs.forget(one)
			}
		})
		jsonResponse(w, one)
	})
	mux.HandleFunc("GET /api/run/{id}", func(w http.ResponseWriter, r *http.Request) {
		if one := rs.get(w, r); one != nil {
			one.mu.Lock()
			defer one.mu.Unlock()
			jsonResponse(w, map[string]any{"name": one.Name, "command": one.Command, "why": one.Why, "folder": one.Folder, "state": one.state, "code": one.code})
		}
	})
	// The agent holds this open: once it is gone, so is what it asked for.
	mux.HandleFunc("POST /api/run/{id}/wait", func(w http.ResponseWriter, r *http.Request) {
		one := rs.get(w, r)
		if one == nil {
			return
		}
		_, _ = io.Copy(io.Discard, r.Body) // or its going away is not noticed
		one.mu.Lock()
		second := one.waited
		one.waited = true
		one.mu.Unlock()
		if second {
			http.Error(w, "it is waited for already", http.StatusConflict)
			return
		}
		select {
		case <-one.over:
			one.mu.Lock()
			res := map[string]any{"state": one.state, "code": one.code, "output": one.out}
			one.out = nil
			one.mu.Unlock()
			jsonResponse(w, res)
		case <-r.Context().Done():
			one.mu.Lock()
			s := one.sess
			one.mu.Unlock()
			one.end("gone")
			if s != nil {
				s.Kill()
			}
		}
		time.AfterFunc(runKept, func() { rs.forget(one) })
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
