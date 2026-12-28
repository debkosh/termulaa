package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/debkosh/signin"
	"github.com/debkosh/termulaa/relay/internal/pairing"
	"github.com/debkosh/termulaa/relay/internal/store"
	"github.com/debkosh/termulaa/relay/internal/tunnel"
	"github.com/debkosh/termulaa/relay/internal/webpush"
)

// What the phone app and `termulaa pair` use. A signed-in person gets a short
// code on the Settings page; a device redeems it for an app token of its own, and
// trades that for a day's session whenever it needs one.

const (
	pairingCodeTTL = 5 * time.Minute

	redeemAttemptsPerWindow = 10
	redeemWindow            = time.Minute

	// The phone app keeps one cookie, of this name: memd served it first.
	deviceCookie = "memd_session"
	deviceTTL    = 24 * time.Hour
)

var (
	errSignedOut    = errors.New("not authenticated")
	errInvalidCode  = errors.New("invalid or expired code")
	errInvalidToken = errors.New("invalid or revoked token")
)

func (a *app) mountAPI(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/app/pair", a.apiPair)
	mux.HandleFunc("POST /api/app/redeem", a.apiRedeem)
	mux.HandleFunc("POST /api/app/session", a.apiDeviceSession)
	mux.HandleFunc("DELETE /api/app/tokens/self", a.apiUnpairSelf)
	mux.HandleFunc("PUT /api/app/notify", a.apiPhoneChannel)
	mux.HandleFunc("GET /rc/api/notify", a.apiPhones)
	mux.HandleFunc("GET /api/push", a.apiPushKey)
	mux.HandleFunc("POST /api/push", a.apiPushOn)
	mux.HandleFunc("PUT /api/push/{id}", a.apiPushOn)
	mux.HandleFunc("DELETE /api/push/{id}", a.apiPushOff)
	mux.HandleFunc("GET /api/session", a.apiSession)
	mux.HandleFunc("GET /api/machines", a.apiMachines)
	mux.HandleFunc("POST /api/auth/login", a.apiLogin)
}

// user is who a request is from: a browser's session, or a device's.
func (a *app) user(w http.ResponseWriter, r *http.Request) (signin.User, bool) {
	if u, ok := a.auth.User(w, r); ok {
		return u, true
	}
	s, ok := a.devices.Read(r)
	return a.deviceUser(r.Context(), s, ok)
}

// deviceUser is whose phone or CLI a session is, while its pairing stands.
func (a *app) deviceUser(ctx context.Context, s signin.Session, ok bool) (signin.User, bool) {
	if !ok || s.Subject != "" && !a.db.AppTokenActive(ctx, s.Subject) {
		return signin.User{}, false
	}
	u, err := a.db.UserByID(ctx, s.UserID)
	return u, err == nil && !u.Disabled
}

// stillPaired says whether the device that opened a terminal may keep it. A
// browser's sign-in has no pairing that could end.
func (a *app) stillPaired(r *http.Request) func() bool {
	s, ok := a.devices.Read(r)
	if !ok {
		return nil
	}
	return func() bool {
		_, ok := a.deviceUser(context.Background(), s, true)
		return ok
	}
}

// signInDevice answers a device with a session and who it is for. The session
// is good for as long as the pairing it came from, whose app token's id is its
// subject. One from a password has no pairing, and pairing is "".
func (a *app) signInDevice(w http.ResponseWriter, r *http.Request, u signin.User, pairing string, answer map[string]any) {
	if err := a.devices.Issue(w, r, signin.Session{UserID: u.ID, Username: u.Username, Subject: pairing}); err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	answer["user"] = viewUser(u)
	writeJSON(w, answer)
}

// apiPair makes a code for the next phone or computer.
func (a *app) apiPair(w http.ResponseWriter, r *http.Request) {
	u, ok := a.user(w, r)
	if !ok {
		httpErr(w, http.StatusUnauthorized, errSignedOut)
		return
	}
	code, expires, err := a.codes.Mint(u.ID, struct{}{}, pairingCodeTTL)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]string{"code": code, "expires_at": expires.UTC().Format(time.RFC3339)})
}

