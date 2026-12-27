package easybackups

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"path"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/date"

	"github.com/jonaaix/laravel-go-easy-backups/internal/database"
	"github.com/jonaaix/laravel-go-easy-backups/internal/inventory"
)

const (
	selectableBackups        = 30
	defaultSourceEnvironment = "production"
)

type restoreCommand struct {
	disk        string
	database    string
	environment string
	password    string
	latest      bool
	local       bool
	force       bool
}

func (*restoreCommand) Name() string {
	return "easy-backups:db:restore"
}

func (*restoreCommand) Aliases() []string {
	return []string{"easy-backups:db:import"}
}

func (*restoreCommand) Description() string {
	return "Restore a database backup"
}

func (cmd *restoreCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.disk, "from-disk", "", "the `disk` to restore from (default: from the settings)")
	flags.StringVar(&cmd.database, "to-database", "", "the database `connection` to restore to (default: the application's)")
	flags.StringVar(&cmd.environment, "source-env", "", "the `environment` whose remote backups to use (default: production)")
	flags.StringVar(&cmd.password, "password", "", "the `password` of an encrypted backup; it shows up in the process list, EASY_BACKUPS_PASSWORD doesn't")
	flags.BoolVar(&cmd.latest, "latest", false, "restore the latest backup without asking which one")
	flags.BoolVar(&cmd.local, "local", false, "restore from the local disk")
	flags.BoolVar(&cmd.force, "force", false, "restore the latest backup without asking anything")
}

func (cmd *restoreCommand) Run(ctx context.Context, c *console.Console) error {
	connection, err := database.Resolve(ctx, cmd.database)
	if err != nil {
		return err
	}
	if err := cmd.chooseSource(ctx, c); err != nil {
		return err
	}

	defaults := From(ctx).config.Database
	disk, directory := cmp.Or(cmd.disk, defaults.RemoteDisk), databaseRemoteDirectory(ctx, connection.Driver, cmp.Or(cmd.environment, defaultSourceEnvironment))
	if cmd.local {
		disk, directory = defaults.LocalDisk, defaults.LocalPath
	}
	if err := requireDisk(ctx, disk); err != nil {
		return err
	}

	selected, err := cmd.chooseBackup(ctx, c, disk, directory)
	if err != nil {
		return err
	}

	if !cmd.force {
		question := fmt.Sprintf("DANGER: This deletes everything in the database %q and restores %s. Continue?", connection.Name, selected.Filename())
		confirmed, err := c.Confirm(ctx, question, false)
		if err != nil {
			return err
		}
		if !confirmed {
			c.Warn("Nothing was restored.")

			return nil
		}
	}

	restore := RestoreDatabase(cmd.database).FromDisk(disk).FromPath(selected.Path).WithPassword(cmd.password).ReportTo(c)
	if !cmd.force && disk != defaults.LocalDisk {
		keep, err := c.Confirm(ctx, fmt.Sprintf("Save a copy to the disk %q for faster restores?", defaults.LocalDisk), false)
		if err != nil {
			return err
		}
		if keep {
			restore.SaveCopyTo(defaults.LocalDisk)
		}
	}

	return restore.Run(ctx)
}

func (cmd *restoreCommand) chooseSource(ctx context.Context, c *console.Console) error {
	if cmd.local || cmd.disk != "" || cmd.force {
		return nil
	}

	defaults := From(ctx).config.Database
	var err error
	cmd.local, err = c.Select(ctx, "Where would you like to restore from?", []console.Item[bool]{
		{Value: false, Label: "Remote disk", Hint: defaults.RemoteDisk},
		{Value: true, Label: "Local disk", Hint: defaults.LocalDisk},
	}, console.Default(false))

	return err
}

func (cmd *restoreCommand) chooseBackup(ctx context.Context, c *console.Console, disk, directory string) (inventory.Entry, error) {
	if cmd.latest || cmd.force {
		return inventory.Latest(ctx, disk, directory)
	}

	entries, err := inventory.List(ctx, disk, directory, false)
	if err != nil {
		return inventory.Entry{}, err
	}
	if len(entries) == 0 {
		return inventory.Entry{}, fmt.Errorf("there is no backup on the disk %q in %q", disk, directory)
	}

	items := make([]console.Item[string], 0, selectableBackups)
	for _, entry := range entries[:min(len(entries), selectableBackups)] {
		kind := strings.TrimPrefix(path.Ext(entry.Path), ".")
		items = append(items, console.Item[string]{
			Value: entry.Path,
			Label: backupLabel(kind, entry.Filename(), entry.Size, date.ForHumans(ctx, entry.LastModified)),
		})
	}
	selected, err := c.Select(ctx, "Which backup would you like to restore?", items)

	return inventory.Entry{Path: selected}, err
}
