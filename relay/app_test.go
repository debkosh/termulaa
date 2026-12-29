package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/debkosh/signin"
	"github.com/debkosh/termulaa/relay/internal/store"
	"github.com/debkosh/termulaa/relay/internal/tunnel"
	"github.com/gorilla/websocket"
)

var machineKey = []byte("0123456789abcdef0123456789abcdef")

type site struct {
	t   *testing.T
	url string
	db  *store.Store
	app *app
}

func newSite(t *testing.T) *site {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ts := httptest.NewUnstartedServer(nil)
	base := "http://" + ts.Listener.Addr().String()
	a, err := newApp(db, []byte("sessions"), machineKey, base)
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = a.handler()
	ts.Start()
	t.Cleanup(ts.Close)
	return &site{t: t, url: base, db: db, app: a}
}

// person is a browser signed in as a user made on the command line.
func (s *site) person(name string) (*http.Client, signin.User) {
	s.t.Helper()
	if err := signin.UserCommand(context.Background(), s.db.Users, []string{"add", name}, strings.NewReader("long enough\n"), io.Discard); err != nil {
		s.t.Fatal(err)
	}
	u, err := s.db.UserByUsername(context.Background(), name)
	if err != nil {
		s.t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if page := s.post(c, "/auth/local", url.Values{"username": {name}, "password": {"long enough"}}); !strings.Contains(page, "Sign out") {
		s.t.Fatalf("%s did not sign in:\n%s", name, page)
	}
	return c, u
}

func (s *site) post(c *http.Client, path string, form url.Values) string {
	s.t.Helper()
	res, err := c.PostForm(s.url+path, form)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func (s *site) get(c *http.Client, path string) string {
	s.t.Helper()
	res, err := c.Get(s.url + path)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

// call is a device's request: JSON, with its token and no cookie unless c has one.
func (s *site) call(c *http.Client, method, path, token, body string, out any) *http.Response {
	s.t.Helper()
	req, _ := http.NewRequest(method, s.url+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			s.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return res
}

var deviceCodeRE = regexp.MustCompile(`<p class="code">([A-Z2-9]{3}-[A-Z2-9]{3}-[A-Z2-9]{3})</p>`)

func (s *site) deviceCode(c *http.Client) string {
	s.t.Helper()
	m := deviceCodeRE.FindStringSubmatch(s.post(c, "/settings/code", nil))
	if m == nil {
		s.t.Fatal("the Settings page showed no code")
	}
	return m[1]
}

type redeemed struct {
	Token string `json:"token"`
	User  struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Local    bool   `json:"local"`
	} `json:"user"`
}

func (s *site) pairPhone(c *http.Client, label string) redeemed {
	s.t.Helper()
	var got redeemed
	res := s.call(http.DefaultClient, "POST", "/api/app/redeem", "", `{"code":"`+s.deviceCode(c)+`","label":"`+label+`"}`, &got)
	if res.StatusCode != http.StatusOK {
		s.t.Fatalf("redeem = %d", res.StatusCode)
	}
	return got
}

func TestPhonePairsAndKeepsSignedIn(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	code := s.deviceCode(ada)

	// The app sends the code as typed, and keeps the one cookie it knows.
	var got redeemed
	res := s.call(http.DefaultClient, "POST", "/api/app/redeem", "", `{"code":"`+strings.ToLower(code)+`","label":"Pixel 9"}`, &got)
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(got.Token, "mat_") || got.User.ID != user.ID || got.User.Username != "ada" || !got.User.Local {
		t.Fatalf("redeem = %d %+v", res.StatusCode, got)
	}
	if names := cookieNames(res); len(names) != 1 || names[0] != "memd_session" {
		t.Fatalf("redeem set cookies %v", names)
	}
	if res := s.call(http.DefaultClient, "POST", "/api/app/redeem", "", `{"code":"`+code+`"}`, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("second redeem = %d", res.StatusCode)
	}

	jar, _ := cookiejar.New(nil)
	phone := &http.Client{Jar: jar}
	var session struct {
		User     *struct{ ID string } `json:"user"`
		Features struct{ RC bool }    `json:"features"`
	}
	if s.call(phone, "GET", "/api/session", "", "", &session); session.User != nil || !session.Features.RC {
		t.Fatalf("session before signing in = %+v", session)
	}
	if res := s.call(phone, "GET", "/rc/api/agents", "", "", nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("agents before signing in = %d", res.StatusCode)
	}
	if res := s.call(phone, "POST", "/api/app/session", got.Token, "", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("session = %d", res.StatusCode)
	}
	if s.call(phone, "GET", "/api/session", "", "", &session); session.User == nil || session.User.ID != user.ID {
		t.Fatalf("session = %+v", session)
	}
	if res := s.call(phone, "GET", "/rc/api/agents", "", "", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("agents = %d", res.StatusCode)
	}
	if page := s.get(ada, "/settings"); !strings.Contains(page, "Pixel 9") || !strings.Contains(page, "last used just now") {
		t.Fatalf("settings page:\n%s", page)
	}
}

func cookieNames(res *http.Response) (names []string) {
	for _, c := range res.Cookies() {
		names = append(names, c.Name)
	}
	return names
}

func TestCodesExpireAndGuessesAreThrottled(t *testing.T) {
	s := newSite(t)
	ada, _ := s.person("ada")
	code := s.deviceCode(ada)
	s.app.codes.Now = func() time.Time { return time.Now().Add(pairingCodeTTL + time.Second) }
	var miss struct{ Error string }
	if res := s.call(http.DefaultClient, "POST", "/api/app/redeem", "", `{"code":"`+code+`"}`, &miss); res.StatusCode != http.StatusUnauthorized || miss.Error != "invalid or expired code" {
		t.Fatalf("expired code = %d %+v", res.StatusCode, miss)
	}
	for i := 1; i < redeemAttemptsPerWindow; i++ {
		if res := s.call(http.DefaultClient, "POST", "/api/app/redeem", "", `{"code":"WRONGCODE"}`, nil); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, res.StatusCode)
		}
	}
	if res := s.call(http.DefaultClient, "POST", "/api/app/redeem", "", `{"code":"WRONGCODE"}`, nil); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("over the limit = %d", res.StatusCode)
	}
}

