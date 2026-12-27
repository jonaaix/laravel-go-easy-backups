package easybackups

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"

	"go.laravel.com/config"
	"go.laravel.com/event"
	"go.laravel.com/storage"

	"github.com/jonaaix/laravel-go-easy-backups/internal/archive"
	"github.com/jonaaix/laravel-go-easy-backups/internal/database"
	"github.com/jonaaix/laravel-go-easy-backups/internal/inventory"
)

type backupRun struct {
	BackupConfig
	feedback Feedback
}

type artifact struct {
	file            string
	remoteDirectory string
}

func (b BackupConfig) withDefaults(cfg Config) BackupConfig {
	if b.OnlyLocal {
		b.Disk = ""
	} else {
		b.Disk = cmp.Or(b.Disk, cfg.Database.RemoteDisk)
	}
	b.LocalDirectory = cmp.Or(b.LocalDirectory, cfg.Database.LocalPath)
	if b.EnvPathPrefix == nil {
		b.EnvPathPrefix = &cfg.PrefixEnv
	}
	b.ExcludeTables = distinct(cfg.Database.ExcludeTables, b.ExcludeTables)
	b.ExcludeTableData = slices.DeleteFunc(distinct(cfg.Database.ExcludeTableData, b.ExcludeTableData), func(table string) bool {
		return slices.Contains(b.ExcludeTables, table)
	})

	return b
}

func distinct(lists ...[]string) []string {
	all := slices.Concat(lists...)
	slices.Sort(all)

	return slices.Compact(all)
}

func (r backupRun) execute(ctx context.Context) (BackupResult, error) {
	localDisk := From(ctx).config.Database.LocalDisk
	if err := r.validate(ctx, localDisk); err != nil {
		return BackupResult{}, err
	}

	directory, err := makeTempDirectory(ctx, r.TempDirectory)
	if err != nil {
		return BackupResult{}, err
	}
	defer os.RemoveAll(directory)

	var artifacts []artifact
	for _, name := range r.Databases {
		created, err := r.dumpDatabase(ctx, name, directory)
		if err != nil {
			return BackupResult{}, err
		}
		artifacts = append(artifacts, created)
	}

	return r.store(ctx, localDisk, artifacts)
}

func (r backupRun) validate(ctx context.Context, localDisk string) error {
	for _, limit := range []int{r.MaxRemoteBackups, r.MaxRemoteDays, r.MaxLocalBackups, r.MaxLocalDays} {
		if limit < 0 {
			return fmt.Errorf("a retention limit can't be negative, but one is %d", limit)
		}
	}
	if r.Disk != "" {
		if err := requireDisk(ctx, r.Disk); err != nil {
			return err
		}
	}

	return requireDisk(ctx, localDisk)
}

func (r backupRun) dumpDatabase(ctx context.Context, name, directory string) (artifact, error) {
	connection, err := database.Resolve(ctx, name)
	if err != nil {
		return artifact{}, err
	}

	r.feedback.Step(fmt.Sprintf("Dumping the database %q...", connection.Name))
	file := filepath.Join(directory, dumpFilename(ctx, connection.Name, r.Name))
	tables := database.Tables{Excluded: r.ExcludeTables, StructureOnly: r.ExcludeTableData}
	if err := connection.Dump(ctx, file, tables); err != nil {
		return artifact{}, err
	}

	if r.Compress {
		r.feedback.Step("Compressing...")
		compressed, err := archive.Create(ctx, file)
		if err != nil {
			return artifact{}, err
		}
		if err := os.Remove(file); err != nil {
			return artifact{}, err
		}
		file = compressed
	}

	return artifact{file: file, remoteDirectory: r.remoteDirectory(ctx, connection.Driver)}, nil
}

func (r backupRun) remoteDirectory(ctx context.Context, folder string) string {
	return remoteLocation{
		base:        From(ctx).config.Database.RemotePath,
		folder:      folder,
		custom:      r.RemoteDirectory,
		environment: string(config.From(ctx).App.Env),
		prefixed:    *r.EnvPathPrefix,
	}.directory()
}

func (r backupRun) store(ctx context.Context, localDisk string, artifacts []artifact) (BackupResult, error) {
	result := BackupResult{Disk: cmp.Or(r.Disk, localDisk)}
	locals := make([]string, 0, len(artifacts))
	for _, item := range artifacts {
		info, err := os.Stat(item.file)
		if err != nil {
			return result, err
		}
		result.Size += info.Size()

		local := path.Join(r.LocalDirectory, filepath.Base(item.file))
		if err := moveToDisk(ctx, item.file, localDisk, local); err != nil {
			return result, fmt.Errorf("the backup couldn't be stored locally: %w", err)
		}
		locals = append(locals, local)
	}
	if r.Disk == "" {
		result.Paths = locals

		return result, r.cleanUp(ctx, localDisk, r.LocalDirectory, inventory.Retention{Backups: r.MaxLocalBackups, Days: r.MaxLocalDays})
	}

	for i, item := range artifacts {
		remote := path.Join(item.remoteDirectory, filepath.Base(item.file))
		r.feedback.Step(fmt.Sprintf("Uploading to the disk %q...", r.Disk))
		if err := copyBetweenDisks(ctx, localDisk, locals[i], r.Disk, remote); err != nil {
			return result, err
		}
		result.Paths = append(result.Paths, remote)

		retention := inventory.Retention{Backups: r.MaxRemoteBackups, Days: r.MaxRemoteDays}
		if err := r.cleanUp(ctx, r.Disk, item.remoteDirectory, retention); err != nil {
			return result, err
		}
	}
	if !r.KeepLocal {
		return result, storage.Use(localDisk).DeleteMany(ctx, locals)
	}

	return result, r.cleanUp(ctx, localDisk, r.LocalDirectory, inventory.Retention{Backups: r.MaxLocalBackups, Days: r.MaxLocalDays})
}

func (r backupRun) cleanUp(ctx context.Context, disk, directory string, retention inventory.Retention) error {
	deleted, err := retention.Apply(ctx, disk, directory)
	if err != nil || deleted == 0 {
		return err
	}
	r.feedback.Info(fmt.Sprintf("Deleted %d old backup(s) from the disk %q.", deleted, disk))

	return event.Dispatch(ctx, CleanupSucceeded{Disk: disk, Path: directory, Deleted: deleted})
}
