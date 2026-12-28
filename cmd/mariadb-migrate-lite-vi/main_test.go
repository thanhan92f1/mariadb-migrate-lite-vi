package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCLI(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersionAndErrors(t *testing.T) {
	t.Setenv("MIGRATE_DATABASE_URL", "")
	if code, out, _ := runCLI("version"); code != 0 || !strings.HasPrefix(out, "mariadb-migrate-lite-vi ") {
		t.Fatalf("version: %d %q", code, out)
	}
	if code, out, _ := runCLI("-version"); code != 0 || !strings.HasPrefix(out, "mariadb-migrate-lite-vi ") {
		t.Fatalf("-version: %d %q", code, out)
	}
	cases := []struct {
		args []string
		want string
	}{
		{nil, "missing command"},
		{[]string{"fly"}, "lệnh không hợp lệ"},
		{[]string{"-lang", "en", "fly"}, "unknown command"},
		{[]string{"-lang", "fr", "up"}, "vi or en"},
		{[]string{"-dir", "../../examples/migrations", "up"}, "MIGRATE_DATABASE_URL"},
		{[]string{"-dir", "../../examples/migrations", "-database", "postgres://x@y/z", "up"}, "unsupported scheme"},
		{[]string{"-dir", "no-such-dir", "status"}, "no-such-dir"},
		{[]string{"status", "extra"}, "thừa tham số"},
		{[]string{"-target", "abc", "up"}, "version number"},
	}
	for _, c := range cases {
		code, _, stderr := runCLI(c.args...)
		if code != 2 || !strings.Contains(stderr, c.want) {
			t.Errorf("%q: exit %d, stderr %q", c.args, code, stderr)
		}
	}
}

func TestCreate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "migrations")
	if code, out, stderr := runCLI("-dir", dir, "create", "add_orders"); code != 0 || !strings.Contains(out, "0001_add_orders.up.sql") {
		t.Fatalf("create: %d %q %q", code, out, stderr)
	}
	if code, out, _ := runCLI("create", "-dir", dir, "add_status"); code != 0 || !strings.Contains(out, "0002_add_status.down.sql") {
		t.Fatalf("second create: %d %q", code, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 4 {
		t.Fatalf("%v %v", entries, err)
	}
	if code, _, _ := runCLI("-dir", dir, "create", "bad name"); code != 2 {
		t.Fatal("invalid name accepted")
	}
}
