package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/debkosh/signin"
	"github.com/debkosh/termulaa/relay/internal/notify"
	"github.com/debkosh/termulaa/relay/internal/pairing"
	"github.com/debkosh/termulaa/relay/internal/store"
	"github.com/debkosh/termulaa/relay/internal/tunnel"
)

//go:embed web
var webFS embed.FS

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
		page:    template.Must(template.New("page.html").Funcs(template.FuncMap{"ago": ago}).ParseFS(webFS, "web/page.html")),
	}
	a.tunnels = tunnel.New(machineKey, tunnel.Site{
		URL: baseURL,
		User: func(w http.ResponseWriter, r *http.Request) (string, bool) {
			u, ok := a.user(w, r)
			return u.ID, ok
		},
		Paired: a.stillPaired,
		Header: a.terminalHeader,
		Seen: func(id tunnel.AgentID, m tunnel.AgentInfo) {
			if err := db.SeeMachine(context.Background(), m.UserID, string(id), m.Label); err != nil {
				log.Printf("machine %q: not remembered: %v", m.Label, err)
			} else if _, err = db.PairingEnds(context.Background(), string(id), m.PairingEnds); err != nil {
				log.Printf("machine %q: the end of its pairing not remembered: %v", m.Label, err)
			}
		},
		Ends: func(id tunnel.AgentID, token time.Time) (time.Time, bool) {
			ends, err := db.PairingEnds(context.Background(), string(id), token)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				log.Printf("machine %s: its pairing's end is not known: %v", id[:8], err)
				return token, true
			}
			return ends, err == nil
		},
	})
	return a, nil
}

func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	a.auth.Mount(mux)
	a.notify.Mount(mux)
	a.tunnels.Mount(mux)
	a.mountAPI(mux)
	mux.HandleFunc("GET /{$}", a.show("agents"))
	mux.HandleFunc("GET /terminals", a.show("terminals"))
	mux.HandleFunc("GET /settings", a.show("settings"))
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
	act("POST /terminals/code", "terminals", func(_ *http.Request, u signin.User, v *view) (err error) {
		v.MachineCode, _, err = a.tunnels.Code(u.ID)
		return err
	})
	act("POST /terminals/{id}/forget", "terminals", func(r *http.Request, u signin.User, _ *view) error {
		id := r.PathValue("id")
		err := a.db.ForgetMachine(r.Context(), u.ID, id)
		if err == nil {
			a.tunnels.Settled(tunnel.AgentID(id))
		}
		return err
	})
	act("POST /terminals/{id}/extend", "terminals", func(r *http.Request, u signin.User, _ *view) error {
		days, err := strconv.Atoi(r.PostFormValue("days"))
		if err != nil || days < 1 || days > 365 {
			return errors.New("a pairing is extended by 1 to 365 days")
		}
		id := r.PathValue("id")
		if err = a.db.ExtendPairing(r.Context(), u.ID, id, time.Now().AddDate(0, 0, days)); err == nil {
			a.tunnels.Settled(tunnel.AgentID(id))
		}
		return err
	})
	act("POST /settings/code", "settings", func(_ *http.Request, u signin.User, v *view) error {
		code, _, err := a.codes.Mint(u.ID, struct{}{}, pairingCodeTTL)
		v.DeviceCode = pairing.Group(code)
		return err
	})
	act("POST /settings/devices/{id}/unpair", "settings", func(r *http.Request, u signin.User, _ *view) error {
		return a.db.RevokeAppToken(r.Context(), u.ID, r.PathValue("id"))
	})
	act("POST /settings/channels", "settings", func(r *http.Request, u signin.User, _ *view) error {
		_, err := a.db.CreateNotifyChannel(r.Context(), u.ID, r.PostFormValue("name"))
		return err
	})
	act("POST /settings/channels/{id}/token", "settings", func(r *http.Request, u signin.User, _ *view) error {
		_, err := a.db.RotateNotifyChannelToken(r.Context(), u.ID, r.PathValue("id"))
		return err
	})
	act("POST /settings/channels/{id}/delete", "settings", func(r *http.Request, u signin.User, _ *view) error {
		return a.db.DeleteNotifyChannel(r.Context(), u.ID, r.PathValue("id"))
	})
	files, _ := webFS.ReadDir("web")
	for _, f := range files {
		if f.Name() != "page.html" {
			mux.HandleFunc("GET /"+f.Name(), func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, webFS, "web/"+f.Name()) })
		}
	}

	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The terminal: it needs a policy of its own, and the tunnel package
		// checks where a request comes from.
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
	Page    string // agents, terminals or settings; "" above a machine's terminal
	User    signin.User
	Problem string
	URL     string
	Machine string // the one whose terminal it is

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
		if !ok && page != "agents" {
			http.Redirect(w, r, "/auth/login?return_to="+url.QueryEscape(r.URL.Path), http.StatusSeeOther)
			return
		}
		a.render(w, r, u, view{Page: page, Problem: r.URL.Query().Get("login_error")})
	}
}

func (a *app) render(w http.ResponseWriter, r *http.Request, u signin.User, v view) {
	v.User, v.URL = u, a.url
	var err error
	if v.Page == "settings" {
		err = a.loadDevices(r, &v)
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

// terminalHeader is the website's header above a machine's terminal. The phone
// app has a device's session and bars of its own.
func (a *app) terminalHeader(r *http.Request, machine string) string {
	if _, ok := a.devices.Read(r); ok {
		return ""
	}
	var out bytes.Buffer
	if err := a.page.ExecuteTemplate(&out, "terminal", view{Machine: machine}); err != nil {
		log.Printf("header: %v", err)
	}
	return out.String()
}

func (a *app) loadDevices(r *http.Request, v *view) error {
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
