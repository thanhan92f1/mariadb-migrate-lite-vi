package migrate

import (
	"reflect"
	"testing"
	"testing/fstest"
)

func TestSplitStatements(t *testing.T) {
	src := `-- comment only;
CREATE TABLE a (s VARCHAR(10) DEFAULT ';', t VARCHAR(10) DEFAULT 'it''s; \' x'); # trailing; comment
/* block; comment */ INSERT INTO a VALUES ("x;y", '--');;
INSERT INTO ` + "`we;ird`" + ` VALUES (1)
;
DELIMITER $$
CREATE PROCEDURE p()
BEGIN
  SELECT 1;
  SELECT 2;
END$$
DELIMITER ;
/*!50001 SELECT 3 */;
SELECT 4`
	want := []string{
		`CREATE TABLE a (s VARCHAR(10) DEFAULT ';', t VARCHAR(10) DEFAULT 'it''s; \' x')`,
		`INSERT INTO a VALUES ("x;y", '--')`,
		"INSERT INTO `we;ird` VALUES (1)",
		"CREATE PROCEDURE p()\nBEGIN\n  SELECT 1;\n  SELECT 2;\nEND",
		"/*!50001 SELECT 3 */",
		"SELECT 4",
	}
	if got := SplitStatements(src); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestCausesImplicitCommit(t *testing.T) {
	cases := []struct {
		stmt string
		want bool
	}{
		{"CREATE TABLE t (id INT)", true},
		{"  -- note\nALTER TABLE t ADD c INT", true},
		{"drop index i on t", true},
		{"RENAME TABLE a TO b", true},
		{"TRUNCATE t", true},
		{"CREATE TEMPORARY TABLE x (id INT)", false},
		{"DROP TEMPORARY TABLE x", false},
		{"INSERT INTO t VALUES (1)", false},
		{"UPDATE t SET c = 1", false},
		{"/* hint */ DELETE FROM t", false},
		{"SET @x = 1", false},
		{"SET autocommit = 1", true},
		{"WITH x AS (SELECT 1) SELECT * FROM x", false},
	}
	for _, c := range cases {
		if got := CausesImplicitCommit(c.stmt); got != c.want {
			t.Errorf("%q: got %v", c.stmt, got)
		}
	}
}

func TestTransactional(t *testing.T) {
	if !Transactional("INSERT INTO t VALUES (1);\nUPDATE t SET c = 2;") {
		t.Error("DML should be transactional")
	}
	if Transactional("INSERT INTO t VALUES (1);\nALTER TABLE t ADD d INT;") {
		t.Error("DDL is not transactional")
	}
	if Transactional(NoTransactionDirective + "\nUPDATE big SET c = 2;") {
		t.Error("directive forces no transaction")
	}
}

func TestLoad(t *testing.T) {
	fsys := fstest.MapFS{}
	fsys["0002_add_status.up.sql"] = &fstest.MapFile{Data: []byte("ALTER TABLE t ADD status INT;\r\n")}
	fsys["0001_create_t.up.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE t (id INT);\n")}
	fsys["0001_create_t.down.sql"] = &fstest.MapFile{Data: []byte("DROP TABLE t;\n")}
	fsys["README.md"] = &fstest.MapFile{Data: []byte("notes")}
	fsys["20261229120000_seed.up.sql"] = &fstest.MapFile{Data: []byte("INSERT INTO t VALUES (1);")}
	got, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Version != 1 || got[1].Version != 2 || got[2].Version != 20261229120000 {
		t.Fatalf("%+v", got)
	}
	if !got[0].HasDown || got[1].HasDown || got[0].Name != "create_t" {
		t.Fatalf("%+v", got[:2])
	}
	if got[1].Checksum != Checksum("ALTER TABLE t ADD status INT;\n") {
		t.Fatal("CRLF must not change the checksum")
	}
}

func TestLoadErrors(t *testing.T) {
	one := func(name string) fstest.MapFS {
		return fstest.MapFS{name: {Data: []byte("x")}}
	}
	conflict := fstest.MapFS{}
	conflict["1_a.up.sql"] = &fstest.MapFile{Data: []byte("x")}
	conflict["1_b.up.sql"] = &fstest.MapFile{Data: []byte("x")}
	cases := []struct {
		name string
		fsys fstest.MapFS
	}{
		{"bad name", one("create_t.up.sql")},
		{"name conflict", conflict},
		{"down only", one("1_a.down.sql")},
		{"zero version", one("0_a.up.sql")},
	}
	for _, c := range cases {
		if _, err := Load(c.fsys); err == nil {
			t.Errorf("%s: expected an error", c.name)
		}
	}
}
