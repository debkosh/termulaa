package main

// `termulaa mcp`: `termulaa notify` as an MCP server on stdin and stdout, with
// one tool, so that an agent finds it by itself. JSON-RPC, one message a line.

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// mcpProgress is how often a call that waits says so: Claude Code gives up a
// call that is silent for half an hour.
const mcpProgress = time.Minute

const mcpNotify = `Tell the person who runs you something on their phone and on the web, and get their answer. They are often away from this computer, and do not see what you write here, nor a question dialog you open here.

Use it when:
- you need a decision, a permission or a fact from them to go on: reply "wait". The call returns their answer, which may take minutes or hours. If you can run calls in the background, go on with other work meanwhile.
- you are stuck and nothing is left to do without them: level "blocker", reply "wait".
- long work they asked for is finished: level "info", reply "none".
Do not use it for progress, or for what you can decide yourself.

The title is read aloud, so write one plain sentence that makes sense heard once: no code, paths or symbols, at most 200 characters. When you ask, name the choices in it ("Deploy now, or wait for the tests?"). Details go in the body. The answer is the person's own words, typed or spoken: if it is unclear, ask again the same way.`

// mcpWhen is what an agent is told before it has looked at the tool: some read
// a tool's description only once they want it.
const mcpWhen = `The person who runs you is often away from this computer. The notify tool reaches them on their phone and on the web, and returns their answer. When you need something from them and they said they are leaving, or may be away, ask with notify and reply "wait", not with a question dialog or at the end of your turn, which they would not see. Tell them with it when long work they asked for is finished.

To work on a site that needs their sign-in, use the browser agents share here: "termulaa help browser" says how, and "termulaa browser profiles" where they are signed in already.`

var mcpTool = map[string]any{
	"name":        "notify",
	"description": mcpNotify,
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"title"},
		"properties": map[string]any{
			"title":   map[string]any{"type": "string", "description": "One spoken sentence, at most 200 characters."},
			"body":    map[string]any{"type": "string", "description": "Details to read, if any."},
			"command": map[string]any{"type": "string", "description": "A command for them to run on this computer, such as one that needs their password: they copy it, and open a new terminal here to run it in. Say in the title what it is for, and reply wait. Never ask for the password."},
			"level": map[string]any{"type": "string", "enum": []string{"info", "decision", "blocker"},
				"description": "info: something is finished. decision: you need an answer. blocker: you are stopped. By default decision with reply wait, else info."},
			"reply": map[string]any{"type": "string", "enum": []string{byWait, byTerminal, byLink, byNone},
				"description": "wait: this call returns the answer; use it to ask. terminal: the answer is typed into your terminal as a prompt, later. link: they answer on the page in link. none: no answer. By default terminal if you run in one that termulaa can type into, else link if there is one, else none."},
			"link": map[string]any{"type": "string", "description": "What they open, if anything: the address of a page, or terminal for a new terminal on this computer, or browser for the browser agents share here."},
		},
	},
}

type mcpRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Version   string          `json:"protocolVersion"`
		RequestID json.RawMessage `json:"requestId"`
		Name      string          `json:"name"`
		Arguments struct{ Title, Body, Command, Level, Reply, Link string }
		Meta      struct {
			Progress json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	} `json:"params"`
}

type mcpServer struct {
	mu    sync.Mutex // of out and calls
	out   io.Writer
	calls map[string]context.CancelFunc
	key   string
}

func runMCP(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlags("mcp", stderr)
	if code, done := parse(fs, args); done {
		return code
	}
	s := &mcpServer{out: stdout, calls: map[string]context.CancelFunc{}, key: cmp.Or(claudeSession(), generateID())}
	ctx, stop := context.WithCancel(context.Background())
	var calls sync.WaitGroup
	defer calls.Wait()
	defer stop() // the agent is gone, and what it asked
	in := bufio.NewReader(stdin)
	for {
		line, err := in.ReadBytes('\n')
		var r mcpRequest
		if len(strings.TrimSpace(string(line))) == 0 {
		} else if json.Unmarshal(line, &r) != nil {
			s.fails(json.RawMessage("null"), -32700, "not a JSON-RPC request")
		} else if r.Method == "tools/call" && r.Params.Name == "notify" {
			call, done := context.WithCancel(ctx)
			s.mu.Lock()
			s.calls[string(r.ID)] = done
			s.mu.Unlock()
			calls.Go(func() { s.call(call, r) })
		} else {
			s.handle(r)
		}
		if err != nil {
			return 0
		}
	}
}

