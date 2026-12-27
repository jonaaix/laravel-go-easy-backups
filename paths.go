package easybackups

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/storage"
	"go.laravel.com/str"
)

const timestampLayout = "2006-01-02_15-04-05"

type remoteLocation struct {
	base        string
	folder      string
	custom      string
	environment string
	prefixed    bool
}

func (l remoteLocation) directory() string {
	directory := cmp.Or(l.custom, path.Join(l.base, l.folder))
	if l.prefixed {
		directory = path.Join(l.environment, directory)
	}

	return strings.Trim(path.Clean(directory), "/")
}

func databaseRemoteDirectory(ctx context.Context, driver, environment string) string {
	cfg := From(ctx).config

	return remoteLocation{
		base:        cfg.Database.RemotePath,
		folder:      driver,
		environment: cmp.Or(environment, string(config.From(ctx).App.Env)),
		prefixed:    cfg.PrefixEnv,
	}.directory()
}

func dumpFilename(ctx context.Context, connection, name string) string {
	filename := "db-dump_" + connection + "_" + date.Now(ctx).UTC().Format(timestampLayout)
	if suffix := str.Slug(str.Snake(name)); suffix != "" {
		filename += "_" + suffix
	}

	return filename + ".sql"
}

func requireDisk(ctx context.Context, name string) error {
	if _, ok := config.From(ctx).Filesystems.Disks[name]; !ok {
		return fmt.Errorf("the disk %q isn't configured", name)
	}

	return nil
}

func makeTempDirectory(ctx context.Context, custom string) (string, error) {
	parent := custom
	if parent == "" {
		cfg := From(ctx).config
		var err error
		parent, err = storage.Use(cfg.Database.LocalDisk).Path(ctx, cfg.TempPath)
		if errors.Is(err, errors.ErrUnsupported) {
			parent, err = os.TempDir(), nil
		}
		if err != nil {
			return "", fmt.Errorf("the temporary directory isn't valid: %w", err)
		}
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", fmt.Errorf("the temporary directory couldn't be created: %w", err)
	}

	return os.MkdirTemp(parent, "backup-*")
}

func moveToDisk(ctx context.Context, source, disk, target string) error {
	destination, err := storage.Use(disk).Path(ctx, target)
	if err == nil {
		if err := storage.Use(disk).MakeDirectory(ctx, path.Dir(target)); err != nil {
			return err
		}
		if os.Rename(source, destination) == nil {
			return nil
		}
	}
	if err := copyToDisk(ctx, source, disk, target); err != nil {
		return err
	}

	return os.Remove(source)
}

func copyToDisk(ctx context.Context, source, disk, target string) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()

	if err := storage.Use(disk).WriteStream(ctx, target, file); err != nil {
		return fmt.Errorf("the backup couldn't be stored on the disk %q: %w", disk, err)
	}

	return nil
}

func copyBetweenDisks(ctx context.Context, from, source, to, target string) error {
	contents, err := storage.Use(from).ReadStream(ctx, source)
	if err != nil {
		return err
	}
	defer contents.Close()

	if err := storage.Use(to).WriteStream(ctx, target, contents); err != nil {
		return fmt.Errorf("the backup couldn't be stored on the disk %q: %w", to, err)
	}

	return nil
}

func downloadFromDisk(ctx context.Context, disk, source, directory string) (string, error) {
	contents, err := storage.Use(disk).ReadStream(ctx, source)
	if err != nil {
		return "", fmt.Errorf("the backup couldn't be read from the disk %q: %w", disk, err)
	}
	defer contents.Close()

	target := filepath.Join(directory, path.Base(source))
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(file, contents)
	if err := errors.Join(err, file.Close()); err != nil {
		return "", fmt.Errorf("the backup couldn't be downloaded from the disk %q: %w", disk, err)
	}

	return target, nil
}
