---
id: database-backup
created: 2026-12-27
tags: [database, backup, retention, encryption, obfuscation, notifications]
---

# Backing up a database

## What is it for?

An application keeps recent copies of its database, so it can recover from a mistake or a lost server. Backups run
unattended, and a failed one never goes unnoticed.

## How does it work?

A backup is a complete SQL dump of one database, taken without locking the application out. It can be compressed.

It is first stored in the local backup directory and then uploaded to the remote disk. The local copy is deleted after the
upload unless it should be kept. A local-only backup skips the upload. If the upload fails, the local copy stays.

Remote backups are grouped by environment and database type, in the same place and under the same names as in the PHP
package. Both packages can therefore work with one set of backups.

### Leaving out tables

Tables can be left out completely, or backed up without their rows.

### Hiding personal data

Chosen columns can be replaced with made-up values in the backup. The database itself stays unchanged. Empty values stay
empty. A table or column that doesn't exist makes the backup fail, so real data never slips through because of a typo.

### Encryption

With a password, the backup is an AES-256 encrypted zip file, which common programs and the PHP package can open. It is
read back before it counts as a success.

### Deleting old backups

Backups can expire by age, by number, or both. Age counts first, then the number applies to what is left. Local and remote
limits are independent. Only backup files directly in the backup directory are affected. Old backups are deleted only after
the new one is safely stored, so a failing backup never costs an older one.

### Success and failure

Every success and every failure is announced to the application, including failures from a wrong configuration. The
application decides how to react. Chosen people can also be told by email.

### Steps before and after

The application can run a step of its own before the backup and one after it is stored. If the first one fails, there is
no backup. If the second one fails, the backup stays, and the failure is announced.

### Queue and dry run

A backup can run in the queue unless it carries functions of the application. A dry run shows what would happen without
storing, sending or deleting anything.

### Credentials

Database credentials never appear in the process list, in logs or in error messages. Backups and temporary files are
readable only by the application's user, and temporary files are removed whether the backup succeeds or fails.

## Examples

- Every night a compressed backup is uploaded and backups older than 30 days are deleted. One night the database is
  unreachable: the failure is announced and all existing backups stay.
- `easy-backups:db:create --local --compress --max-local-days=14` keeps two weeks of backups on the server itself.
