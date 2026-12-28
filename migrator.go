package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Errors returned by Migrator; test them with errors.Is.
var (
	ErrDirty            = errors.New("a previous migration failed half-way (dirty)")
	ErrChecksumMismatch = errors.New("an applied migration file was changed")
	ErrOutOfOrder       = errors.New("a pending migration is older than the latest applied one")
	ErrUnknownTarget    = errors.New("target version does not exist")
	ErrNoDown           = errors.New("migration has no down file")
	ErrMissingFile      = errors.New("an applied migration has no file")
	ErrLockTimeout      = errors.New("timed out waiting for the migration lock")
)

// Direction of a migration step.
type Direction string

// Directions.
const (
	Up   Direction = "up"
	Down Direction = "down"
)

// Event is reported to Migrator.Log for every step.
type Event struct {
	Direction     Direction
	Migration     Migration
	Transactional bool
	DryRun        bool
	Statements    []string
	Duration      time.Duration
}

// Applied is a row of the history table.
type Applied struct {
	Version   int64
	Name      string
	Checksum  string
	AppliedAt string
	Dirty     bool
}

// Status describes one migration for the status command.
type Status struct {
	Version   int64
	Name      string
	Applied   bool
	AppliedAt string
	Dirty     bool
	Changed   bool // checksum differs from the history table
	Missing   bool // recorded as applied but the file is gone
}

// Migrator applies migrations to one database.
type Migrator struct {
	DB         *sql.DB
	Migrations []Migration

	// Table is the history table name (default "schema_migrations").
	Table string

	// LockTimeout is how long to wait for GET_LOCK (default 30s).
	LockTimeout time.Duration

	// DryRun reports the steps without executing anything or creating the
	// history table.
	DryRun bool

	// AllowOutOfOrder applies pending migrations older than the latest
	// applied one instead of failing.
	AllowOutOfOrder bool

	// Log receives one event per migration step; may be nil.
	Log func(Event)
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]{0,63}$`)

func (m *Migrator) table() (string, error) {
	t := m.Table
	if t == "" {
		t = "schema_migrations"
	}
	if !identRe.MatchString(t) {
		return "", fmt.Errorf("invalid history table name %q", t)
	}
	return "`" + t + "`", nil
}

// session is one connection holding the advisory lock.
type session struct {
	conn  *sql.Conn
	table string
	lock  string
}

// open takes a connection; with write it also takes the advisory lock and
// creates the history table.
func (m *Migrator) open(ctx context.Context, write bool) (*session, error) {
	table, err := m.table()
	if err != nil {
		return nil, err
	}
	conn, err := m.DB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	s := &session{conn: conn, table: table}
	if !write {
		return s, nil
	}
	var db sql.NullString
	if err := conn.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&db); err != nil {
		conn.Close()
		return nil, err
	}
	// GET_LOCK names are limited to 64 characters: hash database and table.
	sum := sha256.Sum256([]byte(db.String + "." + table))
	s.lock = "migrate-lite:" + hex.EncodeToString(sum[:])[:32]
	timeout := m.LockTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", s.lock, timeout.Seconds()).Scan(&got); err != nil {
		conn.Close()
		return nil, err
	}
	if !got.Valid || got.Int64 != 1 {
		conn.Close()
		return nil, ErrLockTimeout
	}
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+table+` (
  version BIGINT NOT NULL PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  checksum CHAR(64) NOT NULL,
  applied_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  execution_ms BIGINT NOT NULL DEFAULT 0,
  dirty TINYINT(1) NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *session) close() {
	if s.lock != "" {
		// Use a fresh context: the lock must be released even after a cancel.
		var released sql.NullInt64
		_ = s.conn.QueryRowContext(context.Background(), "SELECT RELEASE_LOCK(?)", s.lock).Scan(&released)
	}
	_ = s.conn.Close()
}

