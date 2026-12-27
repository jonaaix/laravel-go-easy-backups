---
id: backup-status
created: 2026-12-27
tags: [monitoring, backup, retention]
---

# Looking after backups

## What is it for?

Someone can tell at a glance whether backups run as they should, and tidy up by hand.

## How does it work?

### Status

The status covers the local and the remote database backups: the latest ones, the usual interval between them, the
expected growth, what the next clean-up would delete and when the next backup is scheduled. Limits for the clean-up
preview come from the scheduled command unless someone names others.

It warns when a place has no backups or can't be read, when a gap is at least twice the usual interval, when the latest
backup is smaller than three quarters or larger than twice the usual size, and when no backup is scheduled. The status
only informs. It never fails because of a warning.

### List

All database backups of one place, newest first, with size, age and format.

### Deleting by hand

Chosen backups are deleted after a confirmation, and the default answer is no. Remote backups can only be deleted in
production, because other environments may share the disk with it.

## Examples

- Backups usually run daily, but there is a gap of three days. The status names the gap.
- The latest backup has a tenth of the usual size. The status warns that it is unexpectedly small.
