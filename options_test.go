package easybackups_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/notificationtest"
	"go.laravel.com/queuetest"

	easybackups "github.com/jonaaix/laravel-go-easy-backups"
)

func TestNotifiesByEmail(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, sqlite3.createDatabase(t))
	app.exec(t, "create table a (id int)")
	sent := notificationtest.New(app)

	app.Command("easy-backups:db:create --notify-mail-success=ops@example.com --notify-mail-failure=alarm@example.com").AssertSuccessful()
	sent.AssertSentTo(notification.Routes{"mail": mail.Addr("ops@example.com")}, func(s notificationtest.Sent[easybackups.BackupSucceededNotification]) bool {
		return strings.Contains(s.Mail.Text, "db-dump_sqlite_")
	})
	sent.AssertNotSent[easybackups.BackupFailedNotification]()

	app.Command("easy-backups:db:create --to-disk=nowhere --notify-mail-success=ops@example.com --notify-mail-failure=alarm@example.com").AssertFailed()
	sent.AssertSentTo(notification.Routes{"mail": mail.Addr("alarm@example.com")}, func(s notificationtest.Sent[easybackups.BackupFailedNotification]) bool {
		return strings.Contains(s.Mail.Text, `the disk "nowhere" isn't configured`)
	})
}

func TestRunsHooks(t *testing.T) {
	t.Parallel()
	var failed []string
	app := newAppWith(t, sqlite3.createDatabase(t), laravel.Listen(func(_ context.Context, e easybackups.BackupFailed) error {
		failed = append(failed, e.Err.Error())

		return nil
	}))
	app.exec(t, "create table a (id int)")
	var steps []string
	step := func(name string, err error) func(context.Context) error {
		return func(context.Context) error {
			steps = append(steps, name)

			return err
		}
	}

	if _, err := easybackups.Database("").Before(step("before", nil)).After(step("after", nil)).Run(app.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := easybackups.Database("").Before(step("broken", errors.New("no way"))).After(step("never", nil)).Run(app.Context()); err == nil {
		t.Fatal("a failing step was ignored")
	}

	if !slices.Equal(steps, []string{"before", "after", "broken"}) {
		t.Errorf("unexpected steps: %v", steps)
	}
	if len(failed) != 1 || !strings.Contains(failed[0], "no way") {
		t.Errorf("unexpected events: %v", failed)
	}
}

func TestQueuesBackupsAndRestores(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, sqlite3.createDatabase(t))
	app.exec(t, "create table a (id int)", "insert into a values (1)")
	pushed := queuetest.New(app)

	err := errors.Join(
		easybackups.Database("").Compress().EncryptWithPassword("correct-horse").OnQueue("backups").Queue(app.Context()),
		easybackups.RestoreDatabase("").Latest().WithPassword("correct-horse").Queue(app.Context()),
	)
	if err != nil {
		t.Fatal(err)
	}
	pushed.AssertPushed(func(job queuetest.Job[easybackups.BackupJob]) bool {
		return job.Queue == "backups" && !strings.Contains(job.Job.EncryptedPassword, "correct-horse")
	})

	app.Attempt(pushed.Pushed[easybackups.BackupJob]()[0].Job).AssertSucceeded()
	if files := app.files(t, "backup", "production/db-backups/sqlite"); len(files) != 1 || !strings.HasSuffix(files[0], ".zip") {
		t.Fatalf("unexpected files: %v", files)
	}
	app.exec(t, "delete from a")
	app.Attempt(pushed.Pushed[easybackups.RestoreJob]()[0].Job).AssertSucceeded()
	if rows := app.query(t, "select cast(id as text) from a"); len(rows) != 1 {
		t.Fatalf("unexpected rows: %v", rows)
	}

	if err := easybackups.Database("").Before(func(context.Context) error { return nil }).Queue(app.Context()); err == nil {
		t.Error("a hook was silently dropped")
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	t.Parallel()
	events := 0
	app := newApp(t, laravel.Listen(func(context.Context, easybackups.BackupSucceeded) error {
		events++

		return nil
	}))
	app.age(t, "backup", remoteDirectory+"/old.sql", 99)

	result := app.Command("easy-backups:db:create --dry-run --max-remote-days=1 --exclude-tables=cache --password=correct-horse").AssertSuccessful().
		AssertErrorOutputContains("mariadb-dump --skip-comments").
		AssertErrorOutputContains(remoteDirectory).
		AssertErrorOutputMissing("correct-horse")

	requireNoCredentials(t, "output", result.Stdout+result.Stderr)
	if files := app.files(t, "backup", remoteDirectory); len(files) != 1 || events > 0 {
		t.Fatalf("files %v, %d events", files, events)
	}
}
