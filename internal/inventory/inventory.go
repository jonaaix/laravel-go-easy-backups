package inventory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"go.laravel.com/storage"
	"go.laravel.com/task"
)

const concurrentLookups = 8

var extensions = []string{".zip", ".tar", ".gz", ".zst", ".sql"}

type Entry struct {
	Path         string
	Size         int64
	LastModified time.Time
}

func (e Entry) Filename() string {
	return path.Base(e.Path)
}

func IsBackup(name string) bool {
	return slices.Contains(extensions, path.Ext(name))
}

func List(ctx context.Context, disk, directory string, recursive bool) ([]Entry, error) {
	files := storage.Use(disk).Files
	if recursive {
		files = storage.Use(disk).AllFiles
	}

	var paths []string
	for file, err := range files(ctx, directory) {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("the backups on the disk %q couldn't be listed: %w", disk, err)
		}
		if IsBackup(file) {
			paths = append(paths, file)
		}
	}

	found, err := task.Map(ctx, paths, concurrentLookups, func(ctx context.Context, file string) (*Entry, error) {
		return lookUp(ctx, disk, file)
	})
	if err != nil {
		return nil, fmt.Errorf("the backups on the disk %q couldn't be read: %w", disk, err)
	}

	entries := make([]Entry, 0, len(found))
	for _, entry := range found {
		if entry != nil {
			entries = append(entries, *entry)
		}
	}
	slices.SortFunc(entries, newestFirst)

	return entries, nil
}

func Latest(ctx context.Context, disk, directory string) (Entry, error) {
	entries, err := List(ctx, disk, directory, false)
	if err != nil {
		return Entry{}, err
	}
	if len(entries) == 0 {
		return Entry{}, fmt.Errorf("there is no backup on the disk %q in %q", disk, directory)
	}

	return entries[0], nil
}

func lookUp(ctx context.Context, disk, file string) (*Entry, error) {
	metadata, err := storage.Use(disk).Stat(ctx, file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &Entry{Path: file, Size: metadata.Size, LastModified: metadata.LastModified}, nil
}

func newestFirst(a, b Entry) int {
	return cmp.Or(b.LastModified.Compare(a.LastModified), strings.Compare(b.Path, a.Path))
}
