package easybackups_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/schedule"
)

func TestGuidesThroughABackupAndARestore(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, sqlite3.createDatabase(t))
	app.exec(t, "create table books (id int)", "insert into books values (1)")

	app.Command("easy-backups",
		laraveltest.Answer("What would you like to do?", "Create a backup"),
		laraveltest.Answer("Which database connection should be backed up?", "sqlite"),
		laraveltest.Answer("Where should the backup be stored?", "Local disk only"),
		laraveltest.Answer("Should the backup be compressed?", "yes"),
		laraveltest.Answer("Name suffix", "pre deploy"),
	).AssertSuccessful()
	files := app.files(t, "local", localDirectory)
	if len(files) != 1 || !strings.Contains(files[0], "_pre-deploy.") || len(app.files(t, "backup", "")) > 0 {
		t.Fatalf("unexpected files: %v", files)
	}

	app.Command("easy-backups").AssertSuccessful()
	if files := app.files(t, "backup", "production/db-backups/sqlite"); len(files) != 1 {
		t.Fatalf("the defaults stored %v", files)
	}

	app.exec(t, "delete from books")
	app.Command("easy-backups",
		laraveltest.Answer("What would you like to do?", "Restore a backup"),
		laraveltest.Answer("Where would you like to restore from?", "Local disk"),
		laraveltest.Answer("Which backup would you like to restore?", "1"),
		laraveltest.Answer(`DANGER: This deletes everything in the database "sqlite" and restores `+files[0]+". Continue?", "yes"),
	).AssertSuccessful()
	if books := app.query(t, "select cast(id as text) from books"); len(books) != 1 {
		t.Fatal("the backup wasn't restored")
	}
}

func TestListsBackups(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, sqlite3.createDatabase(t))
	app.Command("easy-backups:db:list").AssertSuccessful().AssertErrorOutputContains("There are no backups")
	app.age(t, "backup", "production/db-backups/mariadb/new.tar.gz", 1)
	app.age(t, "backup", "production/db-backups/sqlite/old.zip", 3)
	app.age(t, "backup", "production/db-backups/sqlite/notes.txt", 3)
	app.age(t, "local", localDirectory+"/here.sql", 0)

	remote := app.Command("easy-backups:db:list").AssertSuccessful()
	for _, part := range []string{"new.tar.gz", "1 day ago", "old.zip", "3 days ago", "may be encrypted", "Showing 2 of 2, 12 B in total"} {
		remote.AssertOutputContains(part)
	}
	remote.AssertOutputMissing("notes.txt").AssertOutputMissing("here.sql")
	if strings.Index(remote.Stdout, "new.tar.gz") > strings.Index(remote.Stdout, "old.zip") {
		t.Error("the newest backup isn't first")
	}

	app.Command("easy-backups:db:list --limit=1").AssertSuccessful().AssertOutputMissing("old.zip").AssertOutputContains("Showing 1 of 2, 12 B in total")
	app.Command("easy-backups:db:list --local").AssertSuccessful().AssertOutputContains("here.sql").AssertOutputMissing("new.tar.gz")
	app.Command("easy-backups:db:list --path=production/db-backups").AssertSuccessful().AssertErrorOutputContains("There are no backups")
	app.Command("easy-backups:db:list --path=production/db-backups --recursive").AssertSuccessful().AssertOutputContains("old.zip")
	app.Command("easy-backups:db:list --disk=missing").AssertFailed().AssertErrorOutputContains(`the disk "missing" isn't configured`)
}

