package easybackups_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"

	easybackups "github.com/jonaaix/laravel-go-easy-backups"
)

const localDirectory = "easy-backups/database"

func TestStoresABackupOnlyLocally(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	app.seed(t)

	app.Command("easy-backups:db:create --local --compress --name=BeforeMove").AssertSuccessful().
		AssertOutputContains("Disk: local")

	files := app.files(t, "local", localDirectory)
	if len(files) != 1 || !regexp.MustCompile(`^db-dump_mariadb_\d{4}-\d\d-\d\d_\d\d-\d\d-\d\d_before-move\.sql\.tar\.(gz|zst)$`).MatchString(files[0]) {
		t.Fatalf("unexpected local backups: %v", files)
	}
	if remote := app.files(t, "backup", ""); len(remote) > 0 {
		t.Fatalf("unexpected remote backups: %v", remote)
	}
	if left := app.files(t, "local", "easy-backups/tmp"); len(left) > 0 {
		t.Fatalf("temporary files are left: %v", left)
	}
}

func TestUploadsABackupAndDeletesTheLocalCopy(t *testing.T) {
	t.Parallel()
	var succeeded []easybackups.BackupSucceeded
	app := newApp(t, laravel.Listen(func(_ context.Context, e easybackups.BackupSucceeded) error {
		succeeded = append(succeeded, e)

		return nil
	}))
	app.seed(t)

	app.Command("easy-backups:db:create").AssertSuccessful()

	files := app.files(t, "backup", "production/db-backups/mariadb")
	if len(files) != 1 || !strings.HasSuffix(files[0], ".sql") {
		t.Fatalf("unexpected remote backups: %v", files)
	}
	if local := app.files(t, "local", localDirectory); len(local) > 0 {
		t.Fatalf("the local copy is left: %v", local)
	}
	if len(succeeded) != 1 || succeeded[0].Disk != "backup" || succeeded[0].Path != "production/db-backups/mariadb/"+files[0] || succeeded[0].Size == 0 {
		t.Fatalf("unexpected events: %+v", succeeded)
	}
}

func TestKeepsTheLocalCopyOnRequest(t *testing.T) {
	t.Parallel()
	app := newApp(t)

	app.Command("easy-backups:db:create --keep-local").AssertSuccessful()

	if local, remote := app.files(t, "local", localDirectory), app.files(t, "backup", "production/db-backups/mariadb"); !slices.Equal(local, remote) || len(local) != 1 {
		t.Fatalf("local %v, remote %v", local, remote)
	}
}

func TestLeavesOutTablesAndRows(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	app.seed(t)

	app.Command("easy-backups:db:create --local --exclude-tables=order --exclude-table-data=books,order").AssertSuccessful()

	dump := app.contents(t, "local", path.Join(localDirectory, app.files(t, "local", localDirectory)[0]))
	if strings.Contains(dump, "`order`") {
		t.Error("the excluded table is in the dump")
	}
	if !strings.Contains(dump, "CREATE TABLE `books`") || strings.Contains(dump, "INSERT INTO `books`") {
		t.Error("the books table should be dumped without its rows")
	}
	if !strings.Contains(dump, "INSERT INTO `authors`") {
		t.Error("the authors are missing")
	}
}

func TestDeletesExpiredBackupsButNothingElse(t *testing.T) {
	t.Parallel()
	var cleaned []easybackups.CleanupSucceeded
	app := newApp(t, laravel.Listen(func(_ context.Context, e easybackups.CleanupSucceeded) error {
		cleaned = append(cleaned, e)

		return nil
	}))
	for name, days := range map[string]int{"old.sql": 15, "older.sql.tar.gz": 30, "recent.sql": 13, "notes.txt": 99, "nested/old.sql": 99} {
		app.age(t, "local", path.Join(localDirectory, name), days)
	}

	app.Command("easy-backups:db:create --local --max-local-days=14").AssertSuccessful()

	files := app.files(t, "local", localDirectory)
	if len(files) != 3 || !slices.Contains(files, "recent.sql") || !slices.Contains(files, "notes.txt") {
		t.Fatalf("unexpected files: %v", files)
	}
	app.Disk("local").AssertExists(path.Join(localDirectory, "nested/old.sql"))
	if len(cleaned) != 1 || cleaned[0].Deleted != 2 || cleaned[0].Disk != "local" {
		t.Fatalf("unexpected events: %+v", cleaned)
	}
}

func TestKeepsTheNewestRemoteBackups(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	directory := "production/db-backups/mariadb"
	for name, days := range map[string]int{"a.sql": 1, "b.sql": 2, "c.sql": 3} {
		app.age(t, "backup", path.Join(directory, name), days)
	}

	app.Command("easy-backups:db:create --max-remote-backups=2").AssertSuccessful()

	if files := app.files(t, "backup", directory); len(files) != 2 || files[0] != "a.sql" {
		t.Fatalf("unexpected files: %v", files)
	}
}

