package easybackups

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"

	"go.laravel.com/event"

	"github.com/jonaaix/laravel-go-easy-backups/internal/archive"
	"github.com/jonaaix/laravel-go-easy-backups/internal/database"
	"github.com/jonaaix/laravel-go-easy-backups/internal/inventory"
)

type RestoreConfig struct {
	Database   string
	Disk       string
	Directory  string
	Path       string
	Latest     bool
	Wipe       bool
	SaveCopyTo string
}

type Restore struct {
	config   RestoreConfig
	password string
	queue    queueTarget
	feedback Feedback
}

func RestoreDatabase(connection string) *Restore {
	return &Restore{config: RestoreConfig{Database: connection, Wipe: true}, feedback: silentFeedback{}}
}

func (r *Restore) FromDisk(disk string) *Restore {
	r.config.Disk = disk
	return r
}

func (r *Restore) FromDir(directory string) *Restore {
	r.config.Directory = directory
	return r
}

func (r *Restore) FromPath(path string) *Restore {
	r.config.Path = path
	return r
}

func (r *Restore) Latest() *Restore {
	r.config.Latest = true
	return r
}

func (r *Restore) WithPassword(password string) *Restore {
	r.password = password
	return r
}

func (r *Restore) DisableWipe() *Restore {
	r.config.Wipe = false
	return r
}

func (r *Restore) SaveCopyTo(disk string) *Restore {
	r.config.SaveCopyTo = disk
	return r
}

func (r *Restore) ReportTo(feedback Feedback) *Restore {
	r.feedback = feedback
	return r
}

func (r *Restore) Run(ctx context.Context) error {
	settings := From(ctx).config
	run := restoreRun{RestoreConfig: r.config, password: cmp.Or(r.password, settings.Password), feedback: r.feedback}
	run.Disk = cmp.Or(run.Disk, settings.Database.RemoteDisk)

	if err := run.execute(ctx); err != nil {
		return errors.Join(err, event.Dispatch(context.WithoutCancel(ctx), RestoreFailed{Restore: run.RestoreConfig, Err: err}))
	}
	r.feedback.Success("Restore completed.")

	return event.Dispatch(ctx, RestoreSucceeded{Disk: run.Disk, Path: run.Path, Database: run.Database})
}

type restoreRun struct {
	RestoreConfig
	password string
	feedback Feedback
}

func (r *restoreRun) execute(ctx context.Context) error {
	connection, err := database.Resolve(ctx, r.Database)
	if err != nil {
		return err
	}
	r.Database = connection.Name
	if err := r.locate(ctx, connection); err != nil {
		return err
	}

	directory, err := makeTempDirectory(ctx, "")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)

	r.feedback.Step(fmt.Sprintf("Downloading %s from the disk %q...", path.Base(r.Path), r.Disk))
	file, err := downloadFromDisk(ctx, r.Disk, r.Path, directory)
	if err != nil {
		return err
	}
	if r.SaveCopyTo != "" {
		r.feedback.Info(fmt.Sprintf("Saving a copy to the disk %q...", r.SaveCopyTo))
		copyPath := path.Join(From(ctx).config.Database.LocalPath, path.Base(r.Path))
		if err := copyToDisk(ctx, file, r.SaveCopyTo, copyPath); err != nil {
			return err
		}
	}

	r.feedback.Step("Unpacking...")
	dump, err := archive.ExtractDump(ctx, file, directory, r.password)
	if err != nil {
		return err
	}
	if err := requireDump(dump); err != nil {
		return err
	}

	if r.Wipe {
		r.feedback.Warn(fmt.Sprintf("Emptying the database %q...", connection.Name))
		if err := connection.Wipe(ctx); err != nil {
			return err
		}
	}

	r.feedback.Step(fmt.Sprintf("Importing into the database %q...", connection.Name))

	return connection.Import(ctx, dump)
}

func (r *restoreRun) locate(ctx context.Context, connection *database.Connection) error {
	if err := requireDisk(ctx, r.Disk); err != nil {
		return err
	}
	if r.SaveCopyTo != "" {
		if err := requireDisk(ctx, r.SaveCopyTo); err != nil {
			return err
		}
	}
	if !r.Latest {
		if r.Path == "" {
			return errors.New("choose a backup with FromPath or Latest")
		}

		return nil
	}

	r.Directory = cmp.Or(r.Directory, databaseRemoteDirectory(ctx, connection.Driver, ""))
	latest, err := inventory.Latest(ctx, r.Disk, r.Directory)
	r.Path = latest.Path

	return err
}

func requireDump(file string) error {
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("the backup's SQL file is empty")
	}

	return nil
}
