package easybackups_test

import (
	"path"
	"slices"
	"strings"
	"testing"
)

var engineSchemas = map[string][]string{
	"mysql": {
		"create table authors (id int primary key, name varchar(100))",
		"create table books (id int primary key, author_id int not null, cover longblob, foreign key (author_id) references authors (id))",
		"create table `order` (id int primary key)",
		"create view names as select name from authors",
		"insert into authors values (1, 'Zoë 📚'), (2, null)",
		"insert into books values (1, 1, x'00ff1a0d0a')",
		"insert into `order` values (7)",
	},
	"pgsql": {
		"create type mood as enum ('good', 'bad')",
		`create table authors (id serial primary key, name varchar(100), mood mood default 'good')`,
		"create table books (id int primary key, author_id int not null references authors (id), cover bytea)",
		`create table "order" (id int primary key)`,
		`create table "Mixed" (id int primary key)`,
		"create view names as select name from authors",
		"insert into authors (name) values ('Zoë 📚'), (null)",
		`insert into books values (1, 1, '\x00ff1a0d0a')`,
		`insert into "order" values (7)`,
		`insert into "Mixed" values (8)`,
	},
	"sqlite": {
		"create table authors (id integer primary key autoincrement, name text)",
		"create table books (id integer primary key, author_id integer not null references authors (id), cover blob)",
		`create table "order" (id integer primary key)`,
		"create table deletions (author_id integer)",
		"create index books_author on books (author_id)",
		"create view names as select name from authors",
		"create trigger author_deleted after delete on authors begin insert into deletions values (old.id); end",
		"insert into authors (name) values ('Zoë 📚'), (null)",
		"insert into books values (1, 1, x'00ff1a0d0a')",
		`insert into "order" values (7)`,
	},
}

var engineSnapshots = map[string][]string{
	"mysql": {
		"select concat(table_name, ' ', table_type) from information_schema.tables where table_schema = database() order by 1",
		"select concat_ws('|', id, coalesce(name, 'NULL')) from authors order by id",
		"select concat_ws('|', id, author_id, hex(cover)) from books",
		"select concat(id) from `order`",
	},
	"pgsql": {
		"select table_name || ' ' || table_type from information_schema.tables where table_schema = 'public' order by 1",
		"select concat_ws('|', id, coalesce(name, 'NULL'), mood) from authors order by id",
		"select concat_ws('|', id, author_id, encode(cover, 'hex')) from books",
		`select id::text from "order"`,
		"select coalesce(name, 'NULL') from names order by 1",
	},
	"sqlite": {
		"select type || ' ' || name from sqlite_master order by 1",
		"select id || '|' || coalesce(name, 'NULL') from authors order by id",
		"select id || '|' || author_id || '|' || hex(cover) from books",
		`select cast(id as text) from "order"`,
	},
}

func TestRestoresEveryKindOfDatabase(t *testing.T) {
	t.Parallel()
	for _, engine := range []engine{mysqlEight, pgsql, sqlite3} {
		t.Run(engine.name, func(t *testing.T) {
			t.Parallel()
			app := newAppWith(t, engine.createDatabase(t))
			app.exec(t, engineSchemas[engine.name]...)
			before := app.state(t, engine)
			app.Command("easy-backups:db:create --compress").AssertSuccessful()
			if files := app.files(t, "backup", "production/db-backups/"+engine.name); len(files) != 1 || !strings.HasPrefix(files[0], "db-dump_"+engine.name+"_") {
				t.Fatalf("unexpected files: %v", files)
			}
			app.exec(t, "delete from books", "delete from authors", "create table later (id int)", "create view later_view as select * from later")

			app.Command("easy-backups:db:restore --force").AssertSuccessful()

			if after := app.state(t, engine); !slices.Equal(before, after) {
				t.Fatalf("before %q\nafter  %q", before, after)
			}
			requireNoCredentials(t, "log", app.log.String())
		})
	}
}

func TestLeavesOutTablesOfEveryKindOfDatabase(t *testing.T) {
	t.Parallel()
	for _, engine := range []engine{mysqlEight, pgsql, sqlite3} {
		t.Run(engine.name, func(t *testing.T) {
			t.Parallel()
			app := newAppWith(t, engine.createDatabase(t))
			app.exec(t, engineSchemas[engine.name]...)
			app.exec(t, "delete from books")

			app.Command("easy-backups:db:create --exclude-tables=order --exclude-table-data=authors").AssertSuccessful()
			app.Command("easy-backups:db:restore --force").AssertSuccessful()

			tables := strings.Join(app.query(t, engineSnapshots[engine.name][0]), "\n")
			if strings.Contains(tables, "order") || !strings.Contains(tables, "authors") || !strings.Contains(tables, "names") {
				t.Errorf("unexpected tables: %s", tables)
			}
			if authors := app.query(t, engineSnapshots[engine.name][1]); len(authors) > 0 {
				t.Errorf("unexpected rows: %v", authors)
			}
			if engine.name == sqlite3.name {
				if deletions := app.query(t, "select cast(author_id as text) from deletions"); len(deletions) > 0 {
					t.Errorf("leaving out rows ran triggers: %v", deletions)
				}
			}
		})
	}
}

func TestReportsFailuresOfEveryKindOfDatabase(t *testing.T) {
	t.Parallel()
	for _, engine := range []engine{mysqlEight, pgsql, sqlite3} {
		t.Run(engine.name, func(t *testing.T) {
			t.Parallel()
			address := engine.createDatabase(t)
			app := newAppWith(t, address)
			directory := path.Join("production/db-backups", engine.name)
			if err := app.Disk("backup").Put(app.Context(), path.Join(directory, "broken.sql"), []byte("create table a (id int);\nselect * from missing;\ncreate table b (id int);\n")); err != nil {
				t.Fatal(err)
			}
			failedImport := app.Command("easy-backups:db:restore --force").AssertFailed().AssertErrorOutputContains("missing")

			broken := newAppWith(t, strings.NewReplacer("easy_backups_test_", "easy_backups_missing_", "database's", "missing").Replace(address))
			failedDump := broken.Command("easy-backups:db:create --local").AssertFailed()

			requireNoCredentials(t, "output", failedImport.Stderr+failedDump.Stderr+app.log.String()+broken.log.String())
		})
	}
}

func TestToleratesUnknownRolesInPostgresBackups(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, pgsql.createDatabase(t))
	dump := "SET transaction_timeout = 0;\ncreate table books (id int);\nalter table books owner to somebody_else;\ngrant select on books to somebody_else;\ninsert into books values (1);\n"
	if err := app.Disk("backup").Put(app.Context(), "production/db-backups/pgsql/old.sql", []byte(dump)); err != nil {
		t.Fatal(err)
	}

	app.Command("easy-backups:db:restore --force").AssertSuccessful()

	if books := app.query(t, "select id::text from books"); len(books) != 1 {
		t.Fatalf("unexpected rows: %v", books)
	}
}

func (a testApp) state(t *testing.T, engine engine) []string {
	t.Helper()
	var rows []string
	for _, query := range engineSnapshots[engine.name] {
		rows = append(rows, a.query(t, query)...)
	}

	return rows
}
