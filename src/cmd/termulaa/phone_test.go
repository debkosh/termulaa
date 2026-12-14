package main

import (
	"bufio"
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeApp answers like the app's bridge: the reply for each URI it knows, else an error.
func fakeApp(t *testing.T, replies map[string]string) {
	dir, err := os.MkdirTemp("", "tp") // t.TempDir is too long for a socket path on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "app.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	t.Setenv("TERMULAA_APP_SOCKET", sock)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			uri := strings.TrimSuffix(strings.TrimPrefix(line, "read "), "\n")
			if body, ok := replies[uri]; ok {
				c.Write([]byte("ok\n" + body))
			} else {
				c.Write([]byte("error not allowed to read " + uri + "\n"))
			}
			c.Close()
		}
	}()
}

func TestPhoneLogsAsksTheAppForThePackagesLogs(t *testing.T) {
	fakeApp(t, map[string]string{
		"content://dev.example.app.logs/list":         "timeline.log\nlogcat\n",
		"content://dev.example.app.logs/timeline.log": "line one\nline two\n",
	})
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"logs", "dev.example.app"}, "timeline.log\nlogcat\n"},
		{[]string{"logs", "dev.example.app", "timeline.log"}, "line one\nline two\n"},
		{[]string{"read", "content://dev.example.app.logs/timeline.log"}, "line one\nline two\n"},
	} {
		var out, errOut bytes.Buffer
		if code := runPhone(c.args, &out, &errOut); code != 0 || out.String() != c.want {
			t.Fatalf("%v: exit %d, out %q, err %q", c.args, code, out.String(), errOut.String())
		}
	}
}

func TestPhoneReportsWhatTheAppRefused(t *testing.T) {
	fakeApp(t, nil)
	var out, errOut bytes.Buffer
	code := runPhone([]string{"logs", "dev.example.app", "crash.log"}, &out, &errOut)
	if code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "not allowed to read content://dev.example.app.logs/crash.log") {
		t.Fatalf("exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
}

func TestPhoneRefusesBadArgumentsAndAMissingApp(t *testing.T) {
	for _, args := range [][]string{nil, {"logs"}, {"logs", "noDots"}, {"logs", "dev.example.app", "../x"}, {"read", "file:///etc/hosts"}} {
		var out, errOut bytes.Buffer
		if code := runPhone(args, &out, &errOut); code != exitUsage {
			t.Fatalf("%v: exit %d, want %d", args, code, exitUsage)
		}
	}
	t.Setenv("TERMULAA_APP_SOCKET", "")
	var out, errOut bytes.Buffer
	if code := runPhone([]string{"logs", "dev.example.app"}, &out, &errOut); code != 1 {
		t.Fatalf("no app socket: exit %d, want 1", code)
	}
	t.Setenv("TERMULAA_APP_SOCKET", filepath.Join(os.TempDir(), "no-such-termulaa.sock"))
	if code := runPhone([]string{"logs", "dev.example.app"}, &out, &errOut); code != exitTransport {
		t.Fatalf("app not answering: exit %d, want %d", code, exitTransport)
	}
}
