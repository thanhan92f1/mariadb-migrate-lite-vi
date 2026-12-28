# Changelog

All notable changes to this project are documented in this file.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)
and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-29

### Added

- Go library (`migrate.Load`, `migrate.Migrator`) and CLI with `up`, `down`,
  `status`, `validate`, `repair`, `create`, `version` (also `-version`).
- Versioned `.up.sql` / `.down.sql` files with SHA-256 checksums, history table,
  `GET_LOCK` advisory lock, dry run, `-target`, out-of-order protection.
- Transactions for DML-only migrations; statement-by-statement execution with a
  dirty flag for DDL, which MariaDB commits implicitly.
- SQL splitter aware of quotes, comments and `DELIMITER`.
- Vietnamese and English messages.
- Release binaries for Linux, macOS and Windows (amd64, arm64) with SHA256SUMS.

[Unreleased]: https://github.com/thanhan92f1/mariadb-migrate-lite-vi/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/thanhan92f1/mariadb-migrate-lite-vi/releases/tag/v0.1.0
