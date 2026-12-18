package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// The OS owns the login switch. Only references to saved commands and the
// outcome of the last login belong in the workspace.
type StartupServices struct {
	Revision   int64             `json:"revision"`
	CommandIDs []string          `json:"commandIds"`
	Session    string            `json:"session,omitempty"`
	Failures   map[string]string `json:"failures,omitempty"`
}

// Forget a removed command in the same transaction, so recreating its ID
// cannot silently restore permission to start it at login.
func pruneStartupServices(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE settings SET value=json_set(settings.value,
		'$.revision', json_extract(settings.value,'$.revision')+1,
		'$.commandIds', json((SELECT json_group_array(c.value) FROM json_each(settings.value,'$.commandIds') c
			WHERE c.value IN (SELECT id FROM commands))),
		'$.failures', json((SELECT json_group_object(f.key,f.value) FROM json_each(settings.value,'$.failures') f
			WHERE f.key IN (SELECT id FROM commands))))
		WHERE settings.key='startupServices' AND EXISTS (
			SELECT 1 FROM json_each(settings.value,'$.commandIds') c WHERE c.value NOT IN (SELECT id FROM commands)
		)`)
	return err
}

func (s *Store) ReadStartupServices(ctx context.Context) (StartupServices, error) {
	plan := StartupServices{CommandIDs: []string{}}
	err := s.ReadSetting(ctx, "startupServices", &plan)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return plan, err
}

// A login claim and a settings edit compete for the same revision. Only one
// process can win a claim, even for a service that exits immediately.
func (s *Store) SaveStartupServices(ctx context.Context, plan StartupServices) error {
	expected := plan.Revision
	plan.Revision++
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO settings(key,value)
		SELECT 'startupServices',?1 WHERE NOT EXISTS (
			SELECT 1 FROM json_each(?1,'$.commandIds') WHERE value NOT IN (SELECT id FROM commands))
		ON CONFLICT(key) DO UPDATE SET value=excluded.value
		WHERE json_extract(settings.value,'$.revision')=?2`, string(raw), expected)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}
