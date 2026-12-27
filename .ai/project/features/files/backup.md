---
id: file-backup
created: 2026-12-27
tags: [files, backup, retention]
---

# Backing up files

## What is it for?

Uploads, settings and other files that aren't in the database can be recovered too.

## How does it work?

A file backup holds the chosen files and directories in one compressed archive. Paths are relative to the application,
and so are the names in the archive. A chosen file or directory that doesn't exist makes the backup fail, so a typo never
goes unnoticed. The package's own backups are left out.

Files and databases are backed up separately, each with its own place for local and remote copies. Storing, expiry,
encryption, notifications and steps before and after work as they do for a [database](../database/backup.md).

Nothing restores file backups automatically. They are unpacked by hand with common programs.

## Examples

- The uploads and `.env` are stored on the remote disk every week, and the last ten backups are kept.
- A directory was renamed. The next file backup fails and names the missing directory.
