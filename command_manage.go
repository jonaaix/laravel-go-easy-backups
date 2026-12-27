package easybackups

import (
	"context"
	"fmt"
	"slices"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/number"
	"go.laravel.com/storage"

	"github.com/jonaaix/laravel-go-easy-backups/internal/inventory"
)

type manageCommand struct{}

func (manageCommand) Name() string {
	return "easy-backups:db:manage"
}

func (manageCommand) Description() string {
	return "Look through database backups and delete them"
}

func (manageCommand) Run(ctx context.Context, c *console.Console) error {
	place, err := choosePlace(ctx, c)
	if err != nil {
		return err
	}
	if err := requireDisk(ctx, place.disk); err != nil {
		return err
	}
	backups, err := place.list(ctx)
	if err != nil {
		return err
	}
	if len(backups) == 0 {
		c.Info("There are no backups.")

		return nil
	}

	c.Table(backupColumns(), backupRows(ctx, backups))
	c.Line(fmt.Sprintf("%d in total, %s", len(backups), number.FileSize(inventory.TotalSize(backups))))
	selected, err := chooseBackupsToDelete(ctx, c, backups)
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		c.Info("Nothing was deleted.")

		return nil
	}

	c.Warn(fmt.Sprintf("These backups on the disk %q will be deleted, %s in total:", place.disk, number.FileSize(inventory.TotalSize(selected))))
	paths := make([]string, len(selected))
	for i, backup := range selected {
		paths[i] = backup.Path
		c.Line("  " + backup.Path)
	}
	confirmed, err := c.Confirm(ctx, "Delete them? This can't be undone.", false)
	if err != nil {
		return err
	}
	if !confirmed {
		c.Info("Nothing was deleted.")

		return nil
	}
	if err := storage.Use(place.disk).DeleteMany(ctx, paths); err != nil {
		return fmt.Errorf("the backups on the disk %q couldn't be deleted: %w", place.disk, err)
	}
	c.Success(fmt.Sprintf("Deleted: %d", len(paths)))

	return nil
}

func choosePlace(ctx context.Context, c *console.Console) (backupPlace, error) {
	// Other environments may share the remote disk with production.
	if environment := config.From(ctx).App.Env; environment != "production" {
		c.Info(fmt.Sprintf("Only local backups can be managed in the environment %q.", environment))

		return databaseBackups(ctx, true), nil
	}

	local, err := c.Select(ctx, "Which backups would you like to manage?", []console.Item[bool]{
		{Value: true, Label: "Local backups", Hint: databaseBackups(ctx, true).disk},
		{Value: false, Label: "Remote backups", Hint: databaseBackups(ctx, false).disk},
	}, console.Default(true))

	return databaseBackups(ctx, local), err
}

func chooseBackupsToDelete(ctx context.Context, c *console.Console, backups []inventory.Entry) ([]inventory.Entry, error) {
	remove, err := c.Select(ctx, "What would you like to do?", []console.Item[bool]{
		{Value: true, Label: "Delete backups"},
		{Value: false, Label: "Exit"},
	}, console.Default(false))
	if err != nil || !remove {
		return nil, err
	}

	items := make([]console.Item[string], len(backups))
	for i, backup := range backups {
		items[i] = console.Item[string]{
			Value: backup.Path,
			Label: backup.Filename(),
			Hint:  number.FileSize(backup.Size) + ", " + date.ForHumans(ctx, backup.LastModified),
		}
	}
	paths, err := c.MultiSelect(ctx, "Which backups should be deleted?", items, console.Defaults())

	return slices.DeleteFunc(backups, func(backup inventory.Entry) bool { return !slices.Contains(paths, backup.Path) }), err
}
