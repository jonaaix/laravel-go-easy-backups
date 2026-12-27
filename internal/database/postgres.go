package database

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/db"
)

type postgresClient struct{}

const postgresService = "easy_backups"

var (
	postgresFileOptions = []string{"sslmode", "sslrootcert", "sslcert", "sslkey"}
	plainTableName      = regexp.MustCompile(`^\w+$`)
	postgresError       = regexp.MustCompile(`:(?:  ([0-9A-Z]{5})| error): (.*)`)
	harmlessErrors      = regexp.MustCompile(`^(invalid command \\(un)?restrict.*|role ".*" does not exist|unrecognized configuration parameter "transaction_timeout"|must be owner of (extension|schema) .*)$`)
)

func (postgresClient) describe(_ *Connection, tables Tables) []string {
	command := "pg_dump " + strings.Join(postgresDumpArguments(tables), " ")
	if len(tables.Obfuscated) == 0 {
		return []string{command}
	}
	for _, table := range tables.Obfuscated.Tables() {
		command += " --exclude-table-data=" + tablePattern(table)
	}

	return []string{command + postgresRowsBefore, command + postgresRowsAfter}
}

func (postgresClient) dump(ctx context.Context, c *Connection, path string, tables Tables) error {
	session, err := openPostgresSession(ctx, c)
	if err != nil {
		return err
	}
	defer session.close()

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	dump := func(args ...string) error { return session.program("pg_dump", args...).writeTo(ctx, file) }
	if len(tables.Obfuscated) > 0 {
		err = dumpObfuscatedPostgres(ctx, c, file, tables, dump)
	} else {
		err = dump(postgresDumpArguments(tables)...)
	}
	if err != nil {
		return errors.Join(err, file.Close())
	}

	return errors.Join(requireContents(file), file.Close())
}

const (
	postgresRowsBefore = " --section=pre-data --section=data"
	postgresRowsAfter  = " --section=post-data"
	// The first half can't replace existing tables while their foreign keys stand.
	postgresForeignKeys = `select format('alter table if exists %s drop constraint if exists %I;', conrelid::regclass, conname) from pg_constraint where contype = 'f' and conparentid = 0`
)

func dumpObfuscatedPostgres(ctx context.Context, c *Connection, file io.Writer, tables Tables, dump func(args ...string) error) error {
	reader, err := c.openRows(ctx, postgresRows, db.Postgres)
	if err != nil {
		return err
	}
	defer reader.close()

	whole := map[string]bool{}
	reader.source = func(table string) string {
		if whole[table] {
			return table
		}

		return "only " + table
	}
	arguments := postgresDumpArguments(tables)
	for _, table := range tables.Obfuscated.Tables() {
		target, err := reader.target(ctx, table)
		if err != nil {
			return err
		}
		partitioned, err := reader.value(ctx, "select relkind = 'p' from pg_class where oid = to_regclass($1)", target)
		if err != nil {
			return err
		}
		option := "--exclude-table-data="
		if partitioned == "true" {
			whole[target] = true
			option = "--exclude-table-data-and-children="
		}
		arguments = append(arguments, option+target)
	}
	foreignKeys, err := reader.value(ctx, "select coalesce(string_agg(statement, E'\n'), '') from ("+postgresForeignKeys+") keys (statement)")
	if err != nil {
		return err
	}
	snapshot, err := reader.value(ctx, "select pg_export_snapshot()")
	if err != nil {
		return err
	}
	arguments = append(arguments, "--snapshot="+snapshot)

	if _, err := io.WriteString(file, foreignKeys+"\n"); err != nil {
		return err
	}
	if err := dump(append(slices.Clone(arguments), strings.Fields(postgresRowsBefore)...)...); err != nil {
		return err
	}
	if err := reader.writeAll(ctx, file, tables.Obfuscated); err != nil {
		return err
	}

	return dump(append(arguments, strings.Fields(postgresRowsAfter)...)...)
}

