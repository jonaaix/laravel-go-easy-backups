package easybackups_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schedule"

	easybackups "github.com/jonaaix/laravel-go-easy-backups"
)

const (
	testUser     = "backup_user"
	testPassword = `p"4s\s w'o#r%d`
)

type engine struct {
	name     string
	driver   db.Driver
	variable string
	database func(t *testing.T, server string) string
}

var (
	mariadb    = engine{"mariadb", mysql.Driver, "EASY_BACKUPS_TEST_MARIADB_URL", createMySQLDatabase}
	mysqlEight = engine{"mysql", mysql.Driver, "EASY_BACKUPS_TEST_MYSQL_URL", createMySQLDatabase}
	pgsql      = engine{"pgsql", postgres.Driver, "EASY_BACKUPS_TEST_POSTGRES_URL", createPostgresDatabase}
	sqlite3    = engine{"sqlite", sqlite.Driver, "", createSQLiteDatabase}
)

type testApp struct {
	*laraveltest.Client
	log *strings.Builder
}

func newApp(t *testing.T, listeners ...laravel.Listener) testApp {
	t.Helper()

	return newAppWith(t, mariadb.createDatabase(t), listeners...)
}

func newAppWith(t *testing.T, databaseURL string, listeners ...laravel.Listener) testApp {
	t.Helper()

	return newAppIn(t, "production", databaseURL, nil, listeners...)
}

func newAppIn(t *testing.T, environment, databaseURL string, define func(ctx context.Context, s *schedule.Schedule), listeners ...laravel.Listener) testApp {
	t.Helper()
	log := &strings.Builder{}
	options := laravel.Options{
		Drivers:   []db.Driver{mysql.Driver, postgres.Driver, sqlite.Driver},
		Packages:  []laravel.Package{easybackups.New()},
		Listeners: listeners,
		Schedule:  define,
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Disks["backup"] = config.LocalDisk{Root: "storage/backup"}
		},
		LogHandler: func(slog.Handler, *config.Env) (slog.Handler, error) {
			return slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}), nil
		},
	}
	client := laraveltest.New(t, options,
		laraveltest.Env(map[string]string{"APP_ENV": environment, "DATABASE_URL": databaseURL}),
		laraveltest.FakeDisk("local", "backup"),
	)

	return testApp{Client: client, log: log}
}

func (e engine) createDatabase(t *testing.T) string {
	t.Helper()
	server := os.Getenv(e.variable)
	if e.variable != "" && server == "" {
		t.Skip("set " + e.variable + " to the administrator's URL of a throwaway server")
	}

	return e.database(t, server)
}

func createMySQLDatabase(t *testing.T, server string) string {
	t.Helper()
	pool := connect(t, mysql.Driver, server)
	name := newDatabaseName()
	execute(t, pool, "set global log_bin_trust_function_creators = 1")
	execute(t, pool, "create database "+name)
	t.Cleanup(func() { execute(t, pool, "drop database "+name) })
	execute(t, pool, "create user if not exists '"+testUser+"'@'%' identified by '"+strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(testPassword)+"'")
	execute(t, pool, "grant all on "+name+".* to '"+testUser+"'@'%'")

	return databaseURL(t, server, name)
}

func createPostgresDatabase(t *testing.T, server string) string {
	t.Helper()
	pool := connect(t, postgres.Driver, server)
	name := newDatabaseName()
	execute(t, pool, "select pg_advisory_lock(1)")
	execute(t, pool, "do $$ begin if not exists (select from pg_roles where rolname = '"+testUser+"') then create role "+testUser+" login password '"+strings.ReplaceAll(testPassword, "'", "''")+"'; end if; end $$")
	execute(t, pool, "select pg_advisory_unlock(1)")
	execute(t, pool, "create database "+name+" owner "+testUser)
	t.Cleanup(func() { execute(t, pool, "drop database "+name+" with (force)") })

	return databaseURL(t, server, name)
}

func createSQLiteDatabase(t *testing.T, _ string) string {
	return "sqlite:" + filepath.Join(t.TempDir(), "database's.sqlite")
}

func newDatabaseName() string {
	return "easy_backups_test_" + strings.ToLower(rand.Text())
}

func connect(t *testing.T, driver db.Driver, server string) *sql.DB {
	t.Helper()
	pool, _, err := driver.Open(db.Config{URL: server})
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })

	return pool
}

func databaseURL(t *testing.T, server, database string) string {
	t.Helper()
	address, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	address.User = url.UserPassword(testUser, testPassword)
	address.Path = "/" + database

	return address.String()
}

func execute(t *testing.T, pool *sql.DB, statement string) {
	t.Helper()
	if _, err := pool.ExecContext(context.Background(), statement); err != nil {
		t.Fatal(err)
	}
}

func (a testApp) exec(t *testing.T, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := db.Exec(a.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func (a testApp) query(t *testing.T, statement string) []string {
	t.Helper()
	rows, err := db.From(a.Context()).Select[string](a.Context(), statement)
	if err != nil {
		t.Fatalf("%s: %v", statement, err)
	}

	return rows
}

func (a testApp) seed(t *testing.T) {
	t.Helper()
	a.exec(t,
		"create table authors (id int primary key, name varchar(100))",
		"create table books (id int primary key, author_id int not null, title text, cover longblob, foreign key (author_id) references authors (id))",
		"create table `order` (id int primary key)",
		"create view titles as select title from books",
		"insert into authors values (1, 'Zoë 📚'), (2, null)",
		"insert into books values (1, 1, 'It''s a \\\\ \"quoted\"\\ntitle', x'00ff1a0d0a')",
		"insert into `order` values (7)",
	)
}
