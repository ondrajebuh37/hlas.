package store

import (
	"database/sql"
	"errors"
	"time"
)

type Moderator struct {
	ID          int64
	Name        string
	PwHash      string
	TOTPSecret  string
	Role        string
	Disabled    bool
	Failed      int
	LockedUntil int64
}

func (s *Store) CreateModerator(name, pwHash, totpSecret, role string) (int64, error) {
	if role != "moderator" && role != "admin" {
		return 0, ErrState
	}
	res, err := s.w.Exec(`INSERT INTO moderators (name, pw_hash, totp_secret, role, created_at) VALUES (?, ?, ?, ?, ?)`,
		name, pwHash, totpSecret, role, s.now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) ModeratorByName(name string) (*Moderator, error) {
	return s.moderator(`SELECT id, name, pw_hash, totp_secret, role, disabled, failed_logins, locked_until FROM moderators WHERE name = ?`, name)
}

func (s *Store) ModeratorByID(id int64) (*Moderator, error) {
	return s.moderator(`SELECT id, name, pw_hash, totp_secret, role, disabled, failed_logins, locked_until FROM moderators WHERE id = ?`, id)
}

func (s *Store) moderator(q string, arg any) (*Moderator, error) {
	var m Moderator
	var dis int
	err := s.w.QueryRow(q, arg).Scan(&m.ID, &m.Name, &m.PwHash, &m.TOTPSecret, &m.Role, &dis, &m.Failed, &m.LockedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	m.Disabled = dis == 1
	return &m, err
}

func (s *Store) ModeratorNames() (map[int64]string, error) {
	rows, err := s.r.Query(`SELECT id, name FROM moderators`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var n string
		rows.Scan(&id, &n)
		out[id] = n
	}
	return out, rows.Err()
}

func (s *Store) SetModeratorDisabled(name string, disabled bool) error {
	res, err := s.w.Exec(`UPDATE moderators SET disabled = ? WHERE name = ?`, b2i(disabled), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if disabled {
		_, err = s.w.Exec(`DELETE FROM admin_sessions WHERE moderator_id = (SELECT id FROM moderators WHERE name = ?)`, name)
	}
	return err
}

// Account lockout after repeated failures. Combined with per-IP rate limits
// this makes online password guessing impractical.
const (
	MaxFailedLogins = 5
	LockoutSeconds  = 15 * 60
)

// LoginFailed counts a failure and locks the account after MaxFailedLogins.
// Two single-statement updates on the single writer connection: concurrent
// failures cannot lose counts.
func (s *Store) LoginFailed(id int64) error {
	if _, err := s.w.Exec(`UPDATE moderators SET failed_logins = failed_logins + 1 WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := s.w.Exec(`UPDATE moderators SET failed_logins = 0, locked_until = ? WHERE id = ? AND failed_logins >= ?`,
		s.now()+LockoutSeconds, id, MaxFailedLogins)
	return err
}

// UseTOTPStep records the time step of an accepted code. It returns false if
// that step (or a later one) was already used, so a captured code cannot be
// replayed within its validity window.
func (s *Store) UseTOTPStep(id, step int64) (bool, error) {
	res, err := s.w.Exec(`UPDATE moderators SET totp_step = ? WHERE id = ? AND totp_step < ?`, step, id, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) LoginOK(id int64) error {
	_, err := s.w.Exec(`UPDATE moderators SET failed_logins = 0, locked_until = 0 WHERE id = ?`, id)
	return err
}

// Admin sessions. Only the SHA-256 of the session token is stored, so a
// database leak does not yield usable session cookies.
const (
	SessionMaxAge  = 12 * 3600
	SessionIdleMax = 60 * 60
)

func (s *Store) CreateSession(tokenHash []byte, moderatorID int64, csrf string) error {
	now := s.now()
	_, err := s.w.Exec(`INSERT INTO admin_sessions (token_hash, moderator_id, csrf, created_at, last_seen) VALUES (?, ?, ?, ?, ?)`,
		tokenHash, moderatorID, csrf, now, now)
	return err
}

// Session validates and refreshes a session. Expired sessions are deleted.
func (s *Store) Session(tokenHash []byte) (*Moderator, string, error) {
	var mid, created, seen int64
	var csrf string
	err := s.w.QueryRow(`SELECT moderator_id, csrf, created_at, last_seen FROM admin_sessions WHERE token_hash = ?`, tokenHash).Scan(&mid, &csrf, &created, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	now := s.now()
	if now-created > SessionMaxAge || now-seen > SessionIdleMax {
		s.DeleteSession(tokenHash)
		return nil, "", ErrNotFound
	}
	m, err := s.ModeratorByID(mid)
	if err != nil {
		return nil, "", err
	}
	if m.Disabled {
		return nil, "", ErrForbidden
	}
	if now-seen > 60 {
		s.w.Exec(`UPDATE admin_sessions SET last_seen = ? WHERE token_hash = ?`, now, tokenHash)
	}
	return m, csrf, nil
}

func (s *Store) DeleteSession(tokenHash []byte) error {
	_, err := s.w.Exec(`DELETE FROM admin_sessions WHERE token_hash = ?`, tokenHash)
	return err
}

type LogEntry struct {
	Moderator string
	Action    string
	Rule      string
	Reason    string
	At        time.Time
}

func (s *Store) CaseLog(caseID int64) ([]LogEntry, error) {
	rows, err := s.r.Query(`SELECT m.name, l.action, l.rule, l.reason, l.created_at FROM mod_log l JOIN moderators m ON m.id = l.moderator_id WHERE l.case_id = ? ORDER BY l.id`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var at int64
		if err := rows.Scan(&e.Moderator, &e.Action, &e.Rule, &e.Reason, &at); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
