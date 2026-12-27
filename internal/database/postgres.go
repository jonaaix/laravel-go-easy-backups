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
	"strings"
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
	return []string{"pg_dump " + strings.Join(postgresDumpArguments(tables), " ")}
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
	if err := session.program("pg_dump", postgresDumpArguments(tables)...).writeTo(ctx, file); err != nil {
		return errors.Join(err, file.Close())
	}

	return errors.Join(requireContents(file), file.Close())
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
