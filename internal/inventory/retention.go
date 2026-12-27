package inventory

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/storage"
)

type Retention struct {
	Backups int
	Days    int
}

func (r Retention) Enabled() bool {
	return r.Backups > 0 || r.Days > 0
}

func (r Retention) Expired(newestFirst []Entry, now time.Time) []Entry {
	var expired []Entry
	oldest := now.AddDate(0, 0, -r.Days)
	kept := 0
	for _, entry := range newestFirst {
		// A disk that reports no date gives no reason to delete the backup.
		if entry.LastModified.IsZero() {
			continue
		}

		tooOld := r.Days > 0 && entry.LastModified.Before(oldest)
		tooMany := r.Backups > 0 && kept >= r.Backups
		if tooOld || tooMany {
			expired = append(expired, entry)
			continue
		}
		kept++
	}

	return expired
}

func (r Retention) Apply(ctx context.Context, disk, directory string) (deleted int, err error) {
	if !r.Enabled() {
		return 0, nil
	}

	entries, err := List(ctx, disk, directory, false)
	if err != nil {
		return 0, err
	}
	expired := r.Expired(entries, date.Now(ctx))
	if len(expired) == 0 {
		return 0, nil
	}

	paths := make([]string, len(expired))
	for i, entry := range expired {
		paths[i] = entry.Path
	}
	if err := storage.Use(disk).DeleteMany(ctx, paths); err != nil {
		return 0, fmt.Errorf("old backups on the disk %q couldn't be deleted: %w", disk, err)
	}

	return len(paths), nil
}
