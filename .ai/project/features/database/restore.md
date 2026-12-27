---
id: database-restore
created: 2026-12-27
tags: [database, restore]
---

# Restoring a database

## What is it for?

It brings a database back to the state of a [backup](backup.md), after data loss or to work with production data elsewhere.

## How does it work?

Someone chooses where to restore from and which backup to use, newest first, or takes the latest one directly. Remote
backups come from the production environment unless another one is named.

Restoring replaces everything: all tables and views are deleted before the import. This has to be confirmed, and the
default answer is no. An unattended restore skips all questions and takes the latest backup.

The backup is downloaded, unpacked and checked before anything is deleted. A damaged backup, or one that doesn't hold
exactly one SQL dump, leaves the database untouched. If the import itself fails, the database stays incomplete and the
failure is announced.

The existing tables can be kept on request, and a downloaded backup can be saved locally for the next restore.

Backups made by the PHP package can be restored.

## Examples

- A developer restores the latest production backup into a local database and saves a copy for next time.
- An upload was cut off. Restoring it fails, and the current data is still there.
