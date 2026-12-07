package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

type redeemCall struct {
	method, path, code, label string
}

func fakeRedeemServer(t *testing.T, status int, body string) (*httptest.Server, *[]redeemCall) {
	t.Helper()
	var calls []redeemCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Code, Label string }
		json.NewDecoder(r.Body).Decode(&in)
		calls = append(calls, redeemCall{r.Method, r.URL.Path, in.Code, in.Label})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestRedeemCodeSavesTokenServerAndLabel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv, calls := fakeRedeemServer(t, 200, `{"token":"tok-from-code","expires_at":"2027-12-07T00:00:00Z"}`)

	err := runTunnelAgent(TunnelConfig{Server: srv.URL, Code: "abc-def ghj", Label: " box-1 ", SaveOnly: true})
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	want := []redeemCall{{"POST", "/rc/api/redeem", "abc-def ghj", "box-1"}}
	if len(*calls) != 1 || (*calls)[0] != want[0] {
		t.Fatalf("calls = %+v, want %+v", *calls, want)
	}
	got := loadRCState()
	if got != (rcState{Server: srv.URL, Token: "tok-from-code", Label: "box-1"}) {
		t.Fatalf("saved state = %+v", got)
	}
}

func TestRedeemCodeLabelFallsBackToSavedThenHostname(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv, calls := fakeRedeemServer(t, 200, `{"token":"t","expires_at":"x"}`)

	if err := runTunnelAgent(TunnelConfig{Server: srv.URL, Code: "C", SaveOnly: true}); err != nil {
		t.Fatal(err)
	}
	if err := saveRCState(rcState{Server: srv.URL, Token: "old", Label: "saved-label"}); err != nil {
		t.Fatal(err)
	}
	if err := runTunnelAgent(TunnelConfig{Server: srv.URL, Code: "C", SaveOnly: true}); err != nil {
		t.Fatal(err)
	}
	hn, _ := os.Hostname()
	if (*calls)[0].label != hn || (*calls)[1].label != "saved-label" {
		t.Fatalf("labels = %q, %q; want %q, %q", (*calls)[0].label, (*calls)[1].label, hn, "saved-label")
	}
	if loadRCState().Token != "t" {
		t.Fatal("token not replaced by the redeemed one")
	}
}

func TestRedeemCodeErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"invalid", 401, `{"error":"invalid or expired code"}`, "invalid or expired; mint a new one at "},
		{"throttled", 429, `{"error":"too many requests"}`, "too many pairing attempts"},
		{"unsupported", 404, `not found`, "does not offer pairing codes"},
		{"other", 500, `{"error":"boom"}`, "500 Internal Server Error boom"},
		{"no token", 200, `{}`, "failed: 200 OK"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			srv, _ := fakeRedeemServer(t, c.status, c.body)
			err := runTunnelAgent(TunnelConfig{Server: srv.URL, Code: "ABC-DEF-GHJ", SaveOnly: true})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
			if strings.Contains(err.Error(), "\n") {
				t.Fatalf("error must be one line: %q", err)
			}
			if c.status == 401 && !strings.Contains(err.Error(), srv.URL+"/rc") {
				t.Fatalf("401 error must name %s/rc: %v", srv.URL, err)
			}
			if loadRCState().Token != "" {
				t.Fatal("nothing may be saved when the redeem fails")
			}
		})
	}
}

func TestRedeemCodeNetworkError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	err := runTunnelAgent(TunnelConfig{Server: url, Code: "ABC", SaveOnly: true})
	if err == nil || !strings.Contains(err.Error(), "could not reach "+url) {
		t.Fatalf("err = %v, want a could-not-reach error", err)
	}
}

func TestRedeemCodeConflictsWithToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv, calls := fakeRedeemServer(t, 200, `{"token":"t"}`)
	err := runTunnelAgent(TunnelConfig{Server: srv.URL, Code: "ABC", Token: "tok", SaveOnly: true})
	if err == nil || !strings.Contains(err.Error(), "-rc-code and -rc-token cannot be used together") {
		t.Fatalf("err = %v, want the conflict error", err)
	}
	if len(*calls) != 0 {
		t.Fatal("must not redeem when the flags conflict")
	}
}
