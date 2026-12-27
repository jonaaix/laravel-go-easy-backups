package easybackups

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/number"

	"github.com/jonaaix/laravel-go-easy-backups/internal/inventory"
)

type listCommand struct {
	disk      string
	path      string
	local     bool
	limit     int
	recursive bool
}

func (*listCommand) Name() string {
	return "easy-backups:db:list"
}

func (*listCommand) Description() string {
	return "List database backups"
}

func (cmd *listCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.disk, "disk", "", "the `disk` to look at (default: from the settings)")
	flags.StringVar(&cmd.path, "path", "", "the `directory` on the disk (default: from the settings)")
	flags.BoolVar(&cmd.local, "local", false, "list the backups on the local disk")
	flags.IntVar(&cmd.limit, "limit", 20, "show at most `N` backups")
	flags.BoolVar(&cmd.recursive, "recursive", false, "include subdirectories")
}

func (cmd *listCommand) Run(ctx context.Context, c *console.Console) error {
	place := databaseBackups(ctx, cmd.local)
	place.disk = cmp.Or(cmd.disk, place.disk)
	place.recursive = cmd.recursive || place.recursive && cmd.path == ""
	place.directory = cmp.Or(cmd.path, place.directory)
	if err := requireDisk(ctx, place.disk); err != nil {
		return err
	}

	backups, err := place.list(ctx)
	if err != nil {
		return err
	}
	c.Info(fmt.Sprintf("Backups on the disk %q in %s", place.disk, place.directory))
	if len(backups) == 0 {
		c.Info("There are no backups.")

		return nil
	}

	shown := backups[:min(len(backups), max(cmd.limit, 1))]
	c.Table(append(backupColumns(), "Format"), backupRows(ctx, shown, func(entry inventory.Entry) string { return backupFormat(entry.Filename()) }))
	c.Line(fmt.Sprintf("Showing %d of %d, %s in total", len(shown), len(backups), number.FileSize(inventory.TotalSize(backups))))

	return nil
}

type backupPlace struct {
	disk      string
	directory string
	recursive bool
}

func databaseBackups(ctx context.Context, local bool) backupPlace {
	defaults := From(ctx).config.Database
	if local {
		return backupPlace{disk: defaults.LocalDisk, directory: defaults.LocalPath}
	}

	return backupPlace{disk: defaults.RemoteDisk, directory: databaseRemoteDirectory(ctx, "", ""), recursive: true}
}

func (p backupPlace) list(ctx context.Context) ([]inventory.Entry, error) {
	return inventory.List(ctx, p.disk, p.directory, p.recursive)
}

func backupColumns() []string {
	return []string{"Filename", "Size", "Age", "Created (UTC)"}
}

func backupRows(ctx context.Context, backups []inventory.Entry, extra ...func(entry inventory.Entry) string) [][]string {
	rows := make([][]string, len(backups))
	for i, backup := range backups {
		rows[i] = []string{
			backup.Filename(),
			number.FileSize(backup.Size),
			date.ForHumans(ctx, backup.LastModified),
			backup.LastModified.UTC().Format(time.DateTime),
		}
		for _, value := range extra {
			rows[i] = append(rows[i], value(backup))
		}
	}

	return rows
}

func backupFormat(filename string) string {
	for _, format := range []struct{ extension, label string }{
		{".tar.zst", "tar.zst"}, {".tar.gz", "tar.gz"}, {".zst", "zst"}, {".gz", "gz"},
		{".zip", "zip (may be encrypted)"}, {".tar", "tar"}, {".sql", "sql"},
	} {
		if strings.HasSuffix(filename, format.extension) {
			return format.label
		}
	}

	return "unknown"
}
