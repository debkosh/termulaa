package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMCP(t *testing.T) {
	r := newAgentRig(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s-1")
	in, w := io.Pipe()
	out, o := io.Pipe()
	ended := make(chan int, 1)
	go func() { ended <- runMCP(nil, in, o, os.Stderr); o.Close() }()
	lines := make(chan string, 10)
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			lines <- sc.Text()
		}
		close(lines)
	}()
	say := func(format string, args ...any) { fmt.Fprintf(w, format+"\n", args...) }
	hear := func(want ...string) {
		t.Helper()
		select {
		case line := <-lines:
			if !json.Valid([]byte(line)) {
				t.Fatalf("not JSON: %s", line)
			}
			for _, s := range want {
				if !strings.Contains(line, s) {
					t.Fatalf("got %s\nwant %s", line, s)
				}
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("nothing; want %s", want)
		}
	}
	call := func(id int, args string) {
		say(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"notify","arguments":%s}}`, id, args)
	}
	asked := func(title string) {
		t.Helper()
		r.until(title, func() bool { a := r.agent("s-1"); return a.Last == title && a.CanReply })
	}

	say(`{"jsonrpc":"2.0","id":0,"method":"server/discover"}`)
	hear(`"id":0`, `-32601`)
	say(`{"jsonrpc":"2.0","id":"a","method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`)
	hear(`"id":"a"`, `"protocolVersion":"2025-03-26"`, `"tools":{}`)
	say(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	say(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	hear(`"id":2`, `"name":"notify"`, `"inputSchema"`)
	say(`nonsense`)
	hear(`-32700`)

	call(3, `{"title":"Deploy now?","reply":"wait"}`)
	asked("Deploy now?")
	say(`{"jsonrpc":"2.0","id":4,"method":"ping"}`) // while a call waits
	hear(`"id":4`, `"result":{}`)
	call(5, `{"title":"The tests pass"}`)
	hear(`"id":5`, `"isError":false`)
	r.reply("s-1", "Yes, deploy")
	hear(`"id":3`, `"text":"Yes, deploy"`, `"isError":false`)

	call(6, `{"title":"Shall I go on?","reply":"wait"}`)
	asked("Shall I go on?")
	say(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":6}}`)
	r.until("the call is over", func() bool { return !r.agent("s-1").CanReply })
	call(7, `{"title":"x","reply":"link"}`)
	hear(`"id":7`, `"isError":true`, "needs the link")
	call(8, `{"title":"Still there?","reply":"wait"}`)
	asked("Still there?")
	w.Close() // the agent ends
	if code := <-ended; code != 0 || r.agent("s-1").CanReply {
		t.Fatalf("exit %d, %+v", code, r.agent("s-1"))
	}
}
