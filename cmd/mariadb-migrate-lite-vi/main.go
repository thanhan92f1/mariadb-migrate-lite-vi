// Command mariadb-migrate-lite-vi runs versioned SQL migrations on MariaDB.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	migrate "github.com/thanhan92f1/mariadb-migrate-lite-vi"
	"github.com/thanhan92f1/mariadb-migrate-lite-vi/internal/dburl"
)

var version = "dev"

const usage = `Usage: mariadb-migrate-lite-vi [flags] COMMAND [args]

Commands:
  up                 apply pending migrations (up to -target)
  down               roll back the latest migration (or down to -target, or -all)
  status             list migrations and whether they are applied
  validate           fail if an applied file changed or a migration is dirty
  repair             forget dirty migrations after fixing the database by hand
  create NAME        create the next NNNN_NAME.up.sql / .down.sql pair
  version            print the version

The database URL comes from -database or MIGRATE_DATABASE_URL:
  mariadb://user@host:3306/database?tls=true   (password: URL or MARIADB_PASSWORD)

Flags:
`

type options struct {
	database         string
	dir              string
	table            string
	target           int64
	all              bool
	dryRun           bool
	allowOutOfOrder  bool
	lockTimeout      time.Duration
	lang             string
	command          string
	args             []string
	targetWasPresent bool
}

type messages struct{ en bool }

func (m messages) t(vi, en string) string {
	if m.en {
		return en
	}
	return vi
}

func parse(args []string, stderr io.Writer) (options, error) {
	o := options{}
	fs := flag.NewFlagSet("mariadb-migrate-lite-vi", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.database, "database", os.Getenv("MIGRATE_DATABASE_URL"), "database URL (default $MIGRATE_DATABASE_URL)")
	fs.StringVar(&o.dir, "dir", "migrations", "directory with migration files")
	fs.StringVar(&o.table, "table", "schema_migrations", "history table")
	fs.Func("target", "up: last version to apply; down: version to roll back to (0 = all)", func(s string) error {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil || v < 0 {
			return errors.New("must be a version number")
		}
		o.target, o.targetWasPresent = v, true
		return nil
	})
	fs.BoolVar(&o.all, "all", false, "down: roll back every migration")
	fs.BoolVar(&o.dryRun, "dry-run", false, "print what would run without changing the database")
	fs.BoolVar(&o.allowOutOfOrder, "allow-out-of-order", false, "apply pending migrations older than the latest applied one")
	fs.DurationVar(&o.lockTimeout, "lock-timeout", 30*time.Second, "how long to wait for another migration run (GET_LOCK)")
	fs.StringVar(&o.lang, "lang", "vi", "output language: vi or en")
	showVersion := fs.Bool("version", false, "print the version (same as the version command)")
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return o, err
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
	if o.lang != "vi" && o.lang != "en" {
		return o, fmt.Errorf("-lang must be vi or en, got %q", o.lang)
	}
	if *showVersion {
		positional = append([]string{"version"}, positional...)
	}
	if len(positional) == 0 {
		fs.Usage()
		return o, errors.New("missing command")
	}
	o.command, o.args = positional[0], positional[1:]
	return o, nil
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	o, err := parse(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	msg := messages{en: o.lang == "en"}
	switch o.command {
	case "version":
		fmt.Fprintln(stdout, "mariadb-migrate-lite-vi", version)
		return 0
	case "create":
		return create(o, msg, stdout, stderr)
	case "up", "down", "status", "validate", "repair":
	default:
		fmt.Fprintf(stderr, "error: %s %q\n", msg.t("lệnh không hợp lệ", "unknown command"), o.command)
		return 2
	}
	if len(o.args) != 0 {
		fmt.Fprintf(stderr, "error: %s %q\n", msg.t("thừa tham số", "unexpected argument"), o.args[0])
		return 2
	}
	migrations, err := migrate.Load(os.DirFS(o.dir))
	if err != nil {
		fmt.Fprintf(stderr, "error: %s: %v\n", o.dir, err)
		return 2
	}
	if o.database == "" {
		fmt.Fprintln(stderr, "error:", msg.t("thiếu -database hoặc biến môi trường MIGRATE_DATABASE_URL",
			"set -database or MIGRATE_DATABASE_URL"))
		return 2
	}
	dsn, err := dburl.DSN(o.database)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	defer db.Close()
	m := &migrate.Migrator{
		DB:              db,
		Migrations:      migrations,
		Table:           o.table,
		LockTimeout:     o.lockTimeout,
		DryRun:          o.dryRun,
		AllowOutOfOrder: o.allowOutOfOrder,
		Log:             func(ev migrate.Event) { printEvent(stdout, msg, ev) },
	}
	if err := execute(ctx, m, o, msg, stdout); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		explain(stderr, msg, err)
		return 1
	}
	return 0
}