func TestDeviceTokenEnds(t *testing.T) {
	ctx := context.Background()
	s := newSite(t)
	ada, user := s.person("ada")
	bob, _ := s.person("bob")
	session := func(token string) int {
		return s.call(http.DefaultClient, "POST", "/api/app/session", token, "", nil).StatusCode
	}
	if session("") != http.StatusUnauthorized || session("mat_unknown") != http.StatusUnauthorized {
		t.Fatal("no token, or an unknown one, got a session")
	}

	// Un-paired on the page, by its owner only.
	first := s.pairPhone(ada, "first")
	jar, _ := cookiejar.New(nil)
	phone := &http.Client{Jar: jar}
	s.call(phone, "POST", "/api/app/session", first.Token, "", nil)
	machines := func() int { return s.call(phone, "GET", "/rc/api/agents", "", "", nil).StatusCode }
	if got := machines(); got != http.StatusOK {
		t.Fatalf("paired phone's machines = %d", got)
	}
	tokens, _ := s.db.ListAppTokens(ctx, user.ID)
	s.post(bob, "/settings/devices/"+tokens[0].ID+"/unpair", nil)
	if got := session(first.Token); got != http.StatusOK {
		t.Fatalf("bob un-paired ada's phone: %d", got)
	}
	s.post(ada, "/settings/devices/"+tokens[0].ID+"/unpair", nil)
	if got := session(first.Token); got != http.StatusUnauthorized {
		t.Fatalf("un-paired phone = %d", got)
	}
	if got := machines(); got != http.StatusUnauthorized {
		t.Fatalf("un-paired phone's machines, with the session it has = %d", got)
	}

	// Signed out by itself.
	second := s.pairPhone(ada, "second")
	for _, want := range []int{http.StatusNoContent, http.StatusUnauthorized} {
		if res := s.call(http.DefaultClient, "DELETE", "/api/app/tokens/self", second.Token, "", nil); res.StatusCode != want {
			t.Fatalf("sign out = %d, want %d", res.StatusCode, want)
		}
	}

	// Its user disabled.
	third := s.pairPhone(ada, "third")
	if err := s.db.SetUserDisabled(ctx, user.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := session(third.Token); got != http.StatusUnauthorized {
		t.Fatalf("disabled user's phone = %d", got)
	}
}

func TestPasswordSignInFromThePhone(t *testing.T) {
	s := newSite(t)
	s.person("ada")
	if res := s.call(http.DefaultClient, "POST", "/api/auth/login", "", `{"username":"ada","password":"wrong"}`, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d", res.StatusCode)
	}
	res := s.call(http.DefaultClient, "POST", "/api/auth/login", "", `{"username":"ada","password":"long enough"}`, nil)
	if names := cookieNames(res); res.StatusCode != http.StatusOK || len(names) != 1 || names[0] != "memd_session" {
		t.Fatalf("login = %d, cookies %v", res.StatusCode, names)
	}
}

// TestPhoneReachesItsMachines: a phone gives its key once, and every machine of
// its owner, and nobody else's, learns where to send.
func TestPhoneReachesItsMachines(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	_, other := s.person("bob")
	phone := s.pairPhone(ada, "Pixel 9")
	key := "age1" + strings.Repeat("q", 58)

	if res := s.call(http.DefaultClient, "PUT", "/api/app/notify", "", `{"recipient":"`+key+`"}`, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without a token = %d", res.StatusCode)
	}
	if res := s.call(http.DefaultClient, "PUT", "/api/app/notify", phone.Token, `{"recipient":"nonsense"}`, nil); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad key = %d", res.StatusCode)
	}
	var made, again struct{ URL string }
	s.call(http.DefaultClient, "PUT", "/api/app/notify", phone.Token, `{"recipient":"`+key+`"}`, &made)
	s.call(http.DefaultClient, "PUT", "/api/app/notify", phone.Token, `{"recipient":"`+key+`"}`, &again)
	if !strings.HasPrefix(made.URL, s.url+"/notify/") || again != made {
		t.Fatalf("channel = %+v, then %+v", made, again)
	}

	type answer struct {
		Phones []struct{ Endpoint, Recipient string }
	}
	phones := func(userID string) (got answer) {
		token, _, err := tunnel.MintToken(machineKey, userID, "laptop", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		s.call(http.DefaultClient, "GET", "/rc/api/notify", token, "", &got)
		return got
	}
	if got := phones(user.ID); len(got.Phones) != 1 || got.Phones[0].Endpoint != made.URL || got.Phones[0].Recipient != key {
		t.Fatalf("ada's machine sees %+v", got)
	}
	if got := phones(other.ID); len(got.Phones) != 0 {
		t.Fatalf("bob's machine sees %+v", got)
	}
	if res := s.call(http.DefaultClient, "GET", "/rc/api/notify", phone.Token, "", nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("an app token is not a machine's: %d", res.StatusCode)
	}
	if res := s.call(http.DefaultClient, "POST", strings.TrimPrefix(made.URL, s.url), "", "sealed", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("publish = %d", res.StatusCode)
	}
	if page := s.get(ada, "/settings"); !strings.Contains(page, "gets notifications") || strings.Contains(page, "/token") {
		t.Fatalf("the phone's own channel is listed as another:\n%s", page)
	}
}

func TestChannelsOnTheSettingsPage(t *testing.T) {
	s := newSite(t)
	ada, _ := s.person("ada")
	bob, _ := s.person("bob")
	addressRE := regexp.MustCompile(`data-secret="([^"]+/notify/[a-z2-7]{32})"`)
	idRE := regexp.MustCompile(`/settings/channels/(ntf_[a-z2-7]+)/delete`)

	page := s.post(ada, "/settings/channels", url.Values{"name": {"Nightly"}})
	address, id := addressRE.FindStringSubmatch(page), idRE.FindStringSubmatch(page)
	if address == nil || id == nil {
		t.Fatalf("no channel on the page:\n%s", page)
	}
	publish := func() int {
		return s.call(http.DefaultClient, "POST", strings.TrimPrefix(address[1], s.url), "", "hello", nil).StatusCode
	}
	if strings.Contains(s.get(bob, "/settings"), address[1]) {
		t.Fatal("bob sees ada's channel")
	}
	s.post(bob, "/settings/channels/"+id[1]+"/token", nil)
	s.post(bob, "/settings/channels/"+id[1]+"/delete", nil)
	if got := publish(); got != http.StatusOK {
		t.Fatalf("bob changed ada's channel: %d", got)
	}
	s.post(ada, "/settings/channels/"+id[1]+"/token", nil)
	if got := publish(); got != http.StatusNotFound {
		t.Fatalf("the old address still works: %d", got)
	}
	if page := s.post(ada, "/settings/channels/"+id[1]+"/delete", nil); strings.Contains(page, "Nightly") {
		t.Fatal("the channel is still there")
	}
}

func TestMachineCodeOnThePage(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	m := regexp.MustCompile(`--rc-server (\S+) --rc-code ([A-Z2-9-]{11})<`).FindStringSubmatch(s.post(ada, "/terminals/code", nil))
	if m == nil || m[1] != s.url {
		t.Fatalf("command = %v", m)
	}
	var got struct{ Token string }
	s.call(http.DefaultClient, "POST", "/rc/api/redeem", "", `{"code":"`+m[2]+`","label":"box"}`, &got)
	claims, err := tunnel.ParseToken(machineKey, got.Token)
	if err != nil || claims.UserID != user.ID || claims.Label != "box" {
		t.Fatalf("claims = %+v, %v", claims, err)
	}
}

func TestAnotherSiteCannotActForYou(t *testing.T) {
	s := newSite(t)
	ada, _ := s.person("ada")
	for _, path := range []string{"/terminals/code", "/settings/code", "/rc/api/tokens", "/rc/api/codes", "/api/app/pair"} {
		req, _ := http.NewRequest("POST", s.url+path, strings.NewReader("{}"))
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		res, err := ada.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s from another site = %d, want 403", path, res.StatusCode)
		}
	}
}

