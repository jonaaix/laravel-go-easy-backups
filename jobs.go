package easybackups

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/queue"
)

type BackupJob struct {
	Backup            BackupConfig
	EncryptedPassword string
	TimeoutSeconds    int
}

func (BackupJob) JobName() string {
	return "easy-backups.backup"
}

func (j BackupJob) JobOptions() queue.Options {
	return queue.Options{Timeout: time.Duration(j.TimeoutSeconds) * time.Second}
}

func (j BackupJob) Handle(ctx context.Context) error {
	password, err := decryptPassword(ctx, j.EncryptedPassword)
	if err != nil {
		return err
	}
	_, err = (&Backup{config: j.Backup, password: password, feedback: silentFeedback{}}).Run(ctx)

	return err
}

type RestoreJob struct {
	Restore           RestoreConfig
	EncryptedPassword string
	TimeoutSeconds    int
}

func (RestoreJob) JobName() string {
	return "easy-backups.restore"
}

func (j RestoreJob) JobOptions() queue.Options {
	return queue.Options{Timeout: time.Duration(j.TimeoutSeconds) * time.Second}
}

func (j RestoreJob) Handle(ctx context.Context) error {
	password, err := decryptPassword(ctx, j.EncryptedPassword)
	if err != nil {
		return err
	}

	return (&Restore{config: j.Restore, password: password, feedback: silentFeedback{}}).Run(ctx)
}

type queueTarget struct {
	connection string
	queue      string
}

func (t queueTarget) dispatch(ctx context.Context, job any) error {
	pending := queue.OnQueue(t.queue)
	if t.connection != "" {
		pending = pending.OnConnection(t.connection)
	}
	_, err := pending.Dispatch(ctx, job)

	return err
}

func (b *Backup) OnQueue(name string) *Backup {
	b.queue.queue = name
	return b
}

func (b *Backup) OnConnection(name string) *Backup {
	b.queue.connection = name
	return b
}

func (b *Backup) Queue(ctx context.Context) error {
	if b.before != nil || b.after != nil || len(b.obfuscators) > 0 {
		return errors.New("a queued backup can't carry functions; run the backup in a job of your own instead")
	}
	password, err := encryptPassword(ctx, b.password)
	if err != nil {
		return err
	}

	return b.queue.dispatch(ctx, BackupJob{Backup: b.config, EncryptedPassword: password, TimeoutSeconds: int(From(ctx).config.JobTimeout.Seconds())})
}

func (r *Restore) OnQueue(name string) *Restore {
	r.queue.queue = name
	return r
}

func (r *Restore) OnConnection(name string) *Restore {
	r.queue.connection = name
	return r
}

func (r *Restore) Queue(ctx context.Context) error {
	password, err := encryptPassword(ctx, r.password)
	if err != nil {
		return err
	}

	return r.queue.dispatch(ctx, RestoreJob{Restore: r.config, EncryptedPassword: password, TimeoutSeconds: int(From(ctx).config.JobTimeout.Seconds())})
}

func encryptPassword(ctx context.Context, password string) (string, error) {
	if password == "" {
		return "", nil
	}

	return crypt.EncryptString(ctx, password)
}

func decryptPassword(ctx context.Context, encrypted string) (string, error) {
	if encrypted == "" {
		return "", nil
	}
	password, err := crypt.DecryptString(ctx, encrypted)
	if err != nil {
		return "", fmt.Errorf("the queued backup password can't be decrypted: %w", err)
	}

	return password, nil
}
