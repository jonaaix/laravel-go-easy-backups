package easybackups

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/jonaaix/laravel-go-easy-backups/internal/database"
)

func (r backupRun) describe(ctx context.Context) error {
	if err := r.validate(ctx); err != nil {
		return err
	}
	r.feedback.Warn("Dry run: nothing is dumped, stored or deleted.")

	folder := filesFolder
	for _, name := range r.Databases {
		connection, err := database.Resolve(ctx, name)
		if err != nil {
			return err
		}
		folder = connection.Driver
		r.feedback.Step(fmt.Sprintf("Would dump the database %q:", connection.Name))
		for _, command := range connection.DescribeDump(r.tables()) {
			r.feedback.Info(command)
		}
	}
	if columns := r.obfuscatedColumns(); len(columns) > 0 {
		r.feedback.Step("Would obfuscate " + strings.Join(columns, ", "))
	}
	for _, source := range append(r.Files, r.Directories...) {
		r.feedback.Step("Would back up " + source)
	}
	switch {
	case r.Encrypted:
		r.feedback.Step("Would compress and encrypt as zip")
	case r.Compress:
		r.feedback.Step("Would compress")
	}

	if r.Disk != "" {
		r.feedback.Step(fmt.Sprintf("Would upload to the disk %q in %s", r.Disk, r.remoteDirectory(ctx, folder)))
		r.describeRetention("remote", r.MaxRemoteBackups, r.MaxRemoteDays)
	}
	if r.Disk == "" || r.KeepLocal {
		r.feedback.Step(fmt.Sprintf("Would keep the backup on the disk %q in %s", r.storage.LocalDisk, r.LocalDirectory))
		r.describeRetention("local", r.MaxLocalBackups, r.MaxLocalDays)
	}

	return nil
}

func (r backupRun) describeRetention(place string, backups, days int) {
	var limits []string
	if backups > 0 {
		limits = append(limits, fmt.Sprintf("keep the last %d", backups))
	}
	if days > 0 {
		limits = append(limits, fmt.Sprintf("delete those older than %d days", days))
	}
	r.feedback.Info(fmt.Sprintf("Old %s backups: %s", place, cmp.Or(strings.Join(limits, ", "), "keep all")))
}