func (s *session) history(ctx context.Context) ([]Applied, error) {
	rows, err := s.conn.QueryContext(ctx, "SELECT version, name, checksum, CAST(applied_at AS CHAR), dirty FROM "+s.table+" ORDER BY version")
	if err != nil {
		var me *mysql.MySQLError
		if errors.As(err, &me) && me.Number == 1146 { // table missing (dry run)
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []Applied
	for rows.Next() {
		var a Applied
		if err := rows.Scan(&a.Version, &a.Name, &a.Checksum, &a.AppliedAt, &a.Dirty); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// History returns the rows of the history table (empty if it does not exist).
func (m *Migrator) History(ctx context.Context) ([]Applied, error) {
	s, err := m.open(ctx, false)
	if err != nil {
		return nil, err
	}
	defer s.close()
	return s.history(ctx)
}

// Status lists every known or applied migration.
func (m *Migrator) Status(ctx context.Context) ([]Status, error) {
	applied, err := m.History(ctx)
	if err != nil {
		return nil, err
	}
	byVersion := map[int64]Applied{}
	for _, a := range applied {
		byVersion[a.Version] = a
	}
	var out []Status
	for _, mig := range m.Migrations {
		st := Status{Version: mig.Version, Name: mig.Name}
		if a, ok := byVersion[mig.Version]; ok {
			st.Applied, st.AppliedAt, st.Dirty = true, a.AppliedAt, a.Dirty
			st.Changed = a.Checksum != mig.Checksum
			delete(byVersion, mig.Version)
		}
		out = append(out, st)
	}
	for _, a := range applied {
		if _, ok := byVersion[a.Version]; ok {
			out = append(out, Status{Version: a.Version, Name: a.Name, Applied: true, AppliedAt: a.AppliedAt, Dirty: a.Dirty, Missing: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Validate checks the history table against the files: no dirty rows and no
// changed checksums.
func (m *Migrator) Validate(ctx context.Context) error {
	applied, err := m.History(ctx)
	if err != nil {
		return err
	}
	return m.validate(applied)
}

func (m *Migrator) validate(applied []Applied) error {
	files := map[int64]Migration{}
	for _, mig := range m.Migrations {
		files[mig.Version] = mig
	}
	for _, a := range applied {
		if a.Dirty {
			return fmt.Errorf("%w: version %d (%s); fix the database by hand, then run repair", ErrDirty, a.Version, a.Name)
		}
		if f, ok := files[a.Version]; ok && f.Checksum != a.Checksum {
			return fmt.Errorf("%w: version %d (%s)", ErrChecksumMismatch, a.Version, a.Name)
		}
	}
	return nil
}

// Up applies pending migrations in version order up to and including
// target (0 = all). It returns the applied migrations.
func (m *Migrator) Up(ctx context.Context, target int64) ([]Migration, error) {
	if target != 0 && m.find(target) == nil {
		return nil, fmt.Errorf("%w: %d", ErrUnknownTarget, target)
	}
	s, err := m.open(ctx, !m.DryRun)
	if err != nil {
		return nil, err
	}
	defer s.close()
	applied, err := s.history(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.validate(applied); err != nil {
		return nil, err
	}
	done := map[int64]bool{}
	var latest int64
	for _, a := range applied {
		done[a.Version] = true
		latest = max(latest, a.Version)
	}
	var pending []Migration
	for _, mig := range m.Migrations {
		if done[mig.Version] || (target != 0 && mig.Version > target) {
			continue
		}
		if mig.Version < latest && !m.AllowOutOfOrder {
			return nil, fmt.Errorf("%w: %d < %d (use AllowOutOfOrder / --allow-out-of-order)", ErrOutOfOrder, mig.Version, latest)
		}
		pending = append(pending, mig)
	}
	var out []Migration
	for _, mig := range pending {
		if err := m.step(ctx, s, mig, Up); err != nil {
			return out, fmt.Errorf("version %d (%s): %w", mig.Version, mig.Name, err)
		}
		out = append(out, mig)
	}
	return out, nil
}

// Down rolls back applied migrations newer than target, newest first.
// A negative target rolls back only the latest migration; 0 rolls back all.
func (m *Migrator) Down(ctx context.Context, target int64) ([]Migration, error) {
	if target > 0 && m.find(target) == nil {
		return nil, fmt.Errorf("%w: %d", ErrUnknownTarget, target)
	}
	s, err := m.open(ctx, !m.DryRun)
	if err != nil {
		return nil, err
	}
	defer s.close()
	applied, err := s.history(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.validate(applied); err != nil {
		return nil, err
	}
	var steps []Migration
	for i := len(applied) - 1; i >= 0; i-- {
		a := applied[i]
		if target >= 0 && a.Version <= target {
			break
		}
		mig := m.find(a.Version)
		if mig == nil {
			return nil, fmt.Errorf("%w: version %d (%s)", ErrMissingFile, a.Version, a.Name)
		}
		if !mig.HasDown {
			return nil, fmt.Errorf("%w: version %d (%s)", ErrNoDown, a.Version, a.Name)
		}
		steps = append(steps, *mig)
		if target < 0 {
			break
		}
	}
	var out []Migration
	for _, mig := range steps {
		if err := m.step(ctx, s, mig, Down); err != nil {
			return out, fmt.Errorf("version %d (%s): %w", mig.Version, mig.Name, err)
		}
		out = append(out, mig)
	}
	return out, nil
}

// Repair deletes dirty rows from the history table after the database has
// been fixed by hand; the affected migrations are then considered pending.
func (m *Migrator) Repair(ctx context.Context) (int64, error) {
	s, err := m.open(ctx, !m.DryRun)
	if err != nil {
		return 0, err
	}
	defer s.close()
	if m.DryRun {
		applied, err := s.history(ctx)
		var n int64
		for _, a := range applied {
			if a.Dirty {
				n++
			}
		}
		return n, err
	}
	res, err := s.conn.ExecContext(ctx, "DELETE FROM "+s.table+" WHERE dirty = 1")
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (m *Migrator) find(version int64) *Migration {
	for i := range m.Migrations {
		if m.Migrations[i].Version == version {
			return &m.Migrations[i]
		}
	}
	return nil
}

func (m *Migrator) step(ctx context.Context, s *session, mig Migration, dir Direction) error {
	script := mig.Up
	if dir == Down {
		script = mig.Down
	}
	ev := Event{
		Direction:     dir,
		Migration:     mig,
		Transactional: Transactional(script),
		DryRun:        m.DryRun,
		Statements:    SplitStatements(script),
	}
	start := time.Now()
	var err error
	switch {
	case m.DryRun:
	case ev.Transactional:
		err = m.runInTransaction(ctx, s, mig, dir, ev.Statements, start)
	default:
		err = m.runWithoutTransaction(ctx, s, mig, dir, ev.Statements, start)
	}
	ev.Duration = time.Since(start)
	if err == nil && m.Log != nil {
		m.Log(ev)
	}
	return err
}

func (m *Migrator) runInTransaction(ctx context.Context, s *session, mig Migration, dir Direction, stmts []string, start time.Time) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for i, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("statement %d: %w (rolled back)", i+1, err)
		}
	}
	if dir == Up {
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.table+" (version, name, checksum, execution_ms) VALUES (?, ?, ?, ?)",
			mig.Version, mig.Name, mig.Checksum, time.Since(start).Milliseconds())
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM "+s.table+" WHERE version = ?", mig.Version)
	}
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// runWithoutTransaction marks the migration dirty first, so a failure in the
// middle of DDL (which MariaDB cannot roll back) blocks later runs until a
// human has looked at it.
func (m *Migrator) runWithoutTransaction(ctx context.Context, s *session, mig Migration, dir Direction, stmts []string, start time.Time) error {
	var err error
	if dir == Up {
		_, err = s.conn.ExecContext(ctx, "INSERT INTO "+s.table+" (version, name, checksum, dirty) VALUES (?, ?, ?, 1)",
			mig.Version, mig.Name, mig.Checksum)
	} else {
		_, err = s.conn.ExecContext(ctx, "UPDATE "+s.table+" SET dirty = 1 WHERE version = ?", mig.Version)
	}
	if err != nil {
		return err
	}
	for i, stmt := range stmts {
		if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("statement %d: %w; %w: DDL cannot be rolled back, statements 1-%d were applied", i+1, err, ErrDirty, i)
		}
	}
	if dir == Up {
		_, err = s.conn.ExecContext(ctx, "UPDATE "+s.table+" SET dirty = 0, execution_ms = ?, applied_at = CURRENT_TIMESTAMP(6) WHERE version = ?",
			time.Since(start).Milliseconds(), mig.Version)
	} else {
		_, err = s.conn.ExecContext(ctx, "DELETE FROM "+s.table+" WHERE version = ?", mig.Version)
	}
	return err
}
