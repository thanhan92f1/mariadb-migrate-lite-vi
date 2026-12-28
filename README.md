> **English** | [Tiếng Việt](README.vi.md)

# mariadb-migrate-lite-vi

[![CI](https://github.com/thanhan92f1/mariadb-migrate-lite-vi/actions/workflows/ci.yml/badge.svg)](https://github.com/thanhan92f1/mariadb-migrate-lite-vi/actions/workflows/ci.yml)

> An independent personal project. Not an official product of, and not endorsed by,
> the MariaDB Foundation or MariaDB plc. MariaDB is a trademark of MariaDB plc / MariaDB Foundation.

A small Go library and CLI for **versioned SQL migrations on MariaDB**: plain
`.up.sql` / `.down.sql` files, SHA-256 checksums, a history table, a
`GET_LOCK` advisory lock so two deployments never migrate at once, dry runs,
`-target` versions, and transactions wherever MariaDB allows them. Messages in
Vietnamese (default) or English.

## Install

Binaries for Linux, macOS and Windows are on the
[releases page](https://github.com/thanhan92f1/mariadb-migrate-lite-vi/releases)
(check `SHA256SUMS`). With Go 1.23+:

```sh
go install github.com/thanhan92f1/mariadb-migrate-lite-vi/cmd/mariadb-migrate-lite-vi@v0.1.0
```

## Migration files

```text
migrations/
  0001_create_customers.up.sql
  0001_create_customers.down.sql     (optional, needed for `down`)
  0002_seed_customers.up.sql
  20270105093000_add_orders.up.sql   (timestamps work too: any positive integer)
```

Files may contain several statements, comments and `DELIMITER` blocks for
procedures and triggers (as in the `mariadb` client). See
[`examples/migrations`](examples/migrations).

## CLI

```sh
export MIGRATE_DATABASE_URL='mariadb://app@<your-db-host>:3306/shop?tls=true'
export MARIADB_PASSWORD='…'            # or put it in the URL

mariadb-migrate-lite-vi create add_orders     # next NNNN_add_orders.{up,down}.sql
mariadb-migrate-lite-vi -dry-run up           # show what would run, change nothing
mariadb-migrate-lite-vi up                    # apply all pending migrations
mariadb-migrate-lite-vi -target 3 up          # apply up to and including version 3
mariadb-migrate-lite-vi -lang en status       # applied / pending / changed / dirty
mariadb-migrate-lite-vi down                  # roll back the latest migration
mariadb-migrate-lite-vi -target 1 down        # roll back everything after version 1
mariadb-migrate-lite-vi validate              # fail if applied files changed (CI)
mariadb-migrate-lite-vi repair                # forget dirty migrations after a manual fix
```

Flags: `-dir migrations`, `-table schema_migrations`, `-lock-timeout 30s`,
`-allow-out-of-order`, `-all` (down), `-lang vi|en`. Exit codes: 0 success,
1 migration error, 2 usage error.

## Transactions and MariaDB DDL

MariaDB **commits implicitly** before and after DDL statements such as `CREATE`,
`ALTER`, `DROP`, `RENAME` and `TRUNCATE` TABLE (see
[statements that cause an implicit commit](https://mariadb.com/kb/en/sql-statements-that-cause-an-implicit-commit/)).
A transaction around them would give a false sense of safety, so each
migration file is classified:

| File contains | How it runs | On failure |
| --- | --- | --- |
| only DML (`INSERT`, `UPDATE`, `DELETE`, `SET @x` …) | one transaction, including the history row | everything is rolled back; nothing is recorded |
| any statement with an implicit commit, or the line `-- migrate:no-transaction` | statement by statement; the history row is written as **dirty** first and cleared at the end | statements before the failing one stay applied; the migration stays dirty and every later `up`/`down` refuses to run until you fix the database by hand and run `repair` |

Tips: keep DDL and data changes in separate files; prefer one DDL statement per
file so a failure leaves a clear state; use `ALGORITHM=INPLACE, LOCK=NONE` hints
for big tables.

## History table and lock

```sql
CREATE TABLE schema_migrations (
  version BIGINT NOT NULL PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  checksum CHAR(64) NOT NULL,          -- SHA-256 of the .up.sql file (CRLF → LF)
  applied_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  execution_ms BIGINT NOT NULL DEFAULT 0,
  dirty TINYINT(1) NOT NULL DEFAULT 0
);
```

`up`, `down` and `repair` hold `GET_LOCK('migrate-lite:<hash of database+table>')`
on their connection for the whole run; a second run waits up to `-lock-timeout`
and then fails. Changing an applied `.up.sql` file is reported as a checksum
mismatch; add a new migration instead. A pending migration older than the
newest applied one fails unless `-allow-out-of-order` is given.

## Library

```go
import (
	"context"
	"database/sql"
	"embed"
	"io/fs"

	migrate "github.com/thanhan92f1/mariadb-migrate-lite-vi"
)

//go:embed migrations/*.sql
var files embed.FS

func migrateDB(ctx context.Context, db *sql.DB) error {
	sub, _ := fs.Sub(files, "migrations")
	migrations, err := migrate.Load(sub)
	if err != nil {
		return err
	}
	m := &migrate.Migrator{DB: db, Migrations: migrations}
	_, err = m.Up(ctx, 0) // 0 = latest
	return err
}
```

`Migrator` also offers `Down`, `Status`, `Validate`, `Repair` and `History`;
errors can be tested with `errors.Is` (`ErrDirty`, `ErrChecksumMismatch`,
`ErrOutOfOrder`, `ErrLockTimeout`, …). The `Log` callback receives one event
per step.

## Development

```sh
go vet ./... && go test ./...
MARIADB_TEST_DSN='root:<password>@tcp(127.0.0.1:3306)/' go test -v ./...   # integration
```

CI runs the integration tests and the CLI against MariaDB 10.11, 11.4 and 11.8.

## License

[MIT](LICENSE)
