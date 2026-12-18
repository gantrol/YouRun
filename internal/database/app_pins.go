package database

import (
	"context"
	"encoding/json"
)

// Replacing a slot must never overwrite a newer choice from another window.
func (s *Store) SaveAppPins(ctx context.Context, key string, previous, pins []string) error {
	before, _ := json.Marshal(previous)
	after, _ := json.Marshal(pins)
	result, err := s.db.ExecContext(ctx, `INSERT INTO settings(key,value)
		SELECT ?1,?2 WHERE coalesce((SELECT value FROM settings WHERE key=?1),'[]')=?3
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, string(after), string(before))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrConflict
	}
	return err
}
