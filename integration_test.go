package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Integration tests need a server: MARIADB_TEST_DSN=root:pw@tcp(127.0.0.1:3306)/

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	base := os.Getenv("MARIADB_TEST_DSN")
	if base == "" {
		t.Skip("MARIADB_TEST_DSN not set")
	}
	cfg, err := mysql.ParseDSN(base)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("migrate_it_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	cfg.DBName = name
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = admin.Exec("DROP DATABASE " + name)
		_ = admin.Close()
	})
	return db
}

func files(pairs ...string) []Migration {
	fsys := fstest.MapFS{}
	for i := 0; i+1 < len(pairs); i += 2 {
		fsys[pairs[i]] = &fstest.MapFile{Data: []byte(pairs[i+1])}
	}
	migs, err := Load(fsys)
	if err != nil {
		panic(err)
	}
	return migs
}

var shop = []string{
	"0001_create_customers.up.sql", "CREATE TABLE customers (id INT PRIMARY KEY, email VARCHAR(100) NOT NULL);",
	"0001_create_customers.down.sql", "DROP TABLE customers;",
	"0002_seed.up.sql", "INSERT INTO customers (id, email) VALUES (1, 'a@example.com');\nINSERT INTO customers (id, email) VALUES (2, 'b@example.com');",
	"0002_seed.down.sql", "DELETE FROM customers WHERE id IN (1, 2);",
	"0003_add_status.up.sql", "ALTER TABLE customers ADD status VARCHAR(20) NOT NULL DEFAULT 'active';\nCREATE INDEX idx_status ON customers (status);",
	"0003_add_status.down.sql", "ALTER TABLE customers DROP INDEX idx_status, DROP COLUMN status;",
}

func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func versions(ms []Migration) []int64 {
	var out []int64
	for _, m := range ms {
		out = append(out, m.Version)
	}
	return out
}

func TestUpDownTargetAndDryRun(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	var events []Event
	m := &Migrator{DB: db, Migrations: files(shop...), Log: func(e Event) { events = append(events, e) }}

	dry := &Migrator{DB: db, Migrations: m.Migrations, DryRun: true}
	planned, err := dry.Up(ctx, 0)
	if err != nil || fmt.Sprint(versions(planned)) != "[1 2 3]" {
		t.Fatalf("dry run: %v %v", versions(planned), err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE()"); n != 0 {
		t.Fatalf("dry run created %d tables", n)
	}

	done, err := m.Up(ctx, 2)
	if err != nil || fmt.Sprint(versions(done)) != "[1 2]" {
		t.Fatalf("up to 2: %v %v", versions(done), err)
	}
	if events[0].Transactional || !events[1].Transactional {
		t.Fatalf("CREATE TABLE must run without a transaction, INSERTs inside one: %+v", events)
	}
	status, err := m.Status(ctx)
	if err != nil || len(status) != 3 || !status[1].Applied || status[2].Applied {
		t.Fatalf("status: %+v %v", status, err)
	}

	if done, err = m.Up(ctx, 0); err != nil || fmt.Sprint(versions(done)) != "[3]" {
		t.Fatalf("up: %v %v", versions(done), err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM customers WHERE status = 'active'"); n != 2 {
		t.Fatalf("rows: %d", n)
	}
	if done, err = m.Up(ctx, 0); err != nil || len(done) != 0 {
		t.Fatalf("second up must be a no-op: %v %v", versions(done), err)
	}

	if done, err = m.Down(ctx, -1); err != nil || fmt.Sprint(versions(done)) != "[3]" {
		t.Fatalf("down one: %v %v", versions(done), err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND COLUMN_NAME = 'status'"); n != 0 {
		t.Fatal("status column should be gone")
	}
	if done, err = m.Down(ctx, 0); err != nil || fmt.Sprint(versions(done)) != "[2 1]" {
		t.Fatalf("down all: %v %v", versions(done), err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM schema_migrations"); n != 0 {
		t.Fatalf("history rows left: %d", n)
	}
	if _, err := m.Up(ctx, 99); !errors.Is(err, ErrUnknownTarget) {
		t.Fatalf("unknown target: %v", err)
	}
}

func TestFailedTransactionalMigrationRollsBack(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	m := &Migrator{DB: db, Migrations: files(append(shop[:6:6],
		"0003_bad_dml.up.sql", "INSERT INTO customers (id, email) VALUES (3, 'c@example.com');\nINSERT INTO no_such_table VALUES (1);")...)}
	_, err := m.Up(ctx, 0)
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("expected a rolled back error, got %v", err)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM customers"); n != 2 {
		t.Fatalf("row 3 must be rolled back, have %d rows", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM schema_migrations WHERE version = 3"); n != 0 {
		t.Fatal("failed migration recorded")
	}
	if err := m.Validate(ctx); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestFailedDDLMarksDirtyUntilRepair(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	bad := files("0001_two_tables.up.sql", "CREATE TABLE t1 (id INT PRIMARY KEY);\nALTER TABLE missing ADD x INT;")
	m := &Migrator{DB: db, Migrations: bad}
	if _, err := m.Up(ctx, 0); !errors.Is(err, ErrDirty) {
		t.Fatalf("expected ErrDirty, got %v", err)
	}
	if err := m.Validate(ctx); !errors.Is(err, ErrDirty) {
		t.Fatalf("validate: %v", err)
	}
	if _, err := m.Up(ctx, 0); !errors.Is(err, ErrDirty) {
		t.Fatalf("up must refuse while dirty: %v", err)
	}
	if n, err := m.Repair(ctx); err != nil || n != 1 {
		t.Fatalf("repair: %d %v", n, err)
	}
	m.Migrations = files("0001_two_tables.up.sql", "CREATE TABLE IF NOT EXISTS t1 (id INT PRIMARY KEY);\nCREATE TABLE t2 (id INT PRIMARY KEY);")
	if _, err := m.Up(ctx, 0); err != nil {
		t.Fatalf("up after repair: %v", err)
	}
}

func TestChecksumAndOutOfOrder(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	m := &Migrator{DB: db, Migrations: files(shop[0], shop[1], shop[8], shop[9])} // versions 1 and 3
	if _, err := m.Up(ctx, 0); err != nil {
		t.Fatal(err)
	}
	m.Migrations = files(shop...)
	if _, err := m.Up(ctx, 0); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("expected ErrOutOfOrder, got %v", err)
	}
	m.AllowOutOfOrder = true
	if done, err := m.Up(ctx, 0); err != nil || fmt.Sprint(versions(done)) != "[2]" {
		t.Fatalf("out of order: %v %v", versions(done), err)
	}
	// Edit the up file of version 1 after it was applied.
	m.Migrations = files(append([]string{shop[0], shop[1] + "\n-- edited"}, shop[2:]...)...)
	if err := m.Validate(ctx); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("validate: %v", err)
	}
	status, _ := m.Status(ctx)
	if !status[0].Changed {
		t.Fatalf("status should report the change: %+v", status[0])
	}
}

func TestLockSerialisesRuns(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	holder := &Migrator{DB: db, Migrations: files(shop...)}
	s, err := holder.open(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	waiting := &Migrator{DB: db, Migrations: holder.Migrations, LockTimeout: time.Second}
	started := time.Now()
	if _, err := waiting.Up(ctx, 0); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("expected ErrLockTimeout, got %v", err)
	}
	if time.Since(started) < 900*time.Millisecond {
		t.Fatal("did not wait for the lock")
	}
	s.close()
	if _, err := waiting.Up(ctx, 0); err != nil {
		t.Fatalf("after release: %v", err)
	}
}