func (s *mcpServer) handle(r mcpRequest) {
	switch {
	case r.Method == "notifications/cancelled":
		s.over(r.Params.RequestID)
	case len(r.ID) == 0: // another notification
	case r.Method == "initialize":
		s.gives(r.ID, map[string]any{
			"protocolVersion": cmp.Or(r.Params.Version, "2025-06-18"),
			"capabilities":    map[string]any{"tools": struct{}{}},
			"serverInfo":      map[string]string{"name": "termulaa", "version": Version},
			"instructions":    mcpWhen,
		})
	case r.Method == "ping":
		s.gives(r.ID, struct{}{})
	case r.Method == "tools/list":
		s.gives(r.ID, map[string]any{"tools": []any{mcpTool}})
	case r.Method == "tools/call":
		s.fails(r.ID, -32602, "there is one tool, notify")
	default:
		s.fails(r.ID, -32601, "no such method: "+r.Method)
	}
}

// over ends a call, and says whether it was still going.
func (s *mcpServer) over(id json.RawMessage) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	stop, going := s.calls[string(id)]
	if going {
		stop()
		delete(s.calls, string(id))
	}
	return going
}

func (s *mcpServer) send(v map[string]any) {
	v["jsonrpc"] = "2.0"
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.out, "%s\n", plainJSON(v))
}

func (s *mcpServer) gives(id json.RawMessage, result any) {
	s.send(map[string]any{"id": id, "result": result})
}

func (s *mcpServer) fails(id json.RawMessage, code int, message string) {
	s.send(map[string]any{"id": id, "error": map[string]any{"code": code, "message": message}})
}

func (s *mcpServer) call(ctx context.Context, r mcpRequest) {
	if token := r.Params.Meta.Progress; len(token) > 0 {
		go func() {
			tick := time.NewTicker(mcpProgress)
			defer tick.Stop()
			for n := 1; ; n++ {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					s.send(map[string]any{"method": "notifications/progress", "params": map[string]any{
						"progressToken": token, "progress": n, "message": "waiting for the answer"}})
				}
			}
		}()
	}
	text, after, err := s.notify(ctx, r)
	if err != nil {
		text = err.Error()
	}
	if s.over(r.ID) { // a cancelled call gets no answer
		s.gives(r.ID, map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}, "isError": err != nil})
	}
	after()
}

func (s *mcpServer) notify(ctx context.Context, r mcpRequest) (text string, after func(), err error) {
	after = func() {}
	in := r.Params.Arguments
	level := "info"
	if in.Reply == byWait {
		level = "decision"
	}
	m := notifyMessage{V: 1, Level: cmp.Or(in.Level, level), Title: strings.TrimSpace(in.Title),
		Body: clipBytes(in.Body, notifyBodyMax), Link: in.Link, Key: s.key,
		Command: strings.TrimSpace(in.Command)}
	folder := claudeFolder()
	if folder == "" {
		folder, _ = os.Getwd()
	}
	m.From = defaultFrom(folder)
	if m.Title == "" || !notifyLevels[m.Level] {
		return "", after, errors.New("notify needs a title, and a level of info, decision or blocker")
	}
	if err := errors.Join(titleFits(m.Title), m.answerBy(in.Reply)); err != nil {
		return "", after, err
	}
	if err := m.openLink(); err != nil {
		return "", after, err
	}
	if m.Reply == byWait {
		answer, tell, err := m.ask(ctx, in.Body, false, func(err error) { fmt.Fprintln(os.Stderr, "termulaa:", err) })
		if err == nil {
			after = tell
		}
		return answer, after, err
	}
	_, listed := m.tellAgents(in.Body, false, "")
	if err := sendNotify(m); err != nil && (listed != nil || loadRCState().Token == "") {
		return "", after, err
	} else if err != nil {
		return "It is on the website. No phone was told: " + err.Error(), after, nil
	}
	return "Told.", after, nil
}