func TestDeletesChosenBackups(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, sqlite3.createDatabase(t))
	remote := "production/db-backups/sqlite"
	for i, name := range []string{"a.sql", "b.sql", "c.sql"} {
		app.age(t, "backup", remote+"/"+name, i)
	}
	choose := func(confirmation string) []laraveltest.CommandOption {
		return []laraveltest.CommandOption{
			laraveltest.Answer("Which backups would you like to manage?", "Remote backups"),
			laraveltest.Answer("What would you like to do?", "Delete backups"),
			laraveltest.Answer("Which backups should be deleted?", "1,3"),
			laraveltest.Answer("Delete them? This can't be undone.", confirmation),
		}
	}

	app.Command("easy-backups:db:manage", choose("no")...).AssertSuccessful().AssertErrorOutputContains("Nothing was deleted")
	if files := app.files(t, "backup", remote); len(files) != 3 {
		t.Fatalf("unexpected files: %v", files)
	}
	app.Command("easy-backups:db:manage", choose("yes")...).AssertSuccessful().AssertErrorOutputContains("Deleted: 2")
	if files := app.files(t, "backup", remote); !slices.Equal(files, []string{"b.sql"}) {
		t.Fatalf("unexpected files: %v", files)
	}
	app.age(t, "local", localDirectory+"/here.sql", 0)
	app.Command("easy-backups:db:manage").AssertSuccessful().AssertErrorOutputContains("Nothing was deleted")
}

func TestManagesOnlyLocalBackupsOutsideProduction(t *testing.T) {
	t.Parallel()
	app := newAppIn(t, "staging", sqlite3.createDatabase(t), nil)
	app.age(t, "local", localDirectory+"/here.sql", 0)
	app.age(t, "backup", "staging/db-backups/sqlite/there.sql", 0)

	app.Command("easy-backups:db:manage",
		laraveltest.Answer("What would you like to do?", "Delete backups"),
		laraveltest.Answer("Which backups should be deleted?", "1"),
		laraveltest.Answer("Delete them? This can't be undone.", "yes"),
	).AssertSuccessful().AssertOutputContains("here.sql").AssertOutputMissing("there.sql")

	if local, remote := app.files(t, "local", localDirectory), app.files(t, "backup", "staging/db-backups/sqlite"); len(local) != 0 || len(remote) != 1 {
		t.Fatalf("local %v, remote %v", local, remote)
	}
}

func TestReportsHealthyBackups(t *testing.T) {
	t.Parallel()
	app := newAppIn(t, "production", sqlite3.createDatabase(t), func(_ context.Context, s *schedule.Schedule) {
		s.Command("easy-backups:db:create --compress --max-remote-days=30 --max-remote-backups 2").DailyAt("02:00")
		s.Command("cache:clear").Daily()
	})
	for days, name := range []string{"a.sql", "b.sql", "c.sql", "d.sql"} {
		app.age(t, "backup", "production/db-backups/sqlite/"+name, days)
		app.age(t, "local", localDirectory+"/"+name, days)
	}

	status := app.Command("easy-backups:status").AssertSuccessful().AssertOutputMissing("cache:clear")
	for _, part := range []string{
		"4, 24 B in total", "usually 24.0 h", "+0.0% against the usual 6 B of the previous 3", "about 30.4 backups",
		"the next one deletes 2, 12 B, in production/db-backups/sqlite", "--max-local-backups or --max-local-days",
		"02:00 UTC: easy-backups:db:create", "No issues found",
	} {
		status.AssertOutputContains(part)
	}

	app.Command("easy-backups:status --max-remote-backups=3 --max-local-days=1").AssertSuccessful().
		AssertOutputContains("the next one deletes 1, 6 B, in production").
		AssertOutputContains("in " + localDirectory)
}

func TestReportsProblemsWithBackups(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, sqlite3.createDatabase(t))
	for _, days := range []int{0, 1, 2, 7, 8} {
		app.age(t, "backup", "production/db-backups/sqlite/"+string(rune('a'+days))+".sql", days)
	}
	if err := app.Disk("backup").Put(app.Context(), "production/db-backups/sqlite/a.sql", []byte("x")); err != nil {
		t.Fatal(err)
	}

	status := app.Command("easy-backups:status").AssertSuccessful()
	for _, part := range []string{"! Backups   none", "the largest gap is 120.0 h", "unexpectedly small", "not scheduled", "Issues found: 4"} {
		status.AssertOutputContains(part)
	}
}
