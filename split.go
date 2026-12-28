package migrate

import (
	"regexp"
	"strings"
)

var delimiterRe = regexp.MustCompile(`(?i)^[ \t]*DELIMITER[ \t]+(\S+)[ \t]*\r?$`)

// SplitStatements splits a SQL script into statements. It understands
// quoted strings and identifiers, "--", "#" and "/* */" comments, and the
// mariadb client's DELIMITER command (for procedures and triggers).
// Statements that contain only comments are dropped.
func SplitStatements(src string) []string {
	var out []string
	delim := ";"
	codeStart := -1 // first non-comment, non-space byte of the statement
	lineStart := true
	flush := func(end int) {
		if codeStart >= 0 {
			if s := strings.TrimSpace(src[codeStart:end]); s != "" {
				out = append(out, s)
			}
		}
		codeStart = -1
	}
	for i := 0; i < len(src); {
		c := src[i]
		if lineStart && codeStart < 0 {
			end := strings.IndexByte(src[i:], '\n')
			line := src[i:]
			if end >= 0 {
				line = src[i : i+end]
			}
			if m := delimiterRe.FindStringSubmatch(line); m != nil {
				delim = m[1]
				if end < 0 {
					i = len(src)
				} else {
					i += end + 1
				}
				continue
			}
		}
		lineStart = false
		switch {
		case c == '\n':
			lineStart = true
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '#' || (c == '-' && strings.HasPrefix(src[i:], "--") &&
			(i+2 == len(src) || strings.ContainsRune(" \t\r\n", rune(src[i+2])))):
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				i = len(src)
			} else {
				i += end
			}
		case c == '/' && strings.HasPrefix(src[i:], "/*") && !strings.HasPrefix(src[i:], "/*!") && !strings.HasPrefix(src[i:], "/*M!"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				i = len(src)
			} else {
				i += end + 4
			}
		case strings.HasPrefix(src[i:], delim):
			flush(i)
			i += len(delim)
		default:
			if codeStart < 0 {
				codeStart = i
			}
			if c == '\'' || c == '"' || c == '`' {
				i = skipQuoted(src, i)
			} else if c == '/' && strings.HasPrefix(src[i:], "/*") { // executable comment
				end := strings.Index(src[i+2:], "*/")
				if end < 0 {
					i = len(src)
				} else {
					i += end + 4
				}
			} else {
				i++
			}
		}
	}
	flush(len(src))
	return out
}

// skipQuoted returns the index after the quoted string starting at i.
func skipQuoted(src string, i int) int {
	q := src[i]
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			if q != '`' {
				j++
			}
		case q:
			if j+1 < len(src) && src[j+1] == q { // doubled quote
				j++
				continue
			}
			return j + 1
		}
	}
	return len(src)
}

var leadingWords = regexp.MustCompile(`^(?i)([a-z]+)(?:\s+([a-z]+))?(?:\s+([a-z]+))?`)

// implicitCommit lists statements that make MariaDB commit the current
// transaction (https://mariadb.com/kb/en/sql-statements-that-cause-an-implicit-commit/).
var implicitCommit = map[string]bool{
	"alter": true, "create": true, "drop": true, "rename": true, "truncate": true,
	"grant": true, "revoke": true, "lock": true, "unlock": true, "analyze": true,
	"optimize": true, "repair": true, "check": true, "flush": true, "install": true,
	"uninstall": true, "cache": true, "reset": true, "start": true,
	"begin": true, "commit": true, "rollback": true,
}

// CausesImplicitCommit reports whether a statement ends a transaction in
// MariaDB: DDL such as CREATE/ALTER/DROP TABLE cannot be rolled back.
// CREATE/DROP TEMPORARY TABLE does not commit.
func CausesImplicitCommit(stmt string) bool {
	m := leadingWords.FindStringSubmatch(stripLeadingComments(stmt))
	if m == nil {
		return false
	}
	first := strings.ToLower(m[1])
	second := strings.ToLower(m[2])
	if (first == "create" || first == "drop") && second == "temporary" {
		return false
	}
	if first == "set" { // SET autocommit=1 / SET TRANSACTION do commit; plain SET does not
		return second == "autocommit"
	}
	return implicitCommit[first]
}

func stripLeadingComments(s string) string {
	for {
		s = strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(s, "/*") && !strings.HasPrefix(s, "/*!") && !strings.HasPrefix(s, "/*M!"):
			end := strings.Index(s, "*/")
			if end < 0 {
				return ""
			}
			s = s[end+2:]
		case strings.HasPrefix(s, "#"), strings.HasPrefix(s, "-- "):
			end := strings.IndexByte(s, '\n')
			if end < 0 {
				return ""
			}
			s = s[end+1:]
		default:
			return s
		}
	}
}