// apiRedeem trades a code for an app token and a session. Every miss is the
// same 401, so a caller learns nothing about which part failed.
func (a *app) apiRedeem(w http.ResponseWriter, r *http.Request) {
	if !a.redeems.Allow(pairing.ClientIP(r)) {
		httpErr(w, http.StatusTooManyRequests, errors.New("too many attempts; try again in a minute"))
		return
	}
	var body struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpErr(w, http.StatusBadRequest, err)
		return
	}
	userID, _, ok := a.codes.Redeem(body.Code)
	if !ok {
		httpErr(w, http.StatusUnauthorized, errInvalidCode)
		return
	}
	tok, secret, err := a.db.CreateAppToken(r.Context(), userID, body.Label)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrForbidden) {
		httpErr(w, http.StatusUnauthorized, errInvalidCode)
		return
	}
	var u signin.User
	if err == nil {
		u, err = a.db.UserByID(r.Context(), userID)
	}
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	log.Printf("%s paired a device (id=%s, label=%q)", u.Username, tok.ID, tok.Label)
	a.signInDevice(w, r, u, tok.ID, map[string]any{"token": secret})
}

// apiDeviceSession gives a paired device its next session.
func (a *app) apiDeviceSession(w http.ResponseWriter, r *http.Request) {
	tok, u, ok := a.device(w, r)
	if !ok {
		return
	}
	if err := a.db.TouchAppToken(r.Context(), tok.ID); err != nil {
		log.Printf("app token %s: last use not kept: %v", tok.ID, err)
	}
	a.signInDevice(w, r, u, tok.ID, map[string]any{})
}

