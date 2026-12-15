package main

import (
	"bytes"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/debkosh/signin"
	"github.com/debkosh/termulaa/relay/internal/notify"
	"github.com/debkosh/termulaa/relay/internal/pairing"
	"github.com/debkosh/termulaa/relay/internal/store"
	"github.com/debkosh/termulaa/relay/internal/tunnel"
)

//go:embed page.html
var pageHTML string

//go:embed page.css page.js icon.svg
var assets embed.FS

type app struct {
	db      *store.Store
	auth    *signin.Handler
	devices *signin.Sessions
	tunnels *tunnel.Handler
	notify  *notify.Handler
	codes   *pairing.Store[struct{}]
	redeems *pairing.Limiter
	url     string
	page    *template.Template
}

func newApp(db *store.Store, sessionKey, machineKey []byte, baseURL string) (*app, error) {
	secret := hex.EncodeToString(sessionKey)
	auth, err := signin.New(signin.Config{Name: "termulaa", Users: db.Users, Secret: secret, SessionTTL: 30 * 24 * time.Hour})
	if err != nil {
		return nil, err
	}
	devices, err := signin.NewSessions(deviceCookie, secret, deviceTTL)
	if err != nil {
		return nil, err
	}
	a := &app{
		db: db, auth: auth, devices: devices, notify: notify.New(db), url: baseURL,
		codes:   pairing.NewStore[struct{}](),
		redeems: pairing.NewLimiter(redeemAttemptsPerWindow, redeemWindow),
		page:    template.Must(template.New("page").Funcs(template.FuncMap{"ago": ago, "endsSoon": endsSoon}).Parse(pageHTML)),
	}
	a.tunnels = tunnel.New(machineKey, baseURL, func(w http.ResponseWriter, r *http.Request) (string, bool) {
		u, ok := a.user(w, r)
		return u.ID, ok
	})
	return a, nil
}

func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	a.auth.Mount(mux)
	a.notify.Mount(mux)
	a.tunnels.Mount(mux)
	a.mountAPI(mux)
	mux.HandleFunc("GET /{$}", a.show("machines"))
	mux.HandleFunc("GET /phone", a.show("phone"))
	act := func(pattern, page string, do func(r *http.Request, u signin.User, v *view) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			u, ok := a.auth.User(w, r)
			if !ok {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			v := view{Page: page}
			err := do(r, u, &v)
			switch {
			case errors.Is(err, store.ErrNotFound):
				http.NotFound(w, r)
				return
			case err != nil:
				v.Problem = err.Error()
			case v.MachineCode == "" && v.DeviceCode == "":
				http.Redirect(w, r, "/"+page, http.StatusSeeOther)
				return
			}
			a.render(w, r, u, v)
		})
	}
	act("POST /machines/code", "machines", func(_ *http.Request, u signin.User, v *view) (err error) {
		v.MachineCode, _, err = a.tunnels.Code(u.ID)
		return err
	})
	act("POST /phone/code", "phone", func(_ *http.Request, u signin.User, v *view) error {
		code, _, err := a.codes.Mint(u.ID, struct{}{}, pairingCodeTTL)
		v.DeviceCode = pairing.Group(code)
		return err
	})
	act("POST /phone/devices/{id}/unpair", "phone", func(r *http.Request, u signin.User, _ *view) error {
		return a.db.RevokeAppToken(r.Context(), u.ID, r.PathValue("id"))
	})
	act("POST /phone/channels", "phone", func(r *http.Request, u signin.User, _ *view) error {
		_, err := a.db.CreateNotifyChannel(r.Context(), u.ID, r.PostFormValue("name"))
		return err
	})
	act("POST /phone/channels/{id}/token", "phone", func(r *http.Request, u signin.User, _ *view) error {
		_, err := a.db.RotateNotifyChannelToken(r.Context(), u.ID, r.PathValue("id"))
		return err
	})
	act("POST /phone/channels/{id}/delete", "phone", func(r *http.Request, u signin.User, _ *view) error {
		return a.db.DeleteNotifyChannel(r.Context(), u.ID, r.PathValue("id"))
	})
	for _, name := range []string{"page.css", "page.js", "icon.svg"} {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, assets, name) })
	}

	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A machine's own pages: termulaa sends its own headers, and the tunnel
		// package checks where a request comes from.
		if strings.HasPrefix(r.URL.Path, tunnel.TerminalPrefix) {
			a.tunnels.ServeTerminal(w, r)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		// Anyone may post to a notification channel: its address is its lock.
		if strings.HasPrefix(r.URL.Path, notify.Prefix+"/") {
			mux.ServeHTTP(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		guarded.ServeHTTP(w, r)
	})
}

