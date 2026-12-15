// Command relay is the server termulaa's machines and phones meet at: a machine
// dials out to it, and its owner opens the machine's terminals from a browser or
// the phone app, and gets its notifications on the phone.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/debkosh/signin"
	"github.com/debkosh/termulaa/relay/internal/store"
)

const usage = `termulaa-relay: reach your machines' terminals, and hear from them, anywhere.

  termulaa-relay serve [--addr 127.0.0.1:8585] [--url https://termulaa.example.com]
` + signin.UserUsage + `
  backup FILE               copy the database, while the server runs

Everything takes --data DIR (default ~/.termulaa-relay, or $TERMULAA_RELAY_DATA),
where the database and the keys are. Flags come before names.

Sign-in is with local users, and with any OpenID Connect provider named by
OIDC_ISSUER_URL, OIDC_CLIENT_ID and OIDC_CLIENT_SECRET.
Register <url>/auth/callback there.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "termulaa-relay:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	data := fs.String("data", defaultData(), "where the database and the keys are")
	var addr, base *string
	switch args[0] {
	case "serve":
		addr = fs.String("addr", "127.0.0.1:8585", "address to listen on")
		base = fs.String("url", os.Getenv("TERMULAA_RELAY_URL"), "the address people use, default http://<addr>")
	case "user", "backup":
	default:
		return fmt.Errorf("no command %q; see termulaa-relay help", args[0])
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	db, err := store.Open(ctx, filepath.Join(*data, "relay.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	switch args[0] {
	case "user":
		return signin.UserCommand(ctx, db.Users, fs.Args(), os.Stdin, os.Stdout)
	case "backup":
		if fs.NArg() != 1 {
			return errors.New("usage: termulaa-relay backup FILE")
		}
		return db.Backup(ctx, fs.Arg(0))
	}
	if *base == "" {
		*base = "http://" + *addr
	}
	*base = strings.TrimRight(*base, "/")
	sessions, err := key(*data, "session.key")
	if err != nil {
		return err
	}
	machines, err := key(*data, "machines.key")
	if err != nil {
		return err
	}
	app, err := newApp(db, sessions, machines, *base)
	if err != nil {
		return err
	}
	if cfg, ok, err := signin.OIDCFromEnv(*base); err != nil {
		return err
	} else if ok {
		p, err := signin.NewProvider(ctx, cfg)
		if err != nil {
			return err
		}
		app.auth.SetProvider(p, signin.DefaultProviderID)
	}
	app.notify.Start(ctx)
	srv := &http.Server{Addr: *addr, Handler: app.handler(), ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Printf("termulaa-relay is at %s", *base)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(end)
	}
}

func defaultData() string {
	if d := os.Getenv("TERMULAA_RELAY_DATA"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "termulaa-relay-data"
	}
	return filepath.Join(home, ".termulaa-relay")
}

// key reads a 32-byte key kept in hex, made on the first run. session.key seals
// sessions: without it people sign in again. machines.key signs the machines'
// tokens: without it every machine has to pair again.
func key(dir, name string) ([]byte, error) {
	path := filepath.Join(dir, name)
	raw, err := os.ReadFile(path)
	if err == nil {
		k, err := hex.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(k) != 32 {
			return nil, fmt.Errorf("%s is not 64 hex characters", path)
		}
		return k, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	k := make([]byte, 32)
	_, _ = rand.Read(k) // never fails (crypto/rand)
	return k, os.WriteFile(path, []byte(hex.EncodeToString(k)+"\n"), 0o600)
}
