package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wavBytes(n int) []byte {
	b := make([]byte, 44+n)
	copy(b, "RIFF")
	copy(b[8:], "WAVEfmt ")
	return b
}

func TestTranscribe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var gotPrompt string
	var gotLen int
	var fail error
	old := transcribeWAV
	transcribeWAV = func(_ context.Context, wav []byte, prompt string) (string, error) {
		if fail != nil {
			return "", fail
		}
		gotPrompt, gotLen = prompt, len(wav)
		return "haan, theek hai", nil
	}
	t.Cleanup(func() { transcribeWAV = old })

	post := func(body []byte) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handleTranscribe(rec, httptest.NewRequest(http.MethodPost, "/api/transcribe", strings.NewReader(string(body))))
		return rec
	}
	rec := post(wavBytes(3200))
	if rec.Code != http.StatusOK {
		t.Fatalf("transcribed: %d %s", rec.Code, rec.Body)
	}
	var got struct{ Text string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Text != "haan, theek hai" {
		t.Fatalf("answer %q (%v)", rec.Body, err)
	}
	if gotLen != 44+3200 || !strings.Contains(gotPrompt, "termulaa") || !strings.Contains(gotPrompt, "kal subah") {
		t.Fatalf("whisper got %d bytes, prompt %q", gotLen, gotPrompt)
	}
	// The defaults were written for him to edit; his edits are read next time.
	path := filepath.Join(os.Getenv("HOME"), ".termulaa", "vocabulary.txt")
	if err := os.WriteFile(path, []byte("# mine\nzorblax\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	post(wavBytes(10))
	if gotPrompt != "Sudipta talks to his Claude Code sessions about zorblax." {
		t.Fatalf("prompt after edit: %q", gotPrompt)
	}

	if c := post([]byte("not audio at all, just some text here that is long enough to pass")).Code; c != http.StatusBadRequest {
		t.Errorf("not a wav: %d", c)
	}
	if c := post(wavBytes(transcribeMax)).Code; c != http.StatusRequestEntityTooLarge {
		t.Errorf("too long: %d", c)
	}
	fail = errModelDownloading{42}
	if rec := post(wavBytes(10)); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "42 percent") {
		t.Errorf("downloading: %d %s", rec.Code, rec.Body)
	}
	fail = errors.New("boom")
	if c := post(wavBytes(10)).Code; c != http.StatusInternalServerError {
		t.Errorf("failed: %d", c)
	}
}

func TestWhisperPromptStaysShort(t *testing.T) {
	var many []string
	for i := 0; i < 500; i++ {
		many = append(many, "word")
	}
	p := whisperPrompt(many)
	if len(p) > promptMax+1 || !strings.HasSuffix(p, "word.") {
		t.Fatalf("prompt %d chars: %q", len(p), p[len(p)-20:])
	}
}