func TestKeysAreKeptAndChecked(t *testing.T) {
	dir := t.TempDir()
	one, err := key(dir, "machines.key")
	if err != nil || len(one) != 32 {
		t.Fatalf("key = %x, %v", one, err)
	}
	if two, err := key(dir, "machines.key"); err != nil || string(two) != string(one) {
		t.Fatalf("second read = %x, %v", two, err)
	}
}

type machineRow struct {
	ID, Label, URL string
	Online         bool
	LastSeen       int64 `json:"last_seen"`
	PairingEnds    int64 `json:"pairing_ends"`
	Expired        bool
	Waiting        bool
	From           string
}

func (s *site) machines(c *http.Client) map[string]machineRow {
	s.t.Helper()
	var got struct{ Machines []machineRow }
	s.call(c, "GET", "/api/machines", "", "", &got)
	out := map[string]machineRow{}
	for _, m := range got.Machines {
		out[m.Label] = m
	}
	return out
}

// connect has a machine of a user's hold a tunnel open, until it is closed.
func (s *site) connect(user signin.User, label string, left time.Duration) *websocket.Conn {
	s.t.Helper()
	token, ends, err := tunnel.MintToken(machineKey, user.ID, label, left)
	if err != nil {
		s.t.Fatal(err)
	}
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.url, "http")+"/rc/tunnel?port=1&agent="+label,
		http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { ws.Close() })
	if got := res.Header.Get("Termulaa-Pairing-Ends"); got != ends.UTC().Format(time.RFC3339) {
		s.t.Errorf("%s was told its pairing ends %q", label, got)
	}
	return ws
}

