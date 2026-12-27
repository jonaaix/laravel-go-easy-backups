package easybackups_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/laraveltest"

	easybackups "github.com/jonaaix/laravel-go-easy-backups"
)

const (
	testUser     = "backup_user"
	testPassword = `p"4s\s w'o#r%d`
)

type testApp struct {
	*laraveltest.Client
	databaseURL string
	log         *strings.Builder
}

func newApp(t *testing.T, listeners ...laravel.Listener) testApp {
	t.Helper()

	return newAppWith(t, createDatabase(t), listeners...)
}

func newAppWith(t *testing.T, databaseURL string, listeners ...laravel.Listener) testApp {
	t.Helper()
	log := &strings.Builder{}
	options := laravel.Options{
		Drivers:   []db.Driver{mysql.Driver},
		Packages:  []laravel.Package{easybackups.New()},
		Listeners: listeners,
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Disks["backup"] = config.LocalDisk{Root: "storage/backup"}
		},
		LogHandler: func(slog.Handler, *config.Env) (slog.Handler, error) {
			return slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}), nil
		},
	}
	client := laraveltest.New(t, options,
		laraveltest.Env(map[string]string{"APP_ENV": "production", "DATABASE_URL": databaseURL}),
		laraveltest.FakeDisk("local", "backup"),
	)

	return testApp{Client: client, databaseURL: databaseURL, log: log}
}

func createDatabase(t *testing.T) string {
	t.Helper()
	server := os.Getenv("EASY_BACKUPS_TEST_MARIADB_URL")
	if server == "" {
		t.Skip("set EASY_BACKUPS_TEST_MARIADB_URL to the root URL of a throwaway MariaDB server")
	}
	address, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}

	pool, _, err := mysql.Driver.Open(db.Config{URL: server})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	name := "easy_backups_test_" + strings.ToLower(rand.Text())
	execute(t, pool, "create database "+name)
	t.Cleanup(func() { execute(t, pool, "drop database "+name) })
	execute(t, pool, "create user if not exists '"+testUser+"'@'%' identified by '"+strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(testPassword)+"'")
	execute(t, pool, "grant all on "+name+".* to '"+testUser+"'@'%'")

	address.User = url.UserPassword(testUser, testPassword)
	address.Path = "/" + name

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
