package easybackups

import (
	"context"
	"errors"
	"fmt"

	"go.laravel.com/event"
)

type BackupConfig struct {
	Databases        []string
	Files            []string
	Directories      []string
	Name             string
	Disk             string
	OnlyLocal        bool
	KeepLocal        bool
	Compress         bool
	Encrypted        bool
	LocalDirectory   string
	RemoteDirectory  string
	EnvPathPrefix    *bool
	TempDirectory    string
	MaxRemoteBackups int
	MaxRemoteDays    int
	MaxLocalBackups  int
	MaxLocalDays     int
	ExcludeTables    []string
	ExcludeTableData []string
	NotifyOnSuccess  []string
	NotifyOnFailure  []string
	DryRun           bool
}

type BackupResult struct {
	Disk  string
	Paths []string
	Size  int64
}

type Backup struct {
	config      BackupConfig
	password    string
	obfuscators map[string]Obfuscator
	before      func(ctx context.Context) error
	after       func(ctx context.Context) error
	queue       queueTarget
	feedback    Feedback
}

func Database(connection string) *Backup {
	return &Backup{config: BackupConfig{Databases: []string{connection}}, feedback: silentFeedback{}}
}

func Files() *Backup {
	return &Backup{config: BackupConfig{Compress: true}, feedback: silentFeedback{}}
}

func (b *Backup) IncludeFiles(patterns ...string) *Backup {
	b.config.Files = append(b.config.Files, patterns...)
	return b
}

func (b *Backup) IncludeDirectories(directories ...string) *Backup {
	b.config.Directories = append(b.config.Directories, directories...)
	return b
}

func (b *Backup) IncludeStorage() *Backup {
	return b.IncludeDirectories("storage/app")
}

func (b *Backup) IncludeEnv() *Backup {
	return b.IncludeFiles(".env")
}

func (b *Backup) SetName(name string) *Backup {
	b.config.Name = name
	return b
}

func (b *Backup) SaveTo(disk string) *Backup {
	b.config.Disk = disk
	return b
}

func (b *Backup) OnlyLocal() *Backup {
	b.config.OnlyLocal = true
	return b
}

func (b *Backup) KeepLocal() *Backup {
	b.config.KeepLocal = true
	return b
}

func (b *Backup) Compress() *Backup {
	b.config.Compress = true
	return b
}

func (b *Backup) EncryptWithPassword(password string) *Backup {
	b.password = password
	return b
}

func (b *Backup) SetLocalStorageDir(directory string) *Backup {
	b.config.LocalDirectory = directory
	return b
}

func (b *Backup) SetRemoteStorageDir(directory string) *Backup {
	b.config.RemoteDirectory = directory
	return b
}

func (b *Backup) EnableEnvPathPrefix(enabled bool) *Backup {
	b.config.EnvPathPrefix = &enabled
	return b
}

func (b *Backup) SetTempDirectory(directory string) *Backup {
	b.config.TempDirectory = directory
	return b
}

func (b *Backup) MaxRemoteBackups(count int) *Backup {
	b.config.MaxRemoteBackups = count
	return b
}

func (b *Backup) MaxRemoteDays(days int) *Backup {
	b.config.MaxRemoteDays = days
	return b
}

func (b *Backup) MaxLocalBackups(count int) *Backup {
	b.config.MaxLocalBackups = count
	return b
}

func (b *Backup) MaxLocalDays(days int) *Backup {
	b.config.MaxLocalDays = days
	return b
}

func (b *Backup) ExcludeTables(tables ...string) *Backup {
	b.config.ExcludeTables = append(b.config.ExcludeTables, tables...)
	return b
}

func (b *Backup) ExcludeTableData(tables ...string) *Backup {
	b.config.ExcludeTableData = append(b.config.ExcludeTableData, tables...)
	return b
}

func (b *Backup) NotifyOnSuccess(emails ...string) *Backup {
	b.config.NotifyOnSuccess = append(b.config.NotifyOnSuccess, emails...)
	return b
}

func (b *Backup) NotifyOnFailure(emails ...string) *Backup {
	b.config.NotifyOnFailure = append(b.config.NotifyOnFailure, emails...)
	return b
}

func (b *Backup) Before(hook func(ctx context.Context) error) *Backup {
	b.before = hook
	return b
}

func (b *Backup) After(hook func(ctx context.Context) error) *Backup {
	b.after = hook
	return b
}

func (b *Backup) DryRun() *Backup {
	b.config.DryRun = true
	return b
}

func (b *Backup) ReportTo(feedback Feedback) *Backup {
	b.feedback = feedback
	return b
}

func (b *Backup) Run(ctx context.Context) (BackupResult, error) {
	run := newBackupRun(From(ctx).config, b.config, b.password, b.feedback)
	run.obfuscators = b.obfuscators
	if run.DryRun {
		return BackupResult{}, run.describe(ctx)
	}

	b.feedback.Info(fmt.Sprintf("Starting %s backup...", run.kind()))
	result, err := b.runWithHooks(ctx, run)
	if err != nil {
		return result, errors.Join(err, announceFailure(context.WithoutCancel(ctx), run.BackupConfig, err))
	}
	b.feedback.Success("Backup completed.")

	return result, errors.Join(
		notify(ctx, BackupSucceededNotification{Result: result}, run.NotifyOnSuccess),
		event.Dispatch(ctx, BackupSucceeded{Disk: result.Disk, Path: result.Paths[0], Size: result.Size, Paths: result.Paths}),
	)
}

func (b *Backup) runWithHooks(ctx context.Context, run backupRun) (BackupResult, error) {
	if b.before != nil {
		if err := b.before(ctx); err != nil {
			return BackupResult{}, fmt.Errorf("the step before the backup failed: %w", err)
		}
	}
	result, err := run.execute(ctx)
	if err != nil || b.after == nil {
		return result, err
	}
	if err := b.after(ctx); err != nil {
		return result, fmt.Errorf("the backup is stored, but the step after it failed: %w", err)
	}

	return result, nil
}

func announceFailure(ctx context.Context, backup BackupConfig, err error) error {
	return errors.Join(
		notify(ctx, BackupFailedNotification{Error: err.Error()}, backup.NotifyOnFailure),
		event.Dispatch(ctx, BackupFailed{Backup: backup, Err: err}),
	)
}