func (s *site) until(what string, ok func() bool) {
	s.t.Helper()
	for range 100 { // a tunnel registers just after the handshake
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatal("never: " + what)
}

func TestMachinesAreRememberedUntilForgotten(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	bob, _ := s.person("bob")
	laptop := s.connect(user, "laptop", 13*24*time.Hour)
	s.connect(user, "desk", 15*24*time.Hour)
	s.until("both online", func() bool { m := s.machines(ada); return m["laptop"].Online && m["desk"].Online })
	m := s.machines(ada)
	if m["laptop"].PairingEnds == 0 || m["desk"].PairingEnds != 0 || m["laptop"].URL != "/rc/t/"+m["laptop"].ID+"/" {
		t.Fatalf("%+v", m)
	}
	laptop.Close()
	s.until("laptop offline", func() bool { return !s.machines(ada)["laptop"].Online })
	off := s.machines(ada)["laptop"]
	if time.Since(time.Unix(off.LastSeen, 0)) > time.Minute {
		t.Fatalf("last seen %v", off.LastSeen)
	}
	if len(s.machines(bob)) != 0 {
		t.Fatal("bob sees ada's machines")
	}
	s.post(bob, "/terminals/"+off.ID+"/forget", nil)
	if _, there := s.machines(ada)["laptop"]; !there {
		t.Fatal("bob forgot ada's machine")
	}
	s.post(ada, "/terminals/"+off.ID+"/forget", nil)
	if m := s.machines(ada); len(m) != 1 {
		t.Fatalf("after forgetting: %+v", m)
	}
}

// TestTerminalHasTheSitesHeader: in a browser, and not in the phone app, which
// has a device's session and bars of its own.
func TestTerminalHasTheSitesHeader(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	s.connect(user, "laptop<b>", time.Hour)
	s.until("online", func() bool { return len(s.machines(ada)) == 1 })
	at := s.machines(ada)["laptop<b>"].URL + "tab/abc"
	if page := s.get(ada, at); !strings.Contains(page, `<b class="where">laptop&lt;b&gt;</b>`) || !strings.Contains(page, `<base href="`+strings.TrimSuffix(at, "tab/abc")+`">`) {
		t.Fatalf("in a browser:\n%s", page)
	}
	jar, _ := cookiejar.New(nil)
	phone := &http.Client{Jar: jar}
	s.call(phone, "POST", "/api/app/session", s.pairPhone(ada, "Pixel 9").Token, "", nil)
	if page := s.get(phone, at); !strings.Contains(page, "terminal-container") || strings.Contains(page, "<header") {
		t.Fatalf("in the app:\n%s", page)
	}
}

// ask is a machine with this token asking for a path, and what it is told.
func (s *site) ask(path, token string) (*websocket.Conn, string) {
	s.t.Helper()
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.url, "http")+path+"?port=1&agent=laptop",
		http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		return nil, res.Header.Get("Termulaa-Refused")
	}
	s.t.Cleanup(func() { ws.Close() })
	return ws, ""
}

