# Security policy

## Supported versions

Only the latest released version receives fixes.

## Reporting a vulnerability

Please do **not** open a public issue for security problems. Report them
privately through GitHub's
[private vulnerability reporting](https://github.com/thanhan92f1/mariadb-migrate-lite-vi/security/advisories/new)
("Security" tab, "Report a vulnerability"). You can expect an initial answer
within a week.

Examples of security issues: a password printed in output or logs, the
advisory lock or checksum check being bypassable, or a crafted migration
file that is split into different statements than the mariadb client would
run.
