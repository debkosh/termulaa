package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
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
	"time"

	"filippo.io/age"
)

func raw64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, section 5.
func TestSealIsTheStandards(t *testing.T) {
	b := pushBrowser{P256dh: "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", Auth: "BTBZMqHH6r4Tts7J_aSIgg"}
	key, err := ecdh.P256().NewPrivateKey(raw64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.seal([]byte("When I grow up, I want to be a watermelon"), key, raw64(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if s := base64.RawURLEncoding.EncodeToString(got); s != want {
		t.Fatalf("sealed\n%s\nwant\n%s", s, want)
	}
}

// unseal is what the iPhone does.
func unseal(t *testing.T, key *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	salt, ours, sealed := body[:16], body[21:86], body[86:]
	from, err := ecdh.P256().NewPublicKey(ours)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := key.ECDH(from)
	secret, _ := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(key.PublicKey().Bytes())+string(ours), 32)
	cek, _ := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		t.Fatalf("the iPhone cannot open it: %v", err)
	}
	return bytes.TrimSuffix(plain, []byte{2})
}

func TestNotifyTellsPhonesAndBrowsers(t *testing.T) {
	phone, _ := age.GenerateX25519Identity()
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	var toPhone []string
	var toBrowser [][]byte
	answer, atPhone := http.StatusNoContent, http.StatusOK
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("GET /rc/api/notify", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"phones": []notifyConfig{{Endpoint: srv.URL + "/phone", Recipient: phone.Recipient().String()}},
			"browsers": []pushBrowser{{Endpoint: srv.URL + "/browser",
				P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(auth)}},
		})
	})
	mux.HandleFunc("POST /phone", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		toPhone = append(toPhone, string(b))
		w.WriteHeader(atPhone)
	})
	mux.HandleFunc("POST /browser", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		toBrowser = append(toBrowser, b)
		w.WriteHeader(answer)
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KEYKOSH_ROOT", "")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	if err := os.MkdirAll(filepath.Join(home, ".termulaa"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rcStatePath(), fmt.Appendf(nil, `{"server":%q,"token":"machine","label":"studio"}`, srv.URL), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errb bytes.Buffer
	// With a link of its own: a command without one opens a terminal on the real termulaa.
	if code := runClient([]string{"notify", "decision", "Ship it?", "-from", "[shop] release", "-key", "a key/1", "-body", "the details", "-command", "make secret", "-link", srv.URL}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if len(toPhone) != 1 || len(toBrowser) != 1 {
		t.Fatalf("%d to the phone, %d to the browser", len(toPhone), len(toBrowser))
	}
	if m := open(t, phone, toPhone[0]); m.Title != "Ship it?" {
		t.Errorf("the phone got %+v", m)
	}
	plain := unseal(t, key, auth, toBrowser[0])
	var note pushNote
	if err := json.Unmarshal(plain, &note); err != nil {
		t.Fatal(err)
	}
	machine := fmt.Sprintf("%x", sha256.Sum256([]byte("machine")))[:8]
	if want := (pushNote{Title: "[shop] release", Body: "Ship it?", Machine: machine, Agent: "a key/1", Asks: true}); note != want {
		t.Errorf("the browser shows %+v, want %+v", note, want)
	}
	if strings.Contains(string(plain), "details") || strings.Contains(string(plain), "secret") {
		t.Errorf("the push has what only the app is to show: %s", plain)
	}

	if code := runClient([]string{"notify", "-cancel", "a key/1"}, &out, &errb); code != 0 {
		t.Fatalf("cancel exit %d: %s", code, errb.String())
	}
	if len(toPhone) != 2 || len(toBrowser) != 1 {
		t.Errorf("a cancel: %d to the phone, %d to the browser", len(toPhone), len(toBrowser))
	}

	answer, toPhone = http.StatusGone, nil
	if err := sendNotify(notifyMessage{V: 1, Level: "info", Title: "Done.", Key: "k"}); err != nil {
		t.Errorf("the phone was told, and an iPhone that is gone made it fail: %v", err)
	}
	m := notifyMessage{V: 1, Level: "decision", Title: "Tea?", From: "x", Key: "asks", Reply: byWait}
	got := make(chan string, 1)
	go func() {
		answer, after, err := m.ask(context.Background(), "", false, func(err error) { t.Errorf("the asker is warned: %v", err) })
		if err != nil {
			t.Error(err)
		}
		after()
		got <- answer
	}()
	for end := time.Now().Add(5 * time.Second); len(got) == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		_ = changeAgent("asks", func(a *agentFile) bool {
			if a.Question == "" || a.Answer != "" {
				return false
			}
			a.Answer, a.State = "Yes", finished
			return true
		})
	}
	if len(got) == 0 {
		t.Fatal("no answer came")
	}
	if <-got != "Yes" || len(toPhone) != 3 || open(t, phone, toPhone[2]).Cancel != "asks" {
		t.Errorf("the phone still shows an answered question: it got %d messages", len(toPhone))
	}

	atPhone, errb = http.StatusBadGateway, bytes.Buffer{}
	if code := runClient([]string{"notify", "info", "Done.", "-key", "k"}, &out, &errb); code == 0 || !strings.Contains(errb.String(), "502") || !strings.Contains(errb.String(), "410") {
		t.Errorf("nobody was told: exit %d, %q", code, errb.String())
	}
}

// The warning that a pairing ends is on no list, so it leads to where to pair.
func TestPushOfWhatIsNotListedLeadsToItsLink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	n := notifyMessage{Level: "decision", From: "termulaa", Key: "pairing-studio", Link: "https://relay.example/terminals"}.pushNote()
	if n.Page != "https://relay.example/terminals" || n.Asks {
		t.Fatalf("%+v", n)
	}
}

func TestLongestNoteFitsAPush(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	b := pushBrowser{P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 16))}
	plain, _ := json.Marshal(notifyMessage{Title: strings.Repeat("😀", notifyTitleMax), From: strings.Repeat("é", 200), Key: strings.Repeat("k", 200)}.pushNote())
	sealed, err := b.seal(plain, key, make([]byte, 16))
	if err != nil || len(sealed) > 4096 {
		t.Fatalf("%d bytes, %v", len(sealed), err)
	}
}
