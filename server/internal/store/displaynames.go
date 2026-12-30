package store

import (
	"database/sql"
	"errors"
	"time"
)

// A row stays after its name was cleared ("" then): clearing and setting
// again is no way around the limit on changes.
const displayNamesTable = `CREATE TABLE IF NOT EXISTS display_names (
	user_id INTEGER PRIMARY KEY, -- the Mumble user id
	name    TEXT NOT NULL,       -- "": none
	since   INTEGER NOT NULL,    -- the first of the counted changes, Unix milliseconds
	changes INTEGER NOT NULL     -- since then
)`

var ErrTooManyChanges = errors.New("too many changes")

// SetDisplayName gives a registered user a display name ("": none), at
// most limit times per window. Clearing and the name it has already are
// always allowed and do not count.
func (s *Store) SetDisplayName(userID uint32, name string, now time.Time, limit int, window time.Duration) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	var since int64
	var changes int
	err = tx.QueryRow(`SELECT name, since, changes FROM display_names WHERE user_id = ?`, userID).Scan(&old, &since, &changes)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if name == old {
		return nil
	}
	if name != "" {
		// Also when the clock went back: nobody waits for longer than the window.
		if age := now.UnixMilli() - since; age < 0 || age >= window.Milliseconds() {
			since, changes = now.UnixMilli(), 0
		}
		if changes >= limit {
			return ErrTooManyChanges
		}
		changes++
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO display_names (user_id, name, since, changes) VALUES (?, ?, ?, ?)`, userID, name, since, changes); err != nil {
		return err
	}
	return tx.Commit()
}

// DisplayNames are the display names by user id (only of users with one).
func (s *Store) DisplayNames() (map[uint32]string, error) {
	rows, err := s.db.Query(`SELECT user_id, name FROM display_names WHERE name != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32]string{}
	for rows.Next() {
		var id uint32
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// ForgetDisplayName removes all about a user who is gone.
func (s *Store) ForgetDisplayName(userID uint32) error {
	_, err := s.db.Exec(`DELETE FROM display_names WHERE user_id = ?`, userID)
	return err
}

// AccountNames are the names of all accounts, also of guests and of those
// that never connected.
func (s *Store) AccountNames() ([]string, error) {
	return column[string](s.db, `SELECT name FROM accounts`)
}
