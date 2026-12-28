// Package store is the relay's database: its users (signin's), their paired
// phones and computers, their notification channels, and the machines that have
// connected.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/debkosh/signin"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound  = signin.ErrNotFound
	ErrForbidden = errors.New("forbidden")
)

var schema = []string{
	// The app tokens of paired phones and computers; only a token's hash is kept.
	`CREATE TABLE IF NOT EXISTS app_tokens (
		id TEXT PRIMARY KEY,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		token_hash TEXT NOT NULL UNIQUE,
		label TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		last_used_at TEXT,
		revoked_at TEXT
	)`,
	`CREATE INDEX IF NOT EXISTS idx_app_tokens_user_id ON app_tokens(user_id)`,
	// A channel a phone made for itself has that phone's app token and the age
	// key to seal messages to; one made on the page has neither.
	`CREATE TABLE IF NOT EXISTS notify_channels (
		id TEXT PRIMARY KEY,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		token TEXT NOT NULL,
		token_hash TEXT NOT NULL UNIQUE,
		created_at TEXT NOT NULL,
		app_token_id TEXT REFERENCES app_tokens(id) ON DELETE CASCADE,
		recipient TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_notify_channels_user_id ON notify_channels(user_id)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_notify_channels_app_token ON notify_channels(app_token_id)`,
	`CREATE TABLE IF NOT EXISTS push_browsers (
		id TEXT PRIMARY KEY,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		label TEXT NOT NULL,
		token TEXT NOT NULL,
		token_hash TEXT NOT NULL UNIQUE,
		endpoint TEXT NOT NULL UNIQUE,
		p256dh TEXT NOT NULL,
		auth TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS server_keys (
		name TEXT PRIMARY KEY,
		value BLOB NOT NULL
	)`,
	// The machines that have connected; a machine's id is its tunnel's.
	`CREATE TABLE IF NOT EXISTS machines (
		id TEXT PRIMARY KEY,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		label TEXT NOT NULL,
		last_seen TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_machines_user_id ON machines(user_id)`,
	// Messages are kept as they came (senders seal them) for a day.
	`CREATE TABLE IF NOT EXISTS notify_messages (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		channel TEXT NOT NULL,
		id TEXT NOT NULL,
		time INTEGER NOT NULL,
		message TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_notify_messages_channel ON notify_messages(channel, seq)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_notify_messages_id ON notify_messages(channel, id)`,
}

// Store is the database. It has one connection, so every write waits its turn.
type Store struct {
	*signin.Users
	db *sql.DB
}

// Open opens the database, making it and its tables if they are missing.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{Users: signin.NewUsers(db), db: db}
	if err = s.Users.Init(ctx); err == nil {
		for _, q := range schema {
			if _, err = db.ExecContext(ctx, q); err != nil {
				break
			}
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Backup copies the database to a new file, while the relay runs.
func (s *Store) Backup(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

type scanner interface{ Scan(dest ...any) error }

func base32ID(n int) string {
	raw := make([]byte, n)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw))
}

func newID(prefix string) string { return prefix + "_" + base32ID(10) }

func tokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func nowString() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func parseTime(raw sql.NullString) (*time.Time, error) {
	if raw.String == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw.String)
	return &t, err
}

func oneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	return err
}
