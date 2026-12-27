package easybackups_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"path"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	easybackups "github.com/jonaaix/laravel-go-easy-backups"
)

const remoteDirectory = "production/db-backups/mariadb"

func TestRestoresWhatWasBackedUp(t *testing.T) {
	t.Parallel()
	for _, options := range []string{"", "--compress"} {
		t.Run("create "+options, func(t *testing.T) {
			t.Parallel()
			var restored []easybackups.RestoreSucceeded
			app := newApp(t, laravel.Listen(func(_ context.Context, e easybackups.RestoreSucceeded) error {
				restored = append(restored, e)

				return nil
			}))
			app.seed(t)
			before := app.snapshot(t)
			app.Command("easy-backups:db:create " + options).AssertSuccessful()
			app.exec(t, "delete from books", "update authors set name = 'changed'", "create table later (id int)", "create view later_view as select * from later")

			app.Command("easy-backups:db:restore --force").AssertSuccessful()

			if after := app.snapshot(t); !slices.Equal(before, after) {
				t.Fatalf("before %v\nafter  %v", before, after)
			}
			if len(restored) != 1 || restored[0].Database != "mariadb" || restored[0].Disk != "backup" {
				t.Fatalf("unexpected events: %+v", restored)
			}
		})
	}
}

func TestAsksBeforeRestoring(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	app.seed(t)
	app.Command("easy-backups:db:create --keep-local").AssertSuccessful()
	app.exec(t, "delete from books")

	app.Command("easy-backups:db:restore --local --latest").AssertSuccessful().AssertErrorOutputContains("Nothing was restored")
	if books := app.query(t, "select title from books"); len(books) != 0 {
		t.Fatal("the backup was restored without a confirmation")
	}

	question := `DANGER: This deletes everything in the database "mariadb" and restores ` + app.files(t, "local", localDirectory)[0] + ". Continue?"
	app.Command("easy-backups:db:import --local --latest", laraveltest.Answer(question, "yes")).AssertSuccessful()
	if books := app.query(t, "select title from books"); len(books) != 1 {
		t.Fatal("the backup wasn't restored")
	}
}

func TestSavesACopyWhileRestoring(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	app.seed(t)
	app.Command("easy-backups:db:create").AssertSuccessful()

	err := easybackups.RestoreDatabase("").Latest().SaveCopyTo("local").Run(app.Context())
	if err != nil {
		t.Fatal(err)
	}

	if local, remote := app.files(t, "local", localDirectory), app.files(t, "backup", remoteDirectory); !slices.Equal(local, remote) || len(local) != 1 {
		t.Fatalf("local %v, remote %v", local, remote)
	}
}

func TestKeepsTheDatabaseWhenABackupCantBeUsed(t *testing.T) {
	t.Parallel()
	dump := archiveOf(t, map[string]string{"var/www/tmp/db.sql": strings.Repeat("select 1;\n", 5000)})
	for name, contents := range map[string][]byte{
		"cut off":       dump[:len(dump)/2],
		"no dump":       archiveOf(t, map[string]string{"readme.txt": "hello"}),
		"two dumps":     archiveOf(t, map[string]string{"a.sql": "select 1;", "b.sql": "select 1;"}),
		"empty dump":    archiveOf(t, map[string]string{"a.sql": ""}),
		"not a archive": []byte("hello"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var failed []easybackups.RestoreFailed
			app := newApp(t, laravel.Listen(func(_ context.Context, e easybackups.RestoreFailed) error {
				failed = append(failed, e)

				return nil
			}))
			app.seed(t)
			if err := app.Disk("backup").Put(app.Context(), path.Join(remoteDirectory, "backup.sql.tar.gz"), contents); err != nil {
				t.Fatal(err)
			}

			app.Command("easy-backups:db:restore --force").AssertFailed()

			if len(failed) != 1 || failed[0].Err == nil {
				t.Fatalf("unexpected events: %+v", failed)
			}
			if books := app.query(t, "select title from books"); len(books) != 1 {
				t.Fatal("the database was emptied for a backup that can't be restored")
			}
		})
	}
}

func TestReportsAFailedImport(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	if err := app.Disk("backup").Put(app.Context(), path.Join(remoteDirectory, "backup.sql"), []byte("create table a (id int);\nselect * from missing;\n")); err != nil {
		t.Fatal(err)
	}

	result := app.Command("easy-backups:db:restore --force").AssertFailed().AssertErrorOutputContains("mariadb failed with exit code 1")

	requireNoCredentials(t, "output", result.Stderr)
}

func TestReportsThatThereIsNoBackup(t *testing.T) {
	t.Parallel()
	app := newApp(t)

	app.Command("easy-backups:db:restore --force").AssertFailed().AssertErrorOutputContains("there is no backup")
}

func (a testApp) snapshot(t *testing.T) []string {
	t.Helper()

	return slices.Concat(
		a.query(t, "select concat(table_name, ' ', table_type) from information_schema.tables where table_schema = database() order by 1"),
		a.query(t, "select concat_ws('|', id, coalesce(name, 'NULL')) from authors order by id"),
		a.query(t, "select concat_ws('|', id, author_id, title, hex(cover)) from books order by id"),
		a.query(t, "select title from titles"),
		a.query(t, "select concat(id) from `order`"),
	)
}

func archiveOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	compressor := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(compressor)
	for name, contents := range files {
		if err := archive.WriteHeader(&tar.Header{Name: name, Size: int64(len(contents)), Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}
