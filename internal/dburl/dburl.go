// Package dburl converts mariadb:// URLs into Go MySQL driver DSNs.
package dburl

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// DSN converts mariadb://user[:password]@host[:port]/database[?tls=...] into
// a driver DSN. Without a password in the URL, MARIADB_PASSWORD is used.
func DSN(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("invalid database URL")
	}
	if u.Scheme != "mariadb" && u.Scheme != "mysql" {
		return "", fmt.Errorf("unsupported scheme %q (use mariadb://)", u.Scheme)
	}
	cfg := mysql.NewConfig()
	cfg.User = u.User.Username()
	if password, ok := u.User.Password(); ok {
		cfg.Passwd = password
	} else {
		cfg.Passwd = os.Getenv("MARIADB_PASSWORD")
	}
	port := u.Port()
	if port == "" {
		port = "3306"
	}
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(u.Hostname(), port)
	cfg.DBName = strings.TrimPrefix(u.Path, "/")
	if cfg.DBName == "" {
		return "", errors.New("the URL must name a database: mariadb://user@host:3306/database")
	}
	if tls := u.Query().Get("tls"); tls != "" {
		cfg.TLSConfig = tls
	}
	return cfg.FormatDSN(), nil
}

// Redact hides the password of a URL for display.
func Redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if _, ok := u.User.Password(); ok {
		u.User = url.UserPassword(u.User.Username(), "xxx")
	}
	return u.String()
}
