> [English](README.md) | **Tiếng Việt**

# mariadb-migrate-lite-vi

[![CI](https://github.com/thanhan92f1/mariadb-migrate-lite-vi/actions/workflows/ci.yml/badge.svg)](https://github.com/thanhan92f1/mariadb-migrate-lite-vi/actions/workflows/ci.yml)

> Dự án cá nhân độc lập. Không phải sản phẩm chính thức của, và không được
> MariaDB Foundation hay MariaDB plc bảo trợ. MariaDB là nhãn hiệu của MariaDB plc / MariaDB Foundation.

Thư viện Go và công cụ dòng lệnh nhỏ gọn để **chạy migration SQL có đánh số
phiên bản trên MariaDB**: file `.up.sql` / `.down.sql` thuần SQL, checksum
SHA-256, bảng lịch sử, khoá `GET_LOCK` để hai lần triển khai không bao giờ cùng
migrate một lúc, chạy thử (dry run), chạy tới phiên bản `-target`, và dùng
transaction ở mọi chỗ MariaDB cho phép. Thông báo bằng tiếng Việt (mặc định)
hoặc tiếng Anh.

## Cài đặt

Bản dựng sẵn cho Linux, macOS, Windows ở
[trang releases](https://github.com/thanhan92f1/mariadb-migrate-lite-vi/releases)
(kiểm tra `SHA256SUMS`). Hoặc với Go 1.23+:

```sh
go install github.com/thanhan92f1/mariadb-migrate-lite-vi/cmd/mariadb-migrate-lite-vi@v0.1.0
```

## Đặt tên file migration

```text
migrations/
  0001_create_customers.up.sql
  0001_create_customers.down.sql     (không bắt buộc, cần cho lệnh `down`)
  0002_seed_customers.up.sql
  20270105093000_add_orders.up.sql   (dùng mốc thời gian cũng được: số nguyên dương bất kỳ)
```

Mỗi file có thể chứa nhiều câu lệnh, chú thích và khối `DELIMITER` cho
procedure/trigger (giống client `mariadb`). Xem ví dụ ở
[`examples/migrations`](examples/migrations).

## Dòng lệnh

```sh
export MIGRATE_DATABASE_URL='mariadb://app@<may-chu-csdl>:3306/shop?tls=true'
export MARIADB_PASSWORD='…'            # hoặc ghi trong URL

mariadb-migrate-lite-vi create add_orders     # tạo cặp NNNN_add_orders.{up,down}.sql kế tiếp
mariadb-migrate-lite-vi -dry-run up           # xem trước sẽ chạy gì, không thay đổi CSDL
mariadb-migrate-lite-vi up                    # chạy mọi migration đang chờ
mariadb-migrate-lite-vi -target 3 up          # chạy tới hết phiên bản 3
mariadb-migrate-lite-vi status                # đã chạy / chờ chạy / file bị sửa / dở dang
mariadb-migrate-lite-vi down                  # hoàn tác migration mới nhất
mariadb-migrate-lite-vi -target 1 down        # hoàn tác mọi thứ sau phiên bản 1
mariadb-migrate-lite-vi validate              # báo lỗi nếu file đã chạy bị sửa (dùng trong CI)
mariadb-migrate-lite-vi repair                # bỏ đánh dấu dở dang sau khi đã sửa tay
```

Cờ: `-dir migrations`, `-table schema_migrations`, `-lock-timeout 30s`,
`-allow-out-of-order`, `-all` (cho `down`), `-lang vi|en`. Mã thoát: 0 thành
công, 1 lỗi khi migrate, 2 dùng sai lệnh.

## Transaction và DDL của MariaDB

MariaDB **tự động commit** trước và sau các câu DDL như `CREATE`, `ALTER`,
`DROP`, `RENAME`, `TRUNCATE` TABLE (xem
[danh sách câu lệnh gây commit ngầm](https://mariadb.com/kb/en/sql-statements-that-cause-an-implicit-commit/)).
Bọc chúng trong transaction chỉ tạo cảm giác an toàn giả, vì vậy mỗi file
migration được phân loại:

| File chứa | Cách chạy | Khi lỗi |
| --- | --- | --- |
| chỉ DML (`INSERT`, `UPDATE`, `DELETE`, `SET @x` …) | một transaction, gồm cả dòng ghi lịch sử | hoàn tác toàn bộ, không ghi gì vào lịch sử |
| có câu lệnh gây commit ngầm, hoặc có dòng `-- migrate:no-transaction` | chạy từng câu; dòng lịch sử được ghi trước với trạng thái **dở dang (dirty)** và xoá cờ khi xong | các câu trước câu lỗi vẫn giữ nguyên; migration bị đánh dấu dở dang và mọi lệnh `up`/`down` sau đó đều từ chối chạy cho tới khi bạn sửa tay CSDL rồi chạy `repair` |

Kinh nghiệm: tách DDL và thay đổi dữ liệu ra các file riêng; mỗi file nên chỉ
có một câu DDL để khi lỗi dễ biết trạng thái; với bảng lớn hãy thêm gợi ý
`ALGORITHM=INPLACE, LOCK=NONE`.

## Bảng lịch sử và khoá

```sql
CREATE TABLE schema_migrations (
  version BIGINT NOT NULL PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  checksum CHAR(64) NOT NULL,          -- SHA-256 của file .up.sql (CRLF → LF)
  applied_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  execution_ms BIGINT NOT NULL DEFAULT 0,
  dirty TINYINT(1) NOT NULL DEFAULT 0
);
```

`up`, `down` và `repair` giữ `GET_LOCK('migrate-lite:<băm của csdl+bảng>')` trên
kết nối của mình suốt quá trình chạy; lần chạy thứ hai sẽ chờ tối đa
`-lock-timeout` rồi báo lỗi. Sửa một file `.up.sql` đã chạy sẽ bị báo lệch
checksum; hãy tạo migration mới thay vì sửa file cũ. Migration đang chờ mà cũ
hơn migration mới nhất đã chạy sẽ bị từ chối, trừ khi dùng `-allow-out-of-order`.

## Dùng như thư viện

```go
//go:embed migrations/*.sql
var files embed.FS

func migrateDB(ctx context.Context, db *sql.DB) error {
	sub, _ := fs.Sub(files, "migrations")
	migrations, err := migrate.Load(sub)
	if err != nil {
		return err
	}
	m := &migrate.Migrator{DB: db, Migrations: migrations}
	_, err = m.Up(ctx, 0) // 0 = mới nhất
	return err
}
```

`Migrator` còn có `Down`, `Status`, `Validate`, `Repair`, `History`; kiểm tra
lỗi bằng `errors.Is` (`ErrDirty`, `ErrChecksumMismatch`, `ErrOutOfOrder`,
`ErrLockTimeout`, …). Hàm `Log` nhận một sự kiện cho mỗi bước.

## Phát triển

```sh
go vet ./... && go test ./...
MARIADB_TEST_DSN='root:<mật-khẩu>@tcp(127.0.0.1:3306)/' go test -v ./...   # kiểm thử tích hợp
```

CI chạy kiểm thử tích hợp và CLI trên MariaDB 10.11, 11.4 và 11.8.

## Giấy phép

[MIT](LICENSE)
