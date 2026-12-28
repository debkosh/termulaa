package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PushBrowser is a browser that takes push messages, as the web app on an
// iPhone's Home Screen does: where its maker's push service listens for it, and
// the two keys that machines seal messages to. Token is the lock of its address
// here, as a notification channel's is.
type PushBrowser struct {
	ID        string
	UserID    string
	Label     string
	Token     string
	Endpoint  string
	P256dh    string
	Auth      string
	CreatedAt time.Time
}

// AddPushBrowser keeps b by its endpoint, which is one browser's own: adding it
// again brings its keys and its owner up to date.
func (s *Store) AddPushBrowser(ctx context.Context, b PushBrowser) (PushBrowser, error) {
	token := newChannelToken()
	return scanPushBrowser(s.db.QueryRowContext(ctx, `
		INSERT INTO push_browsers(id, user_id, label, token, token_hash, endpoint, p256dh, auth, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(endpoint) DO UPDATE SET user_id = excluded.user_id, label = excluded.label, p256dh = excluded.p256dh, auth = excluded.auth
		RETURNING `+pushBrowserColumns,
		newID("psh"), b.UserID, b.Label, token, tokenHash(token), b.Endpoint, b.P256dh, b.Auth, nowString()))
}

// UpdatePushBrowser takes the subscription that the browser has now.
func (s *Store) UpdatePushBrowser(ctx context.Context, b PushBrowser) error {
	res, err := s.db.ExecContext(ctx, `UPDATE push_browsers SET endpoint = ?, p256dh = ?, auth = ? WHERE id = ? AND user_id = ?`,
		b.Endpoint, b.P256dh, b.Auth, b.ID, b.UserID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// ListPushBrowsers returns the user's browsers, oldest first.
func (s *Store) ListPushBrowsers(ctx context.Context, userID string) ([]PushBrowser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+pushBrowserColumns+` FROM push_browsers WHERE user_id = ? ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushBrowser
	for rows.Next() {
		b, err := scanPushBrowser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// PushBrowserByToken is ErrNotFound for an unknown token and a disabled owner.
func (s *Store) PushBrowserByToken(ctx context.Context, token string) (PushBrowser, error) {
	b, err := scanPushBrowser(s.db.QueryRowContext(ctx, `
		SELECT `+pushBrowserColumns+` FROM push_browsers
		 WHERE token_hash = ? AND user_id IN (SELECT id FROM users WHERE disabled = 0)`, tokenHash(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return PushBrowser{}, ErrNotFound
	}
	return b, err
}

// DeletePushBrowser forgets one of the user's browsers.
func (s *Store) DeletePushBrowser(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM push_browsers WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

const pushBrowserColumns = `id, user_id, label, token, endpoint, p256dh, auth, created_at`

func scanPushBrowser(row scanner) (PushBrowser, error) {
	var b PushBrowser
	var created sql.NullString
	if err := row.Scan(&b.ID, &b.UserID, &b.Label, &b.Token, &b.Endpoint, &b.P256dh, &b.Auth, &created); err != nil {
		return PushBrowser{}, err
	}
	at, err := parseTime(created)
	if err != nil {
		return PushBrowser{}, err
	}
	b.CreatedAt = *at
	return b, nil
}

// Key returns the key called name, which make makes the first time. It is here
// and not in a file so that a copy of the database has it.
func (s *Store) Key(ctx context.Context, name string, make func() ([]byte, error)) ([]byte, error) {
	fresh, err := make()
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO server_keys(name, value) VALUES (?, ?) ON CONFLICT(name) DO NOTHING`, name, fresh); err != nil {
		return nil, err
	}
	var kept []byte
	err = s.db.QueryRowContext(ctx, `SELECT value FROM server_keys WHERE name = ?`, name).Scan(&kept)
	return kept, err
}
