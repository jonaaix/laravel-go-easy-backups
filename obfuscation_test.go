package easybackups_test

import (
	"slices"
	"strings"
	"testing"

	"go.laravel.com/factory"

	easybackups "github.com/jonaaix/laravel-go-easy-backups"
)

var obfuscationSchemas = map[string][]string{
	"mysql": {
		`create table people (
			id int primary key auto_increment, parent_id int, name varchar(100), email varchar(100), note text character set latin1,
			price decimal(8,2), ratio double, photo longblob, flags bit(3), data json, seen timestamp(6) null, born date,
			shout varchar(100) generated always as (upper(name)) stored,
			foreign key (parent_id) references people (id))`,
		"create table deletions (name varchar(100))",
		"create table visits (id int primary key, person_id int not null, foreign key (person_id) references people (id))",
		"create view names as select name from people",
		"create trigger person_added before insert on people for each row set new.note = concat('triggered ', new.note)",
		"insert into people (id, parent_id, name, email, note, price, ratio, photo, flags, data, seen, born) values (2, null, 'Zoë 📚', 'zoe@secret.test', 'It''s \\\\ \"é\"\\n', 1.50, 1.1e100, x'00ff1a0d0a27', b'101', '{\"a\": \"\\\\\"b\"}', '2026-03-29 02:30:00.123456', '2000-02-29'), (7, null, null, null, null, null, null, '', null, null, null, null)",
		"update people set parent_id = 7 where id = 2",
		"insert into visits values (1, 2)",
	},
	"pgsql": {
		"create type mood as enum ('good', 'bad')",
		`create table people (
			id int generated always as identity primary key, parent_id int references people (id), name varchar(100), email text, note text,
			price numeric(8,2), ratio double precision, photo bytea, tags text[], data jsonb, seen timestamptz, born date, mood mood, active boolean,
			shout text generated always as (upper(name)) stored)`,
		"create table visits (id serial primary key, person_id int not null references people (id)) ",
		"create view names as select name from people",
		"create materialized view emails as select email from people",
		"create function added() returns trigger language plpgsql as $$ begin new.note = 'triggered'; return new; end $$",
		`insert into people (parent_id, name, email, note, price, ratio, photo, tags, data, seen, born, mood, active) values (1, 'Zoë 📚', 'zoe@secret.test', E'It''s \\ "é"\n', 1.50, 0.1::float8 + 0.2::float8, '\x00ff1a0d0a27', '{"a,b",null}', '{"a": "\"b"}', '2026-03-29 02:30:00.123456+00', '2000-02-29', 'bad', false), (null, null, null, null, null, null, '', null, null, null, null, null, null)`,
		"insert into visits (person_id) values (1)",
		"create trigger person_added before insert on people for each row execute function added()",
		"refresh materialized view emails",
		`create table "Logs" (day int, email text) partition by range (day)`,
		`create table logs_1 partition of "Logs" for values from (0) to (10)`,
		`insert into "Logs" values (1, 'zoe@secret.test')`,
	},
	"sqlite": {
		`create table people (
			id integer primary key autoincrement, parent_id integer references people (id), name text, email text, note text,
			price numeric, ratio real, photo blob, shout text generated always as (upper(name)) stored)`,
		"create table deletions (name text)",
		"create table visits (id integer primary key, person_id integer not null references people (id))",
		"create view names as select name from people",
		"create trigger person_deleted after delete on people begin insert into deletions values (old.name); end",
		"create trigger person_added after insert on people begin insert into deletions values (new.name); end",
		"pragma foreign_keys = off",
		"insert into people (id, parent_id, name, email, note, price, ratio, photo) values (2, 7, 'Zoë 📚', 'zoe@secret.test', 'It''s \\ \"é\"\n', 1.50, 1.1e100, x'00ff1a0d0a27'), (7, null, null, null, null, null, null, x'')",
		"delete from deletions",
		"insert into visits values (1, 2)",
	},
}

var obfuscationSnapshots = map[string][]string{
	"mysql": {
		"select concat_ws('|', id, ifnull(parent_id, 'NULL'), ifnull(name, 'NULL'), ifnull(convert(note using utf8mb4), 'NULL'), ifnull(price, 'NULL'), ifnull(ratio, 'NULL'), hex(photo), ifnull(hex(flags), 'NULL'), ifnull(json_extract(data, '$.a'), 'NULL'), ifnull(unix_timestamp(seen), 'NULL'), ifnull(born, 'NULL'), ifnull(shout, 'NULL')) from people order by id",
		"select name from deletions",
		"select concat_ws('|', id, person_id) from visits",
		"select ifnull(name, 'NULL') from names order by 1",
		"select trigger_name from information_schema.triggers where trigger_schema = database()",
	},
	"pgsql": {
		"select concat_ws('|', id, coalesce(parent_id::text, 'NULL'), coalesce(name, 'NULL'), coalesce(note, 'NULL'), price, ratio, encode(photo, 'hex'), tags, data, extract(epoch from seen), born, mood, active, shout) from people order by id",
		"select concat_ws('|', id, person_id) from visits",
		"select coalesce(name, 'NULL') from names order by 1",
		"select tgname::text from pg_trigger where not tgisinternal",
		"select conname::text from pg_constraint where contype in ('p', 'f') order by 1",
		"select last_value::text from people_id_seq",
		`select day::text from "Logs"`,
	},
	"sqlite": {
		"select concat_ws('|', id, coalesce(parent_id, 'NULL'), coalesce(name, 'NULL'), coalesce(note, 'NULL'), typeof(price), price, ratio, typeof(photo), hex(photo), shout) from people order by id",
		"select name from deletions",
		"select id || '|' || person_id from visits",
		"select coalesce(name, 'NULL') from names order by 1",
		"select type || name from sqlite_master order by 1",
		"select name || seq from sqlite_sequence",
	},
}