func (a *app) channelURL(c store.NotifyChannel) string {
	return a.url + notify.Prefix + "/" + c.Token
}

type view struct {
	Page    string // machines or phone
	User    signin.User
	Problem string
	URL     string

	Machines    []tunnel.AgentStatus
	MachineCode string

	Devices    []device
	DeviceCode string
	Channels   []channel
}

// device is a paired phone or computer.
type device struct {
	store.AppToken
	Notifies bool
}

type channel struct {
	store.NotifyChannel
	Address  string
	Messages int
}

// AppLink opens the phone app with the server and code filled in.
func (v view) AppLink() template.URL {
	return template.URL("termulaa://pair?server=" + url.QueryEscape(v.URL) + "&code=" + url.QueryEscape(v.DeviceCode))
}

func (a *app) show(page string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.auth.User(w, r)
		if !ok && page != "machines" {
			http.Redirect(w, r, "/auth/login?return_to="+url.QueryEscape(r.URL.Path), http.StatusSeeOther)
			return
		}
		a.render(w, r, u, view{Page: page, Problem: r.URL.Query().Get("login_error")})
	}
}

func (a *app) render(w http.ResponseWriter, r *http.Request, u signin.User, v view) {
	v.User, v.URL = u, a.url
	var err error
	switch {
	case u.ID == "":
	case v.Page == "machines":
		v.Machines = a.tunnels.Machines(u.ID)
	default:
		err = a.loadPhone(r, &v)
	}
	var out bytes.Buffer
	if err == nil {
		err = a.page.Execute(&out, v)
	}
	if err != nil {
		log.Printf("page %s: %v", v.Page, err)
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store") // the pages hold codes and addresses
	_, _ = w.Write(out.Bytes())
}

func (a *app) loadPhone(r *http.Request, v *view) error {
	tokens, err := a.db.ListAppTokens(r.Context(), v.User.ID)
	if err != nil {
		return err
	}
	channels, err := a.db.ListNotifyChannels(r.Context(), v.User.ID)
	if err != nil {
		return err
	}
	counts, err := a.db.NotifyCounts(r.Context(), v.User.ID)
	if err != nil {
		return err
	}
	notifies := map[string]bool{}
	for _, c := range channels {
		if c.AppTokenID != "" {
			notifies[c.AppTokenID] = true
		} else {
			v.Channels = append(v.Channels, channel{c, a.channelURL(c), counts[c.ID]})
		}
	}
	for _, t := range tokens {
		v.Devices = append(v.Devices, device{t, notifies[t.ID]})
	}
	return nil
}

// endsSoon says whether a pairing that ends at t is one to warn about.
func endsSoon(t time.Time) bool { return time.Until(t) < 14*24*time.Hour }

func ago(t time.Time) string {
	d := time.Since(t)
	unit := func(n int, one string) string {
		if n != 1 {
			one += "s"
		}
		return fmt.Sprintf("%d %s ago", n, one)
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return unit(int(d/time.Minute), "minute")
	case d < 48*time.Hour:
		return unit(int(d/time.Hour), "hour")
	}
	return unit(int(d/(24*time.Hour)), "day")
}
