package dburl

import (
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestDSN(t *testing.T) {
	t.Setenv("MARIADB_PASSWORD", "from-env")
	got, err := DSN("mariadb://app@db.example.test:3307/shop?tls=skip-verify")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mysql.ParseDSN(got)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.User != "app" || cfg.Passwd != "from-env" || cfg.Addr != "db.example.test:3307" ||
		cfg.DBName != "shop" || cfg.TLSConfig != "skip-verify" {
		t.Fatalf("%+v", cfg)
	}
	for _, bad := range []string{"postgres://a@b/c", "mariadb://a@b", "::"} {
		if _, err := DSN(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestRedact(t *testing.T) {
	if got := Redact("mariadb://app:pw@db/shop"); got != "mariadb://app:xxx@db/shop" {
		t.Fatal(got)
	}
	if got := Redact("mariadb://app@db/shop"); got != "mariadb://app@db/shop" {
		t.Fatal(got)
	}
}