func TestReportsAFailedBackupWithoutCredentials(t *testing.T) {
	t.Parallel()
	var failed []easybackups.BackupFailed
	listener := laravel.Listen(func(_ context.Context, e easybackups.BackupFailed) error {
		failed = append(failed, e)

		return nil
	})
	address := mariadb.createDatabase(t)
	app := newAppWith(t, strings.Replace(address, "/easy_backups_test_", "/easy_backups_missing_", 1), listener)
	app.age(t, "local", path.Join(localDirectory, "old.sql"), 99)

	result := app.Command("easy-backups:db:create --local --max-local-days=1").AssertFailed()

	if len(failed) != 1 || failed[0].Err == nil || !failed[0].Backup.OnlyLocal {
		t.Fatalf("unexpected events: %+v", failed)
	}
	if files := app.files(t, "local", localDirectory); !slices.Equal(files, []string{"old.sql"}) {
		t.Fatalf("a failed backup must not touch other backups: %v", files)
	}
	for place, text := range map[string]string{"output": result.Stdout + result.Stderr, "event": failed[0].Err.Error(), "log": app.log.String()} {
		requireNoCredentials(t, place, text)
	}
	if !strings.Contains(failed[0].Err.Error(), "mariadb-dump failed") {
		t.Errorf("the error doesn't name its cause: %v", failed[0].Err)
	}
}

func TestReportsAnUnknownDisk(t *testing.T) {
	t.Parallel()
	failures := 0
	app := newApp(t, laravel.Listen(func(context.Context, easybackups.BackupFailed) error {
		failures++

		return nil
	}))

	app.Command("easy-backups:db:create --to-disk=nowhere").AssertFailed().AssertErrorOutputContains(`the disk "nowhere" isn't configured`)

	if failures != 1 {
		t.Fatalf("expected one event, got %d", failures)
	}
}

func TestReportsAnUnknownDatabase(t *testing.T) {
	t.Parallel()
	app := newApp(t)

	app.Command("easy-backups:db:create --local --of-database=elsewhere").AssertFailed().AssertErrorOutputContains(`"elsewhere" isn't configured`)
	app.Command("easy-backups:db:create --local --of-database=mariadb").AssertSuccessful()
}

func TestHidesCredentialsFromTheProcessList(t *testing.T) {
	for _, test := range []struct {
		engine   engine
		programs []string
	}{
		{mariadb, []string{"mariadb-dump", "mariadb"}},
		{mysqlEight, []string{"mysqldump", "mysql"}},
		{pgsql, []string{"pg_dump", "psql"}},
	} {
		t.Run(test.engine.name, func(t *testing.T) {
			address := test.engine.createDatabase(t)
			record := filepath.Join(t.TempDir(), "calls")
			recordCalls(t, record, append(test.programs, "sh")...)
			app := newAppWith(t, address)

			app.Command("easy-backups:db:create").AssertSuccessful()
			app.Command("easy-backups:db:restore --force").AssertSuccessful()

			recorded, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			calls := string(recorded)
			for _, program := range test.programs {
				if !strings.Contains(calls, program+" --") {
					t.Fatalf("%s wasn't recorded: %s", program, calls)
				}
			}
			requireNoCredentials(t, "process list", calls)
			requireNoCredentials(t, "log", app.log.String())
			for _, file := range regexp.MustCompile(`(?:--defaults-extra-file|PGSERVICEFILE)=(\S+)`).FindAllStringSubmatch(calls, -1) {
				if _, err := os.Stat(file[1]); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the credentials file %s is left", file[1])
				}
			}
		})
	}
}

func recordCalls(t *testing.T, record string, programs ...string) {
	t.Helper()
	directory := t.TempDir()
	for _, program := range programs {
		original, err := exec.LookPath(program)
		if err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\n{ echo \"" + program + " $*\"; env; } >> '" + record + "'\nexec '" + original + "' \"$@\"\n"
		if err := os.WriteFile(filepath.Join(directory, program), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func requireNoCredentials(t *testing.T, place, text string) {
	t.Helper()
	for _, secret := range []string{testUser, testPassword, `4s\s`, "r%d", "%23r%25d"} {
		if strings.Contains(text, secret) {
			t.Errorf("the %s holds credentials (%s):\n%s", place, secret, text)
		}
	}
}

func (a testApp) files(t *testing.T, disk, directory string) []string {
	t.Helper()
	var names []string
	for file, err := range a.Disk(disk).Files(a.Context(), directory) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, path.Base(file))
	}
	slices.Sort(names)

	return names
}

func (a testApp) contents(t *testing.T, disk, file string) string {
	t.Helper()
	contents, err := a.Disk(disk).Get(a.Context(), file)
	if err != nil {
		t.Fatal(err)
	}

	return string(contents)
}

func (a testApp) age(t *testing.T, disk, file string, days int) {
	t.Helper()
	if err := a.Disk(disk).Put(a.Context(), file, []byte("backup")); err != nil {
		t.Fatal(err)
	}
	location, err := a.Disk(disk).Path(a.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	modified := time.Now().AddDate(0, 0, -days)
	if err := os.Chtimes(location, modified, modified); err != nil {
		t.Fatal(err)
	}
}
