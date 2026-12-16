package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

// App tokens are what pairing a phone or a computer leaves on it. They never
// expire; revoking one ends it.

const (
	appTokenPrefix = "mat_"
	// appTokenLabelMax caps the app-supplied label; longer labels are truncated
	// rather than rejected so an over-eager device name cannot fail a pairing.
	appTokenLabelMax = 64
	// appTokenTouchInterval throttles last_used_at writes: the app refreshes its
	// session at most every ~24h, but a misbehaving client should not turn every
	// request into a write.
	appTokenTouchInterval = time.Minute
)

// AppToken is one paired phone. The raw secret is never stored and never
// reconstructable from this record.
type AppToken struct {
	ID         string
	UserID     string
	Label      string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// CreateAppToken mints a new app token for userID and returns the record plus
// the raw secret ("mat_" + 43 base64url chars). Disabled or unknown users are rejected.
func (s *Store) CreateAppToken(ctx context.Context, userID, label string) (AppToken, string, error) {
	user, err := s.UserByID(ctx, userID)
	if err != nil {
		return AppToken{}, "", err
	}
	if user.Disabled {
		return AppToken{}, "", fmt.Errorf("%w: disabled users cannot pair the app", ErrForbidden)
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	secret := appTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	label = strings.TrimSpace(label)
	if len(label) > appTokenLabelMax {
		label = label[:appTokenLabelMax]
	}
	now := time.Now().UTC()
	tok := AppToken{
		ID:        newID("apt"),
		UserID:    userID,
		Label:     label,
		CreatedAt: now,
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO app_tokens(id, user_id, token_hash, label, created_at, last_used_at, revoked_at)
		VALUES (?, ?, ?, ?, ?, NULL, NULL)`,
		tok.ID, tok.UserID, tokenHash(secret), tok.Label, now.Format(time.RFC3339Nano))
	if err != nil {
		return AppToken{}, "", err
	}
	return tok, secret, nil
}

// AppTokenByToken resolves a raw secret to its active token. Unknown and
// revoked tokens are indistinguishable to the caller: both are ErrNotFound.
func (s *Store) AppTokenByToken(ctx context.Context, rawToken string) (AppToken, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, label, created_at, last_used_at, revoked_at
		  FROM app_tokens
		 WHERE token_hash = ?`, tokenHash(rawToken))
	tok, err := scanAppToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AppToken{}, ErrNotFound
	}
	if err != nil {
		return AppToken{}, err
	}
	if tok.RevokedAt != nil {
		return AppToken{}, ErrNotFound
	}
	return tok, nil
}

// AppTokenActive says whether the token with this id still stands.
func (s *Store) AppTokenActive(ctx context.Context, id string) bool {
	var one int
	return s.db.QueryRowContext(ctx, `SELECT 1 FROM app_tokens WHERE id = ? AND revoked_at IS NULL`, id).Scan(&one) == nil
}

// ListAppTokens returns the user's active (non-revoked) tokens, newest first.
func (s *Store) ListAppTokens(ctx context.Context, userID string) ([]AppToken, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, label, created_at, last_used_at, revoked_at
		  FROM app_tokens
		 WHERE user_id = ? AND revoked_at IS NULL
		 ORDER BY created_at DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppToken
	for rows.Next() {
		tok, err := scanAppToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

// RevokeAppToken un-pairs one of the user's devices. ErrNotFound when the id is
// not the user's or already revoked.
func (s *Store) RevokeAppToken(ctx context.Context, userID, id string) error {
	return s.revoke(ctx, `id = ? AND user_id = ?`, id, userID)
}

// RevokeAppTokenByToken un-pairs the device that holds rawToken, which is how
// it signs itself out.
func (s *Store) RevokeAppTokenByToken(ctx context.Context, rawToken string) error {
	return s.revoke(ctx, `token_hash = ?`, tokenHash(rawToken))
}

// revoke ends a token and the notification channel its phone made.
func (s *Store) revoke(ctx context.Context, where string, args ...any) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `UPDATE app_tokens SET revoked_at = ? WHERE revoked_at IS NULL AND `+where+` RETURNING id`,
		append([]any{nowString()}, args...)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM notify_messages WHERE channel IN (SELECT id FROM notify_channels WHERE app_token_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM notify_channels WHERE app_token_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// TouchAppToken updates the token's last_used_at, throttled to at most one
// write per appTokenTouchInterval. The read-then-write is racy under
// concurrency, but the only cost is an extra timestamp write.
func (s *Store) TouchAppToken(ctx context.Context, id string) error {
	var last sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT last_used_at FROM app_tokens WHERE id = ?`, id).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if t, err := parseTime(last); err == nil && t != nil && now.Sub(*t) < appTokenTouchInterval {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `UPDATE app_tokens SET last_used_at = ? WHERE id = ?`, now.Format(time.RFC3339Nano), id)
	return err
}

func scanAppToken(row scanner) (AppToken, error) {
	var tok AppToken
	var created, lastUsed, revoked sql.NullString
	if err := row.Scan(&tok.ID, &tok.UserID, &tok.Label, &created, &lastUsed, &revoked); err != nil {
		return AppToken{}, err
	}
	made, err := parseTime(created)
	if err != nil {
		return AppToken{}, err
	}
	tok.CreatedAt = *made
	if tok.LastUsedAt, err = parseTime(lastUsed); err != nil {
		return AppToken{}, err
	}
	tok.RevokedAt, err = parseTime(revoked)
	return tok, err
}
