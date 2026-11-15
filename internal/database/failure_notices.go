package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const dismissedRunFailuresKey = "dismissed-run-failures"

func (s *Store) DismissedRunFailures(ctx context.Context) ([]string, error) {
	ids := []string{}
	err := s.ReadSetting(ctx, dismissedRunFailuresKey, &ids)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, err
}

// Merge under SQLite's immediate transaction so separate windows cannot lose
// each other's acknowledgements. No execution state or history is changed.
func (s *Store) DismissRunFailures(ctx context.Context, ids []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	saved := []string{}
	if err = tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", dismissedRunFailuresKey).Scan(&raw); err == nil {
		if err = json.Unmarshal([]byte(raw), &saved); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	seen := make(map[string]bool, len(saved)+len(ids))
	for _, id := range saved {
		seen[id] = true
	}
	changed := false
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			saved = append(saved, id)
			changed = true
		}
	}
	if changed {
		data, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, dismissedRunFailuresKey, string(data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
