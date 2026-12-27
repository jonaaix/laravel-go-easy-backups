package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"go.laravel.com/db"
)

type mysqlClient struct{}

func (mysqlClient) describe(c *Connection, tables Tables) []string {
	var commands []string
	structure, triggers := mysqlObfuscatedArguments(c.database(), tables)
	for _, args := range slices.Concat(structure, triggers, mysqlDumpArguments(c.database(), tables)) {
		commands = append(commands, mysqlPrograms[c.Driver].dump+" "+strings.Join(args, " "))
	}

	return commands
}

func (mysqlClient) dump(ctx context.Context, c *Connection, path string, tables Tables) error {
	session, err := openMySQLSession(ctx, c)
	if err != nil {
		return err
	}
	defer session.close()

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	run := func(commands [][]string) error {
		for _, args := range commands {
			if err := session.program(mysqlPrograms[c.Driver].dump, args...).writeTo(ctx, file); err != nil {
				return err
			}
		}

		return nil
	}
	if err := dumpObfuscatedMySQL(ctx, c, file, tables, run); err != nil {
		return errors.Join(err, file.Close())
	}
	if err := run(mysqlDumpArguments(session.login.database, tables)); err != nil {
		return errors.Join(err, file.Close())
	}

	return errors.Join(requireContents(file), file.Close())
}

func dumpObfuscatedMySQL(ctx context.Context, c *Connection, file io.Writer, tables Tables, run func(commands [][]string) error) error {
	if len(tables.Obfuscated) == 0 {
		return nil
	}
	reader, err := c.openRows(ctx, mysqlRows, db.MySQL)
	if err != nil {
		return err
	}
	defer reader.close()
	for _, table := range tables.Obfuscated.Tables() {
		if _, err := reader.target(ctx, table); err != nil {
			return err
		}
	}

	structure, triggers := mysqlObfuscatedArguments(c.database(), tables)
	if err := run(structure); err != nil {
		return err
	}
	if err := reader.writeAll(ctx, file, tables.Obfuscated); err != nil {
		return err
	}

	return run(triggers)
}

func (mysqlClient) wipe(ctx context.Context, c *Connection) error {
	return c.dropAllTables(ctx)
}

func (mysqlClient) load(ctx context.Context, c *Connection, path string) error {
	session, err := openMySQLSession(ctx, c)
	if err != nil {
		return err
	}
	defer session.close()
	if c.Driver == mysqlDriver {
		if err := blankSandboxLine(path); err != nil {
			return err
		}
	}

	return session.program(mysqlPrograms[c.Driver].load, "--database="+session.login.database).readFrom(ctx, path)
}

type mysqlSession struct {
	login   login
	options string
}

func openMySQLSession(ctx context.Context, c *Connection) (*mysqlSession, error) {
	login, err := c.login(ctx)
	if err != nil {
		return nil, err
	}
	options, err := writeMySQLOptions(c.Driver, login, c.url.Query().Get("tls"))
	if err != nil {
		return nil, err
	}

	return &mysqlSession{login: login, options: options}, nil
}

func (s *mysqlSession) program(name string, args ...string) program {
	return program{login: s.login, name: name, args: append([]string{"--defaults-extra-file=" + s.options}, args...)}
}

func (s *mysqlSession) close() {
	_ = os.Remove(s.options)
}

var mysqlPrograms = map[string]struct{ dump, load string }{
	mariadbDriver: {dump: "mariadb-dump", load: "mariadb"},
	mysqlDriver:   {dump: "mysqldump", load: "mysql"},
}

// Triggers would run for every restored row, so they follow after the rows.
func mysqlObfuscatedArguments(database string, tables Tables) (structure, triggers [][]string) {
	if len(tables.Obfuscated) == 0 {
		return nil, nil
	}
	arguments := func(options ...string) [][]string {
		options = append(options, "--skip-comments", "--skip-lock-tables", "--no-data", "--no-tablespaces", "--", database)

		return [][]string{append(options, tables.Obfuscated.Tables()...)}
	}

	return arguments("--skip-triggers"), arguments("--no-create-info")
}

func mysqlDumpArguments(database string, tables Tables) [][]string {
	var dumps [][]string
	// Views in the main dump may need the tables that come without rows, so those go first.
	if len(tables.StructureOnly) > 0 {
		structure := []string{"--skip-comments", "--skip-lock-tables", "--no-data", "--no-tablespaces", "--", database}
		dumps = append(dumps, append(structure, tables.StructureOnly...))
	}

	rows := []string{"--skip-comments", "--skip-lock-tables", "--single-transaction", "--no-tablespaces"}
	for _, table := range slices.Concat(tables.Excluded, tables.StructureOnly, tables.Obfuscated.Tables()) {
		rows = append(rows, "--ignore-table="+database+"."+table)
	}

	return append(dumps, append(rows, "--", database))
}

func writeMySQLOptions(driver string, login login, tls string) (path string, err error) {
	file, err := os.CreateTemp("", "easy-backups-*.cnf")
	if err != nil {
		return "", err
	}

	contents := fmt.Sprintf(`[client]
protocol=tcp
host=%s
port=%s
user=%s
password=%s
default-character-set=utf8mb4
max_allowed_packet=1G
[client-mariadb]
%s
%s`, optionValue(login.host), optionValue(login.port), optionValue(login.user), optionValue(login.password), mariadbTLSOptions(tls), oracleOptions(driver, tls))

	_, err = io.WriteString(file, contents)
	if err := errors.Join(err, file.Close()); err != nil {
		return "", errors.Join(err, os.Remove(file.Name()))
	}

	return file.Name(), nil
}

// MariaDB's client checks certificates by default, while Laravel's connection does so only when the URL asks for it.
func mariadbTLSOptions(tls string) string {
	switch strings.ToLower(tls) {
	case "", "0", "false", "preferred":
		return "skip-ssl-verify-server-cert"
	case "skip-verify":
		return "ssl\nskip-ssl-verify-server-cert"
	default:
		return "ssl\nssl-verify-server-cert"
	}
}

// MySQL's own client and MariaDB's both read these groups, and "loose" lets each skip what only the other one knows.
func oracleOptions(driver, tls string) string {
	if driver != mysqlDriver {
		return ""
	}

	options := "[mysqldump]\nloose-set-gtid-purged=OFF\nloose-column-statistics=0\n"
	switch strings.ToLower(tls) {
	case "", "0", "false", "preferred":
		return options
	case "skip-verify":
		return options + "[client]\nloose-ssl-mode=REQUIRED\n"
	default:
		return options + "[client]\nloose-ssl-mode=VERIFY_IDENTITY\n"
	}
}

const sandboxLine = `/*M!999999\- enable the sandbox mode */`

// MariaDB's dumps start with a command that MySQL's own client rejects.
func blankSandboxLine(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}

	start := make([]byte, len(sandboxLine))
	_, err = io.ReadFull(file, start)
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		err = nil
	case err == nil && string(start) == sandboxLine:
		_, err = file.WriteAt([]byte(strings.Repeat(" ", len(sandboxLine))), 0)
	}

	return errors.Join(err, file.Close())
}

func optionValue(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(value) + `"`
}

func requireContents(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("the dump is empty")
	}

	return nil
}