func execute(ctx context.Context, m *migrate.Migrator, o options, msg messages, stdout io.Writer) error {
	switch o.command {
	case "up":
		done, err := m.Up(ctx, o.target)
		if err == nil && len(done) == 0 {
			fmt.Fprintln(stdout, msg.t("Không có migration nào cần chạy.", "Nothing to apply."))
		}
		return err
	case "down":
		target := int64(-1)
		switch {
		case o.all:
			target = 0
		case o.targetWasPresent:
			target = o.target
		}
		done, err := m.Down(ctx, target)
		if err == nil && len(done) == 0 {
			fmt.Fprintln(stdout, msg.t("Không có migration nào để hoàn tác.", "Nothing to roll back."))
		}
		return err
	case "status":
		rows, err := m.Status(ctx)
		if err != nil {
			return err
		}
		printStatus(stdout, msg, rows)
		return nil
	case "validate":
		if err := m.Validate(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, msg.t("Hợp lệ.", "OK."))
		return nil
	case "repair":
		n, err := m.Repair(ctx)
		if err == nil {
			fmt.Fprintf(stdout, msg.t("Đã xoá %d migration đang dở (dirty).\n", "Removed %d dirty migration(s).\n"), n)
		}
		return err
	}
	return nil
}

func printEvent(w io.Writer, msg messages, ev migrate.Event) {
	verb := map[migrate.Direction]string{migrate.Up: msg.t("Áp dụng", "Applied"), migrate.Down: msg.t("Hoàn tác", "Rolled back")}[ev.Direction]
	if ev.DryRun {
		verb = map[migrate.Direction]string{migrate.Up: msg.t("Sẽ áp dụng", "Would apply"), migrate.Down: msg.t("Sẽ hoàn tác", "Would roll back")}[ev.Direction]
	}
	mode := msg.t("trong transaction", "in a transaction")
	if !ev.Transactional {
		mode = msg.t("không transaction: có DDL, MariaDB tự commit", "no transaction: contains DDL, MariaDB commits implicitly")
	}
	fmt.Fprintf(w, "%s %d_%s (%s", verb, ev.Migration.Version, ev.Migration.Name, mode)
	if !ev.DryRun {
		fmt.Fprintf(w, ", %s", ev.Duration.Round(time.Millisecond))
	}
	fmt.Fprintln(w, ")")
	if ev.DryRun {
		for _, s := range ev.Statements {
			fmt.Fprintf(w, "    %s;\n", strings.ReplaceAll(s, "\n", "\n    "))
		}
	}
}

func printStatus(w io.Writer, msg messages, rows []migrate.Status) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, msg.t("PHIÊN BẢN\tTÊN\tTRẠNG THÁI\tLÚC CHẠY", "VERSION\tNAME\tSTATE\tAPPLIED AT"))
	for _, r := range rows {
		state := msg.t("chờ chạy", "pending")
		switch {
		case r.Dirty:
			state = msg.t("DỞ DANG (dirty)", "DIRTY")
		case r.Missing:
			state = msg.t("đã chạy, MẤT FILE", "applied, FILE MISSING")
		case r.Changed:
			state = msg.t("đã chạy, FILE BỊ SỬA", "applied, FILE CHANGED")
		case r.Applied:
			state = msg.t("đã chạy", "applied")
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", r.Version, r.Name, state, r.AppliedAt)
	}
	_ = tw.Flush()
}

func explain(w io.Writer, msg messages, err error) {
	switch {
	case errors.Is(err, migrate.ErrDirty):
		fmt.Fprintln(w, msg.t(
			"Gợi ý: MariaDB không hoàn tác được DDL. Kiểm tra CSDL, sửa tay phần đã chạy dở rồi chạy `repair`.",
			"Hint: MariaDB cannot roll back DDL. Inspect the database, finish or undo the partial change, then run `repair`."))
	case errors.Is(err, migrate.ErrChecksumMismatch):
		fmt.Fprintln(w, msg.t(
			"Gợi ý: không sửa migration đã chạy; hãy tạo migration mới.",
			"Hint: do not edit applied migrations; add a new one instead."))
	case errors.Is(err, migrate.ErrLockTimeout):
		fmt.Fprintln(w, msg.t(
			"Gợi ý: một tiến trình migration khác đang chạy trên CSDL này.",
			"Hint: another migration run holds the lock on this database."))
	}
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func create(o options, msg messages, stdout, stderr io.Writer) int {
	if len(o.args) != 1 || !nameRe.MatchString(o.args[0]) {
		fmt.Fprintln(stderr, "error:", msg.t("cần đúng một tên, ví dụ: create add_orders_status", "expected one name, e.g. create add_orders_status"))
		return 2
	}
	if err := os.MkdirAll(o.dir, 0o755); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	existing, err := migrate.Load(os.DirFS(o.dir))
	if err != nil {
		fmt.Fprintf(stderr, "error: %s: %v\n", o.dir, err)
		return 2
	}
	next := int64(1)
	if n := len(existing); n > 0 {
		next = existing[n-1].Version + 1
	}
	for _, kind := range []string{"up", "down"} {
		path := filepath.Join(o.dir, fmt.Sprintf("%04d_%s.%s.sql", next, o.args[0], kind))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
		fmt.Fprintf(f, "-- %s: %s\n", kind, o.args[0])
		if err := f.Close(); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
		fmt.Fprintln(stdout, path)
	}
	return 0
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}
