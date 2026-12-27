package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
)

type sqliteClient struct{}

const (
	sqliteProgram     = "sqlite3"
	sqliteWaitForLock = ".timeout 30000"
	completeSQLiteEnd = "COMMIT;\n"
)

func (sqliteClient) describe(*Connection, Tables) []string {
	return []string{sqliteProgram + " .dump"}
}

func (sqliteClient) dump(ctx context.Context, c *Connection, path string, tables Tables) error {
	source, err := c.sqliteFile(ctx)
	if err != nil {
		return err
	}
	if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the SQLite database %s doesn't exist", source)
	}

	if len(tables.Excluded)+len(tables.StructureOnly) > 0 {
		reduced := path + ".sqlite"
		defer os.Remove(reduced)
		if err := copySQLiteWithout(ctx, source, reduced, tables); err != nil {
			return err
		}
		source = reduced
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := sqlite(source, ".dump").writeTo(ctx, file); err != nil {
		return errors.Join(err, file.Close())
	}

	return errors.Join(requireCompleteSQLiteDump(file), file.Close())
}

// Dropping the tables leaves SQLite's internal sequence table behind, which a dump can't create again.
func (sqliteClient) wipe(ctx context.Context, c *Connection) error {
	target, err := c.sqliteFile(ctx)
	if err != nil {
		return err
	}
	empty, err := os.CreateTemp("", "easy-backups-*.sqlite")
	if err != nil {
		return err
	}
	defer os.Remove(empty.Name())

	return errors.Join(empty.Close(), sqlite(target, `.restore "`+empty.Name()+`"`).execute(ctx))
}

func (sqliteClient) load(ctx context.Context, c *Connection, path string) error {
	target, err := c.sqliteFile(ctx)
	if err != nil {
		return err
	}

	return sqlite(target).readFrom(ctx, path)
}

func sqlite(file string, commands ...string) program {
	return program{name: sqliteProgram, args: append([]string{"-batch", "-bail", "-cmd", sqliteWaitForLock, file}, commands...)}
}

func copySQLiteWithout(ctx context.Context, source, target string, tables Tables) error {
	if err := sqlite(source, "vacuum into '"+strings.ReplaceAll(target, "'", "''")+"'").execute(ctx); err != nil {
		return err
	}

	commands := []string{".dbconfig enable_trigger off", "pragma foreign_keys = off"}
	for _, table := range tables.Excluded {
		commands = append(commands, "drop table if exists "+db.SQLite.Quote(table))
	}
	for _, table := range tables.StructureOnly {
		commands = append(commands, "delete from "+db.SQLite.Quote(table))
	}

	return sqlite(target, commands...).execute(ctx)
}

func requireCompleteSQLiteDump(file *os.File) error {
	end := make([]byte, len(completeSQLiteEnd))
	if _, err := file.Seek(-int64(len(end)), io.SeekEnd); err != nil {
		return errors.New("the dump is empty")
	}
	if _, err := io.ReadFull(file, end); err != nil {
		return err
	}
	if string(end) != completeSQLiteEnd {
		return errors.New("sqlite3 couldn't read the whole database")
	}

	return nil
}

func (c *Connection) sqliteFile(ctx context.Context) (string, error) {
	file, _, _ := strings.Cut(strings.TrimPrefix(c.raw[len(sqliteDriver)+1:], "//"), "?")
	if file == ":memory:" {
		return "", errors.New("an in-memory SQLite database can't be backed up or restored")
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(config.From(ctx).App.BasePath, file)
	}

	return file, nil
}
