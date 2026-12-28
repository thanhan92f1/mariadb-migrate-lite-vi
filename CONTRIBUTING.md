# Contributing

Thanks for your interest in improving mariadb-migrate-lite-vi!

* Open an issue first for larger changes.
* Every behaviour change needs a test. Behaviour that depends on the server
  (locks, transactions, DDL) belongs in `integration_test.go`, which CI runs
  against MariaDB 10.11, 11.4 and 11.8.
* Run `gofmt -l .`, `go vet ./...` and `go test ./...` (optionally with
  `MARIADB_TEST_DSN`) before opening a pull request.
* Keep Vietnamese and English texts in sync (`README*.md`, CLI messages).
* Update `CHANGELOG.md` under `[Unreleased]` for user-visible changes.
