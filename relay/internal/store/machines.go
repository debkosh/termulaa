package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Machine is one that has connected, whether it is now or not.
type Machine struct {
	ID       string
	Label    string
	LastSeen time.Time
	// PairingEnds is zero for one not heard from since the relay began to keep it.
	PairingEnds time.Time
}

// SeeMachine remembers that a machine is connected now.
func (s *Store) SeeMachine(ctx context.Context, userID, id, label string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO machines(id, user_id, label, last_seen) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET label = excluded.label, last_seen = excluded.last_seen`,
		id, userID, label, nowString())
	return err
}

// ListMachines lists a user's machines by name.
func (s *Store) ListMachines(ctx context.Context, userID string) ([]Machine, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, label, last_seen, COALESCE(ends, 0) FROM machines LEFT JOIN pairing_ends ON machine_id = id
		WHERE user_id = ? ORDER BY label, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Machine
	for rows.Next() {
		var m Machine
		var seen string
		var ends int64
		if err := rows.Scan(&m.ID, &m.Label, &seen, &ends); err != nil {
			return nil, err
		}
		if ends > 0 {
			m.PairingEnds = time.Unix(ends, 0)
		}
		if m.LastSeen, err = time.Parse(time.RFC3339Nano, seen); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ForgetMachine drops a machine from the list. One that still connects is
// remembered again.
func (s *Store) ForgetMachine(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM machines WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// PairingEnds is when a known machine's pairing ends: when its token does, or
// later if its owner extended it. A forgotten machine is ErrNotFound.
func (s *Store) PairingEnds(ctx context.Context, id string, token time.Time) (time.Time, error) {
	var ends int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO pairing_ends(machine_id, ends) SELECT id, ? FROM machines WHERE id = ?
		ON CONFLICT(machine_id) DO UPDATE SET ends = MAX(ends, excluded.ends) RETURNING ends`,
		token.Unix(), id).Scan(&ends)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, ErrNotFound
	}
	return time.Unix(ends, 0), err
}

// ExtendPairing lets a machine's token work until then.
func (s *Store) ExtendPairing(ctx context.Context, userID, id string, until time.Time) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO pairing_ends(machine_id, ends) SELECT id, ? FROM machines WHERE user_id = ? AND id = ?
		ON CONFLICT(machine_id) DO UPDATE SET ends = MAX(ends, excluded.ends)`, until.Unix(), userID, id)
	if err != nil {
		return err
	}
	return oneRow(res)
}
