package easybackups

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/number"
)

type createCommand struct {
	database         string
	disk             string
	name             string
	password         string
	compress         bool
	local            bool
	keepLocal        bool
	maxRemoteBackups int
	maxRemoteDays    int
	maxLocalBackups  int
	maxLocalDays     int
	excludeTables    string
	excludeTableData string
	notifyOnSuccess  string
	notifyOnFailure  string
	dryRun           bool
}

func (*createCommand) Name() string {
	return "easy-backups:db:create"
}

func (*createCommand) Description() string {
	return "Create a database backup"
}

func (cmd *createCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.database, "of-database", "", "the database `connection` to back up (default: the application's)")
	flags.StringVar(&cmd.disk, "to-disk", "", "the `disk` to store the backup on (default: from the settings)")
	flags.StringVar(&cmd.name, "name", "", "a `suffix` for the filename")
	flags.BoolVar(&cmd.compress, "compress", false, "compress the backup")
	flags.StringVar(&cmd.password, "password", "", "encrypt the backup with a `password`; it shows up in the process list, EASY_BACKUPS_PASSWORD doesn't")
	flags.BoolVar(&cmd.local, "local", false, "store the backup only locally")
	flags.BoolVar(&cmd.keepLocal, "keep-local", false, "keep the local copy after the upload")
	flags.IntVar(&cmd.maxRemoteBackups, "max-remote-backups", 0, "keep only the last `N` remote backups")
	flags.IntVar(&cmd.maxRemoteDays, "max-remote-days", 0, "delete remote backups older than `N` days")
	flags.IntVar(&cmd.maxLocalBackups, "max-local-backups", 0, "keep only the last `N` local backups")
	flags.IntVar(&cmd.maxLocalDays, "max-local-days", 0, "delete local backups older than `N` days")
	flags.StringVar(&cmd.excludeTables, "exclude-tables", "", "`tables` to leave out, separated by commas")
	flags.StringVar(&cmd.excludeTableData, "exclude-table-data", "", "`tables` to back up without their rows, separated by commas")
	flags.StringVar(&cmd.notifyOnSuccess, "notify-mail-success", "", "`email` address to tell about a completed backup")
	flags.StringVar(&cmd.notifyOnFailure, "notify-mail-failure", "", "`email` address to tell about a failed backup")
	flags.BoolVar(&cmd.dryRun, "dry-run", false, "show what would happen without doing it")
}

func (cmd *createCommand) Run(ctx context.Context, c *console.Console) error {
	result, err := cmd.backup().ReportTo(c).Run(ctx)
	if err != nil || cmd.dryRun {
		return err
	}

	c.NewLine()
	c.Line("Size: " + number.FileSize(result.Size))
	c.Line("Disk: " + result.Disk)
	for _, path := range result.Paths {
		c.Line("File: " + path)
	}

	return nil
}

func (cmd *createCommand) backup() *Backup {
	backup := Database(cmd.database).
		SaveTo(cmd.disk).
		SetName(cmd.name).
		EncryptWithPassword(cmd.password).
		MaxRemoteBackups(cmd.maxRemoteBackups).
		MaxRemoteDays(cmd.maxRemoteDays).
		MaxLocalBackups(cmd.maxLocalBackups).
		MaxLocalDays(cmd.maxLocalDays).
		ExcludeTables(splitList(cmd.excludeTables)...).
		ExcludeTableData(splitList(cmd.excludeTableData)...).
		NotifyOnSuccess(splitList(cmd.notifyOnSuccess)...).
		NotifyOnFailure(splitList(cmd.notifyOnFailure)...)
	if cmd.compress {
		backup.Compress()
	}
	if cmd.local {
		backup.OnlyLocal()
	}
	if cmd.keepLocal {
		backup.KeepLocal()
	}
	if cmd.dryRun {
		backup.DryRun()
	}

	return backup
}

func splitList(list string) []string {
	var items []string
	for item := range strings.SplitSeq(list, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}

	return items
}

func backupLabel(kind, filename string, size int64, age string) string {
	return fmt.Sprintf("[%s] %s (%s, %s)", strings.ToUpper(kind), filename, number.FileSize(size), age)
}