// asksAgain waits for the relay to close a waiting machine's connection the way
// that means "ask again".
func (s *site) asksAgain(ws *websocket.Conn) {
	s.t.Helper()
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		s.t.Fatalf("the waiting connection ended with %v", err)
	}
}

func TestExpiredMachineWaitsForItsOwner(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	bob, _ := s.person("bob")
	token, _, err := tunnel.MintToken(machineKey, user.ID, "laptop", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ws, why := s.ask("/rc/tunnel", token); ws == nil {
		t.Fatalf("refused before its end: %s", why)
	}
	s.until("listed", func() bool { return s.machines(ada)["laptop"].Online })
	id := s.machines(ada)["laptop"].ID
	time.Sleep(2100 * time.Millisecond)

	if _, why := s.ask("/rc/tunnel", token); why != "expired" {
		t.Fatalf("told %q, want expired", why)
	}
	waiting, why := s.ask("/rc/waiting", token)
	if waiting == nil {
		t.Fatalf("may not wait: %s", why)
	}
	s.until("listed as waiting", func() bool {
		m := s.machines(ada)["laptop"]
		return m.Expired && m.Waiting && !m.Online && m.From != ""
	})
	if res := s.call(ada, "GET", "/rc/t/"+id+"/api/tabs", "", "", nil); res.StatusCode == http.StatusOK {
		t.Error("its terminals can be reached")
	}
	if res := s.call(http.DefaultClient, "GET", "/rc/api/notify", token, "", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("it may ask who to notify: %d", res.StatusCode)
	}

	s.post(bob, "/terminals/"+id+"/extend", url.Values{"days": {"30"}})
	for _, days := range []string{"0", "366", "x"} {
		s.post(ada, "/terminals/"+id+"/extend", url.Values{"days": {days}})
	}
	if _, why := s.ask("/rc/tunnel", token); why != "expired" {
		t.Fatalf("someone else, or a wrong number of days, extended it: %q", why)
	}

	s.post(ada, "/terminals/"+id+"/extend", url.Values{"days": {"30"}})
	s.asksAgain(waiting)
	tun, why := s.ask("/rc/tunnel", token)
	if tun == nil {
		t.Fatalf("still refused once extended: %s", why)
	}
	s.until("back online, the same machine", func() bool {
		m := s.machines(ada)
		return len(m) == 1 && m["laptop"].ID == id && m["laptop"].Online && !m["laptop"].Expired
	})
	if res := s.call(http.DefaultClient, "GET", "/rc/api/notify", token, "", nil); res.StatusCode != http.StatusOK {
		t.Errorf("extended, and it may not ask who to notify: %d", res.StatusCode)
	}
}

func TestRemovedExpiredMachineIsToldItIsFinal(t *testing.T) {
	s := newSite(t)
	ada, user := s.person("ada")
	token, _, err := tunnel.MintToken(machineKey, user.ID, "laptop", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s.ask("/rc/tunnel", token)
	s.until("listed", func() bool { return s.machines(ada)["laptop"].Online })
	id := s.machines(ada)["laptop"].ID
	time.Sleep(2100 * time.Millisecond)
	waiting, _ := s.ask("/rc/waiting", token)
	s.post(ada, "/terminals/"+id+"/forget", nil)
	s.asksAgain(waiting)
	for _, path := range []string{"/rc/tunnel", "/rc/waiting"} {
		if _, why := s.ask(path, token); why != "invalid" {
			t.Errorf("%s: told %q, want invalid", path, why)
		}
	}
	if m := s.machines(ada); len(m) != 0 {
		t.Errorf("listed again: %+v", m)
	}
}
