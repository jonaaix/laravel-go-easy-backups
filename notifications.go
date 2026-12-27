package easybackups

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"path"

	"go.laravel.com/config"
	"go.laravel.com/lang"
	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/number"
)

const viewNamespace = "easy-backups"

//go:embed views/*.html
var viewFiles embed.FS

func views() fs.FS {
	files, _ := fs.Sub(viewFiles, "views")

	return files
}

type BackupSucceededNotification struct {
	Result BackupResult
}

func (n BackupSucceededNotification) Messages(ctx context.Context, _ notification.Routes) (notification.Messages, error) {
	files := make([]string, len(n.Result.Paths))
	for i, file := range n.Result.Paths {
		files[i] = path.Base(file)
	}

	return notification.Messages{Mail: mail.Message{
		Subject: lang.Get(ctx, ":app: Backup completed", "app", config.From(ctx).App.Name),
		View:    viewNamespace + "::backup-succeeded",
		Data: struct {
			Disk  string
			Size  string
			Files []string
		}{n.Result.Disk, number.FileSize(n.Result.Size), files},
	}}, nil
}

type BackupFailedNotification struct {
	Error string
}

func (n BackupFailedNotification) Messages(ctx context.Context, _ notification.Routes) (notification.Messages, error) {
	return notification.Messages{Mail: mail.Message{
		Subject: lang.Get(ctx, ":app: Backup failed", "app", config.From(ctx).App.Name),
		View:    viewNamespace + "::backup-failed",
		Data:    n,
	}}, nil
}

func notify(ctx context.Context, message notification.Notification[notification.Routes], emails []string) error {
	var failures []error
	for _, email := range emails {
		failures = append(failures, notification.Send(ctx, message, notification.Routes{"mail": mail.Addr(email)}))
	}

	return errors.Join(failures...)
}
