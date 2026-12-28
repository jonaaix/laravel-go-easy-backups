<p align="center">
  <a href="https://github.com/jonaaix/laravel-go-easy-backups">
    <img src="https://raw.githubusercontent.com/jonaaix/laravel-go-easy-backups/main/art/logo.svg" alt="Laravel Go Easy Backups Logo" width="120">
  </a>
</p>

<h1 align="center">Laravel Go Easy Backups</h1>

<p align="center">
Fluent, flexible database and file backups for <a href="https://go.laravel.com">Laravel for Go</a>.
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/jonaaix/laravel-go-easy-backups"><img src="https://img.shields.io/github/v/tag/jonaaix/laravel-go-easy-backups.svg?sort=semver&label=version&style=flat-square" alt="Latest Version"></a>
  <a href="https://github.com/jonaaix/laravel-go-easy-backups/actions/workflows/tests.yml"><img src="https://img.shields.io/github/actions/workflow/status/jonaaix/laravel-go-easy-backups/tests.yml?branch=main&label=tests&style=flat-square" alt="GitHub Actions"></a>
  <a href="https://github.com/jonaaix/laravel-go-easy-backups/blob/main/LICENSE.md"><img src="https://img.shields.io/github/license/jonaaix/laravel-go-easy-backups.svg?style=flat-square" alt="License"></a>
</p>

---