// apiUnpairSelf is a device signing itself out.
func (a *app) apiUnpairSelf(w http.ResponseWriter, r *http.Request) {
	if err := a.db.RevokeAppTokenByToken(r.Context(), bearer(r)); err != nil {
		httpErr(w, http.StatusUnauthorized, errInvalidToken)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var ageRecipient = regexp.MustCompile(`^age1[02-9ac-hj-np-z]{58}$`)

// apiPhoneChannel gives a phone the notification channel that is its own, and
// takes the age key its messages are to be sealed to.
func (a *app) apiPhoneChannel(w http.ResponseWriter, r *http.Request) {
	tok, _, ok := a.device(w, r)
	if !ok {
		return
	}
	var body struct {
		Recipient string `json:"recipient"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !ageRecipient.MatchString(body.Recipient) {
		httpErr(w, http.StatusBadRequest, errors.New("recipient must be an age public key"))
		return
	}
	c, err := a.db.PhoneChannel(r.Context(), tok, body.Recipient)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]string{"url": a.channelURL(c)})
}

// apiPhones tells a paired machine where its owner's phones listen and what to
// seal messages to, so a machine needs no setting up and follows the phones.
func (a *app) apiPhones(w http.ResponseWriter, r *http.Request) {
	userID, ok := a.tunnels.MachineUser(r)
	if !ok {
		httpErr(w, http.StatusUnauthorized, errInvalidToken)
		return
	}
	list, err := a.db.ListNotifyChannels(r.Context(), userID)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	type phone struct {
		Endpoint  string `json:"endpoint"`
		Recipient string `json:"recipient"`
	}
	phones := []phone{}
	for _, c := range list {
		if c.Recipient != "" {
			phones = append(phones, phone{a.channelURL(c), c.Recipient})
		}
	}
	type browser struct {
		Endpoint string `json:"endpoint"`
		P256dh   string `json:"p256dh"`
		Auth     string `json:"auth"`
	}
	pushed, err := a.db.ListPushBrowsers(r.Context(), userID)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	browsers := []browser{}
	for _, b := range pushed {
		browsers = append(browsers, browser{a.url + webpush.Prefix + "/" + b.Token, b.P256dh, b.Auth})
	}
	// Apart from the phones: a machine from before there were any skips them.
	writeJSON(w, map[string]any{"phones": phones, "browsers": browsers})
}

// apiPushKey is what a browser subscribes with.
func (a *app) apiPushKey(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"key": a.push.PublicKey()})
}

// apiPushOn keeps this browser's subscription. The page sends it again, with its
// id, each time it opens, as the browser may have changed it.
func (a *app) apiPushOn(w http.ResponseWriter, r *http.Request) {
	u, ok := a.auth.User(w, r)
	if !ok {
		httpErr(w, http.StatusUnauthorized, errSignedOut)
		return
	}
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpErr(w, http.StatusBadRequest, err)
		return
	}
	b := store.PushBrowser{ID: r.PathValue("id"), UserID: u.ID, Label: "iPhone", Endpoint: body.Endpoint, P256dh: body.Keys.P256dh, Auth: body.Keys.Auth}
	if err := webpush.Check(b); err != nil {
		httpErr(w, http.StatusBadRequest, err)
		return
	}
	if b.ID != "" {
		if err := a.db.UpdatePushBrowser(r.Context(), b); errors.Is(err, store.ErrNotFound) {
			httpErr(w, http.StatusNotFound, err)
		} else if err != nil {
			httpErr(w, http.StatusInternalServerError, err)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
		return
	}
	b, err := a.db.AddPushBrowser(r.Context(), b)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]string{"id": b.ID})
}

func (a *app) apiPushOff(w http.ResponseWriter, r *http.Request) {
	u, ok := a.auth.User(w, r)
	if !ok {
		httpErr(w, http.StatusUnauthorized, errSignedOut)
		return
	}
	err := a.db.DeletePushBrowser(r.Context(), u.ID, r.PathValue("id"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiSession says who is signed in.
func (a *app) apiSession(w http.ResponseWriter, r *http.Request) {
	answer := map[string]any{
		"auth":     map[string]bool{"oidc_enabled": a.auth.Provider() != nil},
		"features": map[string]bool{"rc": true},
		"user":     nil,
	}
	if u, ok := a.user(w, r); ok {
		answer["user"] = viewUser(u)
	}
	writeJSON(w, answer)
}

// pairingWarning is how long before a machine's pairing ends the website says so.
const pairingWarning = 14 * 24 * time.Hour

// apiMachines lists a person's machines for the website, the ones that are
// offline too.
func (a *app) apiMachines(w http.ResponseWriter, r *http.Request) {
	u, ok := a.user(w, r)
	if !ok {
		httpErr(w, http.StatusUnauthorized, errSignedOut)
		return
	}
	known, err := a.db.ListMachines(r.Context(), u.ID)
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err)
		return
	}
	connected := map[string]tunnel.AgentInfo{}
	for _, m := range a.tunnels.Machines(u.ID) {
		connected[string(m.ID)] = m.Info
	}
	type machine struct {
		ID          string `json:"id"`
		Label       string `json:"label"`
		URL         string `json:"url"`
		Online      bool   `json:"online"`
		LastSeen    int64  `json:"last_seen"`
		PairingEnds int64  `json:"pairing_ends,omitempty"` // when that is soon
	}
	machines := []machine{}
	for _, k := range known {
		m := machine{ID: k.ID, Label: k.Label, URL: tunnel.TerminalPrefix + k.ID + "/", LastSeen: k.LastSeen.Unix()}
		var info tunnel.AgentInfo
		if info, m.Online = connected[k.ID]; m.Online && time.Until(info.PairingEnds) < pairingWarning {
			m.PairingEnds = info.PairingEnds.Unix()
		}
		machines = append(machines, m)
	}
	writeJSON(w, map[string]any{"machines": machines})
}

// apiLogin signs a phone in as a local user, with a password.
func (a *app) apiLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpErr(w, http.StatusBadRequest, err)
		return
	}
	u, err := a.db.AuthenticateLocal(r.Context(), body.Username, body.Password)
	if err != nil {
		httpErr(w, http.StatusUnauthorized, signin.ErrInvalidCredentials)
		return
	}
	a.signInDevice(w, r, u, "", map[string]any{})
}

// device is the paired device whose app token a request carries, and its user.
// Without one it answers 401 and ok is false.
func (a *app) device(w http.ResponseWriter, r *http.Request) (store.AppToken, signin.User, bool) {
	tok, err := a.db.AppTokenByToken(r.Context(), bearer(r))
	if err == nil {
		var u signin.User
		if u, err = a.db.UserByID(r.Context(), tok.UserID); err == nil && !u.Disabled {
			return tok, u, true
		}
	}
	httpErr(w, http.StatusUnauthorized, errInvalidToken)
	return store.AppToken{}, signin.User{}, false
}

func bearer(r *http.Request) string {
	scheme, token, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !strings.EqualFold(scheme, "bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func viewUser(u signin.User) map[string]any {
	return map[string]any{
		"id": u.ID, "username": u.Username, "display_name": u.DisplayName, "email": u.Email,
		"super_admin": u.SuperAdmin, "local": u.Issuer == "",
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, status int, err error) {
	if status == http.StatusInternalServerError {
		log.Printf("api: %v", err)
		err = errors.New("server error")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
