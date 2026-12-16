package store

import (
	"context"
	"time"
)

// Machine is one that has connected, whether it is now or not.
type Machine struct {
	ID       string
	Label    string
	LastSeen time.Time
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
	rows, err := s.db.QueryContext(ctx, `SELECT id, label, last_seen FROM machines WHERE user_id = ? ORDER BY label, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Machine
	for rows.Next() {
		var m Machine
		var seen string
		if err := rows.Scan(&m.ID, &m.Label, &seen); err != nil {
			return nil, err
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
