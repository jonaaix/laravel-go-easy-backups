package easybackups

import (
	"cmp"
	"context"
	"errors"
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

const filesFolder = "files"

type backupRun struct {
	BackupConfig
	settings    Config
	storage     StorageConfig
	password    string
	obfuscators map[string]Obfuscator
	feedback    Feedback
}

type artifact struct {
	file            string
	remoteDirectory string
}

func newBackupRun(settings Config, backup BackupConfig, password string, feedback Feedback) backupRun {
	storage := settings.Files
	if len(backup.Databases) > 0 {
		storage = settings.Database.StorageConfig
	}
	password = cmp.Or(password, settings.Password)

	if backup.OnlyLocal {
		backup.Disk = ""
	} else {
		backup.Disk = cmp.Or(backup.Disk, storage.RemoteDisk)
	}
	backup.LocalDirectory = cmp.Or(backup.LocalDirectory, storage.LocalPath)
	if backup.EnvPathPrefix == nil {
		backup.EnvPathPrefix = &settings.PrefixEnv
	}
	if password != "" {
		backup.Compress, backup.Encrypted = true, true
	}
	backup.ExcludeTables = distinct(settings.Database.ExcludeTables, backup.ExcludeTables)
	backup.ExcludeTableData = slices.DeleteFunc(distinct(settings.Database.ExcludeTableData, backup.ExcludeTableData), func(table string) bool {
		return slices.Contains(backup.ExcludeTables, table)
	})

	return backupRun{BackupConfig: backup, settings: settings, storage: storage, password: password, feedback: feedback}
}

func (r backupRun) kind() string {
	if len(r.Databases) > 0 {
		return "database"
	}

	return "file"
}

func distinct(lists ...[]string) []string {
	all := slices.Concat(lists...)
	slices.Sort(all)

	return slices.Compact(all)
}

func (r backupRun) execute(ctx context.Context) (BackupResult, error) {
	if err := r.validate(ctx); err != nil {
		return BackupResult{}, err
	}

	directory, err := makeTempDirectory(ctx, r.TempDirectory)
	if err != nil {
		return BackupResult{}, err
	}
	defer os.RemoveAll(directory)

	artifacts, err := r.create(ctx, directory)
	if err != nil {
		return BackupResult{}, err
	}

	return r.store(ctx, artifacts)
}

func (r backupRun) validate(ctx context.Context) error {
	hasFiles := len(r.Files)+len(r.Directories) > 0
	switch {
	case len(r.Databases) > 0 && hasFiles:
		return errors.New("files need a backup of their own, separate from the database")
	case len(r.Databases) == 0 && !hasFiles:
		return errors.New("there is nothing to back up; include files or directories")
	}
	for _, limit := range []int{r.MaxRemoteBackups, r.MaxRemoteDays, r.MaxLocalBackups, r.MaxLocalDays} {
		if limit < 0 {
			return fmt.Errorf("a retention limit can't be negative, but one is %d", limit)
		}
	}
	if err := r.validateObfuscation(); err != nil {
		return err
	}
	if r.Disk != "" {
		if err := requireDisk(ctx, r.Disk); err != nil {
			return err
		}
	}

	return requireDisk(ctx, r.storage.LocalDisk)
}

func (r backupRun) create(ctx context.Context, directory string) ([]artifact, error) {
	if len(r.Databases) == 0 {
		created, err := r.packFiles(ctx, directory)

		return []artifact{created}, err
	}

	artifacts := make([]artifact, 0, len(r.Databases))
	for _, name := range r.Databases {
		created, err := r.dumpDatabase(ctx, name, directory)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, created)
	}

	return artifacts, nil
}

func (r backupRun) dumpDatabase(ctx context.Context, name, directory string) (artifact, error) {
	connection, err := database.Resolve(ctx, name)
	if err != nil {
		return artifact{}, err
	}

	r.feedback.Step(fmt.Sprintf("Dumping the database %q...", connection.Name))
	file := filepath.Join(directory, backupFilename(ctx, "db-dump_"+connection.Name, r.Name)+".sql")
	if err := connection.Dump(ctx, file, r.tables()); err != nil {
		return artifact{}, err
	}

	if r.Compress {
		packed, err := r.pack(ctx, file, []archive.Entry{{Path: file, Name: filepath.Base(file)}})
		if err != nil {
			return artifact{}, err
		}
		if err := os.Remove(file); err != nil {
			return artifact{}, err
		}
		file = packed
	}

	return artifact{file: file, remoteDirectory: r.remoteDirectory(ctx, connection.Driver)}, nil
}

func (r backupRun) tables() database.Tables {
	return database.Tables{Excluded: r.ExcludeTables, StructureOnly: r.ExcludeTableData, Obfuscated: r.replacements()}
}

func (r backupRun) packFiles(ctx context.Context, directory string) (artifact, error) {
	selection := archive.Selection{
		Base:        config.From(ctx).App.BasePath,
		Files:       r.Files,
		Directories: r.Directories,
		Skip:        r.ownDirectories(ctx),
	}
	entries, err := selection.Entries()
	if err != nil {
		return artifact{}, err
	}
	file, err := r.pack(ctx, filepath.Join(directory, backupFilename(ctx, filesFolder, r.Name)), entries)

	return artifact{file: file, remoteDirectory: r.remoteDirectory(ctx, filesFolder)}, err
}

func (r backupRun) pack(ctx context.Context, target string, entries []archive.Entry) (string, error) {
	r.feedback.Step("Compressing...")
	packed, err := archive.Create(ctx, target, entries, r.password)
	if err != nil || filepath.Ext(packed) != ".zip" {
		return packed, err
	}

	if err := archive.VerifyZip(ctx, packed, r.password); err != nil {
		invalid := BackupInvalid{Disk: r.storage.LocalDisk, Path: filepath.Base(packed), Reason: err.Error()}

		return "", errors.Join(fmt.Errorf("the new backup can't be read back: %w", err), event.Dispatch(context.WithoutCancel(ctx), invalid))
	}

	return packed, nil
}

// Including earlier backups would double the size of every file backup.
func (r backupRun) ownDirectories(ctx context.Context) []string {
	var own []string
	for _, place := range [][2]string{
		{r.settings.Database.LocalDisk, r.settings.TempPath},
		{r.settings.Database.LocalDisk, r.settings.Database.LocalPath},
		{r.settings.Files.LocalDisk, r.settings.Files.LocalPath},
		{r.storage.LocalDisk, r.LocalDirectory},
	} {
		if directory, err := storage.Use(place[0]).Path(ctx, place[1]); err == nil {
			own = append(own, filepath.Clean(directory))
		}
	}

	return own
}

func (r backupRun) remoteDirectory(ctx context.Context, folder string) string {
	return remoteLocation{
		base:        r.storage.RemotePath,
		folder:      folder,
		custom:      r.RemoteDirectory,
		environment: string(config.From(ctx).App.Env),
		prefixed:    *r.EnvPathPrefix,
	}.directory()
}

func (r backupRun) store(ctx context.Context, artifacts []artifact) (BackupResult, error) {
	localDisk := r.storage.LocalDisk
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
