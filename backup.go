package easybackups

import (
	"context"
	"errors"

	"go.laravel.com/event"
)

type BackupConfig struct {
	Databases        []string
	Name             string
	Disk             string
	OnlyLocal        bool
	KeepLocal        bool
	Compress         bool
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
}

type BackupResult struct {
	Disk  string
	Paths []string
	Size  int64
}

type Backup struct {
	config   BackupConfig
	feedback Feedback
}

func Database(connection string) *Backup {
	return &Backup{config: BackupConfig{Databases: []string{connection}}, feedback: silentFeedback{}}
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

func (b *Backup) ReportTo(feedback Feedback) *Backup {
	b.feedback = feedback
	return b
}

func (b *Backup) Run(ctx context.Context) (BackupResult, error) {
	cfg := b.config.withDefaults(From(ctx).config)
	b.feedback.Info("Starting database backup...")

	result, err := backupRun{BackupConfig: cfg, feedback: b.feedback}.execute(ctx)
	if err != nil {
		return result, errors.Join(err, event.Dispatch(context.WithoutCancel(ctx), BackupFailed{Backup: cfg, Err: err}))
	}
	b.feedback.Success("Backup completed.")

	return result, event.Dispatch(ctx, BackupSucceeded{Disk: result.Disk, Path: result.Paths[0], Size: result.Size, Paths: result.Paths})
}