func (a testApp) obfuscationState(t *testing.T, engine engine) []string {
	t.Helper()
	var rows []string
	for _, query := range obfuscationSnapshots[engine.schema()] {
		rows = append(rows, a.query(t, query)...)
	}

	return rows
}

func (e engine) schema() string {
	if e.name == mariadb.name {
		return mysqlEight.name
	}

	return e.name
}

func TestObfuscatesColumns(t *testing.T) {
	t.Parallel()
	for _, engine := range []engine{mariadb, mysqlEight, pgsql, sqlite3} {
		t.Run(engine.name, func(t *testing.T) {
			t.Parallel()
			app := newAppWith(t, engine.createDatabase(t))
			app.exec(t, obfuscationSchemas[engine.schema()]...)
			before := app.obfuscationState(t, engine)
			var rows []easybackups.Row
			backup := easybackups.Database("").Obfuscate("people.email", func(faker *factory.Faker, row easybackups.Row) any {
				rows = append(rows, row)

				return `o'b\r"` + faker.FirstName() + "\n@example.test"
			})
			if engine.name == pgsql.name {
				backup.Obfuscate("Logs.email", func(*factory.Faker, easybackups.Row) any { return nil })
			}

			result, err := backup.Run(app.Context())
			if err != nil {
				t.Fatal(err)
			}

			dump := app.contents(t, "backup", result.Paths[0])
			if strings.Contains(dump, "zoe@secret.test") {
				t.Error("the dump contains the original value")
			}
			if len(rows) != 1 || rows[0]["id"] == "" || rows[0]["name"] != "Zoë 📚" || rows[0]["email"] != "zoe@secret.test" {
				t.Errorf("unexpected rows: %q", rows)
			}
			restores := []*easybackups.Restore{easybackups.RestoreDatabase("")}
			if engine.name != sqlite3.name {
				restores = append(restores, easybackups.RestoreDatabase("").DisableWipe())
			}
			for _, restore := range restores {
				if err := restore.Latest().Run(app.Context()); err != nil {
					t.Fatal(err)
				}
				if after := app.obfuscationState(t, engine); !slices.Equal(before, after) {
					t.Errorf("before %q\nafter  %q", before, after)
				}
				emails := app.query(t, "select email from people where email is not null")
				if len(emails) != 1 || !strings.HasPrefix(emails[0], `o'b\r"`) || !strings.HasSuffix(emails[0], "\n@example.test") {
					t.Errorf("unexpected emails: %q", emails)
				}
			}
			requireNoCredentials(t, "log", app.log.String())
		})
	}
}

func TestObfuscatesManyRows(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, sqlite3.createDatabase(t))
	app.exec(t, "create table people (id integer primary key, email text)",
		"insert into people with recursive n (i) as (select 1 union all select i + 1 from n where i < 2500) select i, 'zoe@secret.test' from n")

	if _, err := easybackups.Database("").Obfuscate("people.email", func(_ *factory.Faker, row easybackups.Row) any { return "user" + row["id"] }).Run(app.Context()); err != nil {
		t.Fatal(err)
	}
	if err := easybackups.RestoreDatabase("").Latest().Run(app.Context()); err != nil {
		t.Fatal(err)
	}

	if wrong := app.query(t, "select count(*) || '' from people where email = 'user' || id"); wrong[0] != "2500" {
		t.Errorf("only %s rows are right", wrong[0])
	}
}

func TestRejectsObfuscationThatCannotWork(t *testing.T) {
	t.Parallel()
	replace := func(*factory.Faker, easybackups.Row) any { return "x" }
	for _, engine := range []engine{mariadb, mysqlEight, pgsql, sqlite3} {
		t.Run(engine.name, func(t *testing.T) {
			t.Parallel()
			app := newAppWith(t, engine.createDatabase(t))
			app.exec(t, "create table people (id int primary key, name varchar(100), shout varchar(100) generated always as (upper(name)) stored)")
			database := func(column string) *easybackups.Backup {
				return easybackups.Database("").Obfuscate(column, replace)
			}
			for message, backup := range map[string]*easybackups.Backup{
				`the table "missing" can't be obfuscated because it doesn't exist`:     database("missing.email"),
				`because the table "people" doesn't have it`:                           database("people.email"),
				`because the database computes it`:                                     database("people.shout"),
				`name the column as table.column`:                                      database("email"),
				`without a function`:                                                   easybackups.Database("").Obfuscate("people.name", nil),
				`the table "people" can't be obfuscated and left out at the same time`: database("people.name").ExcludeTableData("people"),
				`only a database backup can be obfuscated`:                             easybackups.Files().IncludeFiles(".env").Obfuscate("people.name", replace),
			} {
				if _, err := backup.Run(app.Context()); err == nil || !strings.Contains(err.Error(), message) {
					t.Errorf("expected %q, got %v", message, err)
				}
			}
			if err := database("people.name").Queue(app.Context()); err == nil {
				t.Error("a function can't be queued")
			}
			if files := app.files(t, "backup", ""); len(files) > 0 {
				t.Errorf("unexpected files: %v", files)
			}
		})
	}
}