func (postgresClient) wipe(ctx context.Context, c *Connection) error {
	return c.dropAllTables(ctx)
}

func (postgresClient) load(ctx context.Context, c *Connection, path string) error {
	session, err := openPostgresSession(ctx, c)
	if err != nil {
		return err
	}
	defer session.close()

	var failures postgresFailures
	load := session.program("psql", "--no-psqlrc", "--quiet", "--output="+os.DevNull, "--set=VERBOSITY=verbose", "--file="+path)
	load.errors = &failures
	if err := load.execute(ctx); err != nil {
		return err
	}

	return session.login.redactNonNil(failures.err())
}

func postgresDumpArguments(tables Tables) []string {
	arguments := []string{"--clean", "--if-exists", "--no-owner", "--no-privileges"}
	for _, table := range tables.Excluded {
		arguments = append(arguments, "--exclude-table="+tablePattern(table))
	}
	for _, table := range tables.StructureOnly {
		arguments = append(arguments, "--exclude-table-data="+tablePattern(table))
	}

	return arguments
}

func tablePattern(table string) string {
	if plainTableName.MatchString(table) {
		return `"` + table + `"`
	}

	return table
}

type postgresSession struct {
	login     login
	directory string
}

func openPostgresSession(ctx context.Context, c *Connection) (*postgresSession, error) {
	login, err := c.login(ctx)
	if err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "easy-backups-*")
	if err != nil {
		return nil, err
	}

	session := &postgresSession{login: login, directory: directory}
	service := fmt.Sprintf("[%s]\nhost=%s\nport=%s\nuser=%s\ndbname=%s\npassfile=%s\n",
		postgresService, login.host, login.port, login.user, login.database, session.passwordFile())
	for _, option := range postgresFileOptions {
		if value := c.url.Query().Get(option); value != "" {
			service += option + "=" + value + "\n"
		}
	}
	password := "*:*:*:*:" + strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(login.password) + "\n"
	if err := errors.Join(
		os.WriteFile(session.serviceFile(), []byte(service), 0o600),
		os.WriteFile(session.passwordFile(), []byte(password), 0o600),
	); err != nil {
		session.close()

		return nil, err
	}

	return session, nil
}

func (s *postgresSession) serviceFile() string {
	return filepath.Join(s.directory, "service.conf")
}

func (s *postgresSession) passwordFile() string {
	return filepath.Join(s.directory, "password")
}

func (s *postgresSession) program(name string, args ...string) program {
	return program{
		login: s.login,
		name:  name,
		args:  append(args, "--no-password"),
		env:   map[string]string{"PGSERVICEFILE": s.serviceFile(), "PGSERVICE": postgresService, "LC_ALL": "C"},
	}
}

func (s *postgresSession) close() {
	_ = os.RemoveAll(s.directory)
}

type postgresFailures struct {
	line  []byte
	first string
	count int
}

var _ io.Writer = (*postgresFailures)(nil)

func (f *postgresFailures) Write(p []byte) (int, error) {
	f.line = append(f.line, p...)
	for {
		line, rest, ended := bytes.Cut(f.line, []byte("\n"))
		if !ended {
			return len(p), nil
		}
		f.inspect(string(line))
		f.line = rest
	}
}

func (f *postgresFailures) inspect(line string) {
	match := postgresError.FindStringSubmatch(line)
	if match == nil || strings.HasPrefix(match[1], "00") || strings.HasPrefix(match[1], "01") || strings.HasPrefix(match[1], "02") {
		return
	}
	if harmlessErrors.MatchString(match[2]) {
		return
	}
	if f.count++; f.count == 1 {
		f.first = match[2]
	}
}

func (f *postgresFailures) err() error {
	if f.count == 0 {
		return nil
	}

	return fmt.Errorf("psql reported %d error(s), the first one is: %s", f.count, f.first)
}
