package easybackups

import (
	"context"

	"go.laravel.com/console"

	"github.com/jonaaix/laravel-go-easy-backups/internal/database"
)

type wizardCommand struct{}

func (wizardCommand) Name() string {
	return "easy-backups"
}

func (wizardCommand) Description() string {
	return "Create or restore a backup step by step"
}

func (wizardCommand) Run(ctx context.Context, c *console.Console) error {
	restore, err := c.Select(ctx, "What would you like to do?", []console.Item[bool]{
		{Value: false, Label: "Create a backup"},
		{Value: true, Label: "Restore a backup"},
	}, console.Default(false))
	if err != nil {
		return err
	}
	if restore {
		return (&restoreCommand{}).Run(ctx, c)
	}

	create, err := askForBackup(ctx, c)
	if err != nil {
		return err
	}

	return create.Run(ctx, c)
}

func askForBackup(ctx context.Context, c *console.Console) (*createCommand, error) {
	defaults := From(ctx).config.Database
	connection, err := database.Resolve(ctx, "")
	if err != nil {
		return nil, err
	}

	create := &createCommand{}
	if create.database, err = c.Ask(ctx, "Which database connection should be backed up?", console.Default(connection.Name), console.Required()); err != nil {
		return nil, err
	}
	if create.local, err = c.Select(ctx, "Where should the backup be stored?", []console.Item[bool]{
		{Value: false, Label: "Remote disk", Hint: defaults.RemoteDisk},
		{Value: true, Label: "Local disk only", Hint: defaults.LocalDisk},
	}, console.Default(false)); err != nil {
		return nil, err
	}
	if create.compress, err = c.Confirm(ctx, "Should the backup be compressed?", true); err != nil {
		return nil, err
	}
	create.name, err = c.Ask(ctx, "Name suffix", console.Default(""), console.Hint("Optional, such as pre-deploy"))

	return create, err
}
