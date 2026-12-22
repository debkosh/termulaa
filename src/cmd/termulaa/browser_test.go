package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

// A sign-in asked for tells the phone, with the browser's page on the server
// when the machine is paired, and takes it back once it is answered.
func TestBrowserLoginTellsThePhone(t *testing.T) {
	for _, tc := range []struct{ name, rc, link, reply string }{
		{"paired", `{"server":"https://relay.test/","token":"abc"}`,
			"https://relay.test/rc/t/ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad/browser", byLink},
		{"not paired", "", "", byNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("KEYKOSH_ROOT", "")
			key, err := age.GenerateX25519Identity()
			if err != nil {
				t.Fatal(err)
			}
			var got []notifyMessage
			phone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				plain, err := age.Decrypt(base64.NewDecoder(base64.StdEncoding, r.Body), key)
				if err != nil {
					t.Error(err)
					return
				}
				data, _ := io.ReadAll(plain)
				var m notifyMessage
				_ = json.Unmarshal(data, &m)
				got = append(got, m)
			}))
			defer phone.Close()
			var asking agentFile
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asking, _ = findAgent("me")
				fmt.Fprint(w, `{"ok":true,"url":"https://portal.test/home"}`)
			}))
			defer server.Close()
			write := func(name, text string) {
				path := filepath.Join(home, ".termulaa", name)
				_ = os.MkdirAll(filepath.Dir(path), 0o700)
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write("notify.env", "NOTIFY_ENDPOINT="+phone.URL+"\nNOTIFY_RECIPIENT="+key.Recipient().String()+"\n")
			if tc.rc != "" {
				write("rc.json", tc.rc)
			}
			var stderr strings.Builder
			ok, at, err := browserLogin(strings.TrimPrefix(server.URL, "http://"), "https://portal.test/login", "why", "me", "agent", sharedProfile, &stderr)
			if !ok || at != "https://portal.test/home" || err != nil || stderr.Len() > 0 {
				t.Fatalf("%v %q %v, told %q", ok, at, err, stderr.String())
			}
			if len(got) != 2 || got[0].Link != tc.link || got[0].replyBy() != tc.reply || got[1].Cancel != got[0].Key {
				t.Fatalf("the phone got %+v", got)
			}
			if asking.State != needsYou || asking.Link != tc.link || asking.Reply != tc.reply {
				t.Fatalf("while asked, the agent is %+v", asking)
			}
			if a, _ := findAgent("me"); a.State == needsYou {
				t.Fatalf("answered, the agent is %+v", a)
			}
		})
	}
}
