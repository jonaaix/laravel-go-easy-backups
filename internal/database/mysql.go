package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

type mysqlClient struct{}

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
	for _, args := range mysqlDumpArguments(session.login.database, tables) {
		if err := session.program(mysqlPrograms[c.Driver].dump, args...).writeTo(ctx, file); err != nil {
			return errors.Join(err, file.Close())
		}
	}

	return errors.Join(requireContents(file), file.Close())
}

func (mysqlClient) load(ctx context.Context, c *Connection, path string) error {
	session, err := openMySQLSession(ctx, c)
	if err != nil {
		return err
	}
	defer session.close()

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
	options, err := writeMySQLOptions(login, c.url.Query().Get("tls"))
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
	"mariadb": {dump: "mariadb-dump", load: "mariadb"},
	"mysql":   {dump: "mysqldump", load: "mysql"},
}

func mysqlDumpArguments(database string, tables Tables) [][]string {
	rows := []string{"--skip-comments", "--skip-lock-tables", "--single-transaction", "--no-tablespaces"}
	ignored := slices.Concat(tables.Excluded, tables.StructureOnly)
	slices.Sort(ignored)
	for _, table := range slices.Compact(ignored) {
		rows = append(rows, "--ignore-table="+database+"."+table)
	}
	dumps := [][]string{append(rows, "--", database)}

	if len(tables.StructureOnly) > 0 {
		structure := []string{"--skip-comments", "--skip-lock-tables", "--no-data", "--no-tablespaces", "--", database}
		dumps = append(dumps, append(structure, tables.StructureOnly...))
	}

	return dumps
}

func writeMySQLOptions(login login, tls string) (path string, err error) {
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
`, optionValue(login.host), optionValue(login.port), optionValue(login.user), optionValue(login.password), mariadbTLSOptions(tls))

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
