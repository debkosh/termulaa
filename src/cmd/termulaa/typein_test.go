package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTypeIntoPane(t *testing.T) {
	var gotPane, gotText string
	fail := false
	old := typeInto
	typeInto = func(pane, text string) error {
		if fail {
			return errors.New("no pane")
		}
		gotPane, gotText = pane, text
		return nil
	}
	t.Cleanup(func() { typeInto = old })

	post := func(body string) int {
		rec := httptest.NewRecorder()
		handleType(rec, httptest.NewRequest(http.MethodPost, "/api/type", strings.NewReader(body)))
		return rec.Code
	}
	if c := post(`{"pane":"%12","text":"yes,\n  but ask ux first"}`); c != http.StatusNoContent {
		t.Fatalf("typed: %d", c)
	}
	if gotPane != "%12" || gotText != "yes, but ask ux first" {
		t.Fatalf("typed %q into %q", gotText, gotPane)
	}
	for _, body := range []string{`{"pane":"12","text":"x"}`, `{"pane":"%1; rm","text":"x"}`, `{"pane":"%1","text":"  "}`, `nope`} {
		if c := post(body); c != http.StatusBadRequest {
			t.Errorf("%s: %d", body, c)
		}
	}
	if c := post(`{"pane":"%1","text":"` + strings.Repeat("a", typeTextMax+1) + `"}`); c != http.StatusRequestEntityTooLarge {
		t.Errorf("too long: %d", c)
	}
	fail = true
	if c := post(`{"pane":"%1","text":"x"}`); c != http.StatusNotFound {
		t.Errorf("gone pane: %d", c)
	}
}
