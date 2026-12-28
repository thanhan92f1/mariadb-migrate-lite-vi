// Package migrate runs versioned SQL migrations against MariaDB.
//
// Migrations are pairs of files named VERSION_name.up.sql and
// VERSION_name.down.sql (the down file is optional). Applied versions are
// recorded with a SHA-256 checksum in a history table; runs are serialised
// with GET_LOCK so that two deployments cannot migrate at the same time.
package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Migration is one versioned migration.
type Migration struct {
	Version  int64
	Name     string
	Up       string // contents of the .up.sql file
	Down     string // contents of the .down.sql file, empty when absent
	HasDown  bool
	Checksum string // hex SHA-256 of Up with line endings normalised
}

// NoTransactionDirective in a migration file forces statement-by-statement
// execution without a transaction.
const NoTransactionDirective = "-- migrate:no-transaction"

var fileRe = regexp.MustCompile(`^(\d+)_([A-Za-z0-9][A-Za-z0-9_.-]*)\.(up|down)\.sql$`)

// Load reads migrations from the root of fsys (for example os.DirFS("migrations")
// or an embed.FS sub-tree). Other files are ignored.
func Load(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	byVersion := map[int64]*Migration{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := fileRe.FindStringSubmatch(e.Name())
		if m == nil {
			if strings.HasSuffix(e.Name(), ".sql") {
				return nil, fmt.Errorf("%s: name must look like 0001_create_users.up.sql", e.Name())
			}
			continue
		}
		version, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("%s: version must be a positive integer", e.Name())
		}
		data, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		mig := byVersion[version]
		if mig == nil {
			mig = &Migration{Version: version, Name: m[2]}
			byVersion[version] = mig
		} else if mig.Name != m[2] {
			return nil, fmt.Errorf("version %d is used by %q and %q", version, mig.Name, m[2])
		}
		if m[3] == "up" {
			mig.Up = text
			mig.Checksum = Checksum(text)
		} else {
			mig.Down = text
			mig.HasDown = true
		}
	}
	out := make([]Migration, 0, len(byVersion))
	for _, m := range byVersion {
		if m.Checksum == "" {
			return nil, fmt.Errorf("version %d (%s) has a down file but no up file", m.Version, m.Name)
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Checksum returns the hex SHA-256 of a migration script with CRLF line
// endings normalised, so checkouts on Windows produce the same value.
func Checksum(script string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(script, "\r\n", "\n")))
	return hex.EncodeToString(sum[:])
}

// Transactional reports whether script can run inside one transaction:
// MariaDB commits implicitly before and after DDL (CREATE, ALTER, DROP,
// RENAME, TRUNCATE ...), so such scripts are run statement by statement.
func Transactional(script string) bool {
	for _, line := range strings.Split(script, "\n") {
		if strings.TrimSpace(line) == NoTransactionDirective {
			return false
		}
	}
	for _, stmt := range SplitStatements(script) {
		if CausesImplicitCommit(stmt) {
			return false
		}
	}
	return true
}