The Go counterpart of [jonaaix/laravel-easy-backups](https://github.com/jonaaix/laravel-easy-backups).

- Backs up MariaDB, MySQL, PostgreSQL and SQLite databases, and files
- Stores backups on a local disk, a remote disk, or both, and deletes old ones by age or number
- Compresses backups and encrypts them with AES-256
- Replaces personal data in a backup with made-up values
- Tells you about every success and every failure, by event and by email
- Restores its own backups and those of the PHP package
- Keeps database credentials out of the process list, logs and error messages

## Installation

```shell
go get github.com/jonaaix/laravel-go-easy-backups
```

The database's command-line programs have to be installed where the application runs:

| Connection | Programs |
| --- | --- |
| `mariadb://` | `mariadb-dump`, `mariadb` |
| `mysql://` | `mysqldump`, `mysql` |
| `postgres://` | `pg_dump`, `psql` |
| `sqlite:` | `sqlite3` |

On Alpine Linux, MariaDB's programs need the package `mariadb-connector-c` to log in to MySQL 8.

## Setup

Install the package in `bootstrap/app.go` and define the disk that stores your remote backups:

```go
import easybackups "github.com/jonaaix/laravel-go-easy-backups"

laravel.Options{
	Packages: []laravel.Package{
		easybackups.New(),
	},
	Configure: func(cfg *config.Config, env *config.Env) {
		cfg.Filesystems.Disks["backup"] = config.S3Disk{
			Bucket:   env.String("BACKUP_BUCKET", ""),
			Region:   env.String("BACKUP_REGION", ""),
			Endpoint: env.String("BACKUP_ENDPOINT", ""),
			Credentials: config.AWSCredentials{
				AccessKeyID:     env.String("BACKUP_ACCESS_KEY_ID", ""),
				SecretAccessKey: env.String("BACKUP_SECRET_ACCESS_KEY", ""),
			},
		}
	},
}
```

Without a remote disk, pass `--local` to the commands.

## Creating backups

```shell
go run . easy-backups
go run . easy-backups:db:create
go run . easy-backups:db:create --local --compress --max-local-days=14
```

`easy-backups` asks for everything step by step, for backups and for restores.

| Option | Purpose |
| --- | --- |
| `--of-database=` | Connection to back up, the application's default unless set |
| `--to-disk=` | Disk to store the backup on |
| `--local` | Store the backup only locally |
| `--keep-local` | Keep the local copy after the upload |
| `--compress` | Compress the backup |
| `--name=` | Suffix for the filename |
| `--max-remote-backups=`, `--max-local-backups=` | Keep only the last N backups |
| `--max-remote-days=`, `--max-local-days=` | Delete backups older than N days |
| `--exclude-tables=` | Tables to leave out, separated by commas |
| `--exclude-table-data=` | Tables to back up without their rows |
| `--password=` | Encrypt the backup. The password shows up in the process list; `EASY_BACKUPS_PASSWORD` doesn't |
| `--notify-mail-success=`, `--notify-mail-failure=` | Email addresses to notify, separated by commas |
| `--dry-run` | Show what would happen without doing it |

Compressed backups are `.tar.zst` files.

Limits apply to every backup in the directory. Old backups are only deleted after the new one is stored.

The same in code:

```go
result, err := easybackups.Database("").
	SaveTo("backup").
	Compress().
	MaxRemoteDays(30).
	Run(ctx)
```

`""` stands for the default connection.

### Every night

```go
func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("easy-backups:db:create --compress --max-remote-days=30").
		DailyAt("02:00").
		WithoutOverlapping()
}
```

Times are in UTC.

### Files

```go
result, err := easybackups.Files().
	IncludeStorage().
	IncludeDirectories("public/uploads").
	IncludeFiles(".env", "config/*.json").
	MaxRemoteBackups(10).
	Run(ctx)
```

`IncludeStorage()` stands for `storage/app`, and `IncludeEnv()` for `.env`. Paths start at the application's directory. A file or directory that doesn't exist is an error. The package leaves its own backups out.

File backups are unpacked by hand, with `tar` and `zstd`, or any program that opens AES-encrypted zip files.

### Encryption

```go
easybackups.Database("").EncryptWithPassword(password)
```

With a password, a backup is an AES-256 encrypted `.zip`. `EASY_BACKUPS_PASSWORD` encrypts every backup and is used for restores as well. The names of the files inside stay readable. Without the password, a backup is lost.

### Obfuscation

```go
easybackups.Database("").
	Obfuscate("users.email", func(faker *factory.Faker, row easybackups.Row) any {
		return "user" + row["id"] + "@example.com"
	}).
	Obfuscate("users.name", func(faker *factory.Faker, row easybackups.Row) any {
		return faker.Name()
	})
```

The backup holds the new values; the database stays unchanged. `row` holds the original values as text, without columns that are `NULL`. `NULL` stays `NULL`. A column with a unique index needs unique values.

### Steps before and after

```go
easybackups.Database("").
	Before(func(ctx context.Context) error { return pauseImports(ctx) }).
	After(func(ctx context.Context) error { return resumeImports(ctx) })
```

An error before the backup stops it. `After` runs only when the backup is stored.

### In the queue

```go
err := easybackups.Database("").Compress().OnQueue("backups").Queue(ctx)
```

`RestoreDatabase("").Latest().Queue(ctx)` does the same for a restore. A queued backup can't carry functions, so `Before`, `After` and `Obfuscate` need a job of your own that calls `Run`. A job may take two hours unless `EASY_BACKUPS_JOB_TIMEOUT` says otherwise.

## Looking after backups

```shell
go run . easy-backups:status
go run . easy-backups:db:list --local --limit=50
go run . easy-backups:db:manage
```

- `easy-backups:status` shows the latest backups, gaps between them, unusual sizes, the expected growth, what the next clean-up deletes, and the schedule. Limits come from the scheduled command, or from the same `--max-…` options.
- `easy-backups:db:list` accepts `--disk=`, `--path=`, `--local`, `--limit=` and `--recursive`.
- `easy-backups:db:manage` deletes the backups you choose. Remote backups can only be deleted in production.

## Restoring backups

> **Restoring deletes every table and view in the target database first.**

```shell
go run . easy-backups:db:restore
go run . easy-backups:db:restore --local --latest
```

The command asks for the source and the backup, and for a confirmation. `easy-backups:db:import` is an alias.

| Option | Purpose |
| --- | --- |
| `--to-database=` | Connection to restore to |
| `--from-disk=` | Disk to restore from |
| `--source-env=` | Environment whose remote backups to use, `production` unless set |
| `--local` | Restore from the local disk |
| `--latest` | Take the latest backup |
| `--password=` | Password of an encrypted backup |
| `--force` | Take the latest backup and ask nothing |

A backup is unpacked and checked before the database is emptied, so a damaged file leaves your data untouched. If the import itself fails, the database stays incomplete.

In code, nothing is asked:

```go
err := easybackups.RestoreDatabase("").FromDisk("backup").Latest().Run(ctx)
```

`DisableWipe()` keeps the existing tables, and `SaveCopyTo("local")` keeps a copy of the downloaded backup.

## Notifications and events

```go
easybackups.Database("").
	NotifyOnSuccess("ops@example.com").
	NotifyOnFailure("ops@example.com", "me@example.com")
```

Emails go out through the application's mailer. For everything else, listen to an event:

| Event | Fields |
| --- | --- |
| `BackupSucceeded` | `Disk`, `Path`, `Paths`, `Size` |
| `BackupFailed` | `Backup`, `Err` |
| `BackupInvalid` | `Disk`, `Path`, `Reason` |
| `CleanupSucceeded` | `Disk`, `Path`, `Deleted` |
| `RestoreSucceeded` | `Disk`, `Path`, `Database` |
| `RestoreFailed` | `Restore`, `Err` |

`BackupInvalid` means that a new encrypted backup couldn't be read back. `BackupFailed` follows.

```go
var All = []laravel.Listener{
	laravel.Listen(ReportFailedBackup),
}

func ReportFailedBackup(ctx context.Context, e easybackups.BackupFailed) error {
	slog.ErrorContext(ctx, "The database backup failed", "error", e.Err)

	return nil
}
```

## Settings

| Variable | Default |
| --- | --- |
| `EASY_BACKUPS_DB_LOCAL_DISK` | `local` |
| `EASY_BACKUPS_DB_LOCAL_PATH` | `easy-backups/database` |
| `EASY_BACKUPS_DB_REMOTE_DISK` | `backup` |
| `EASY_BACKUPS_DB_REMOTE_PATH` | `db-backups` |
| `EASY_BACKUPS_DB_EXCLUDE_TABLES` | |
| `EASY_BACKUPS_DB_EXCLUDE_TABLE_DATA` | |
| `EASY_BACKUPS_FILES_LOCAL_DISK` | `local` |
| `EASY_BACKUPS_FILES_LOCAL_PATH` | `easy-backups/files` |
| `EASY_BACKUPS_FILES_REMOTE_DISK` | `backup` |
| `EASY_BACKUPS_FILES_REMOTE_PATH` | `file-backups` |
| `EASY_BACKUPS_PASSWORD` | |
| `EASY_BACKUPS_PREFIX_ENV` | `true` |
| `EASY_BACKUPS_JOB_TIMEOUT` | `2h` |
| `EASY_BACKUPS_TEMP_PATH` | `easy-backups/tmp` |

They can also be set in code:

```go
easybackups.New(func(cfg *easybackups.Config) {
	cfg.Database.ExcludeTableData = []string{"sessions"}
})
```

Remote backups are stored in `{environment}/{path}/{driver}`, for example `production/db-backups/mariadb`.

## Coming from the PHP package

Filenames, directories and options are the same, so `easy-backups:db:restore` finds existing backups. `.sql`, `.tar`, `.tar.gz`, `.tar.zst` and `.zip` backups can be restored. Encrypted `.zip` backups need the same password.

The other way round, the PHP package restores backups of this one. It needs the program `zstd` for compressed backups.

What is different:

- Compressed backups are always `.tar.zst`, and no program is needed for them.
- Settings come from the environment or from code instead of `config/easy-backups.php`.
- The default connection has no name in Laravel for Go, so its driver takes that place in the filename.
- Timestamps in filenames are in UTC.
- `BackupFailed` is also dispatched for a wrong configuration, such as an unknown disk.
- `setLocalStorageDir` takes a directory on the local disk instead of an absolute path.
- Hooks and obfuscation are Go functions. `Obfuscate` takes one column at a time, and a backup with functions can't be queued.
- A missing file or directory fails a file backup instead of being skipped. Names in the archive start at the application's directory.
- Emptying a MySQL or PostgreSQL database removes its views as well.
- An SQLite database is emptied in place instead of being replaced.
- PostgreSQL backups leave out owners and privileges, and an error in `psql` fails the restore.
- The setting `mariadb.use_parallel` is gone, because `mariadb-dump` ignores it for backups of this kind.

## Testing

```shell
EASY_BACKUPS_TEST_MARIADB_URL='mariadb://root:secret@127.0.0.1:3306/' \
EASY_BACKUPS_TEST_MYSQL_URL='mysql://root:secret@127.0.0.1:3307/' \
EASY_BACKUPS_TEST_POSTGRES_URL='postgres://postgres:secret@127.0.0.1:5432/' \
go test ./...
```

The tests create databases of their own, named `easy_backups_test_…`, and drop them afterwards. On MySQL and MariaDB they also change the global setting `log_bin_trust_function_creators`, so use throwaway servers. Without a variable, the tests for that database are skipped.

## License

[MIT](LICENSE.md)
