package database

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
)

const (
	mariadbDriver  = "mariadb"
	mysqlDriver    = "mysql"
	postgresDriver = "pgsql"
	sqliteDriver   = "sqlite"
)

var defaultPorts = map[string]string{mariadbDriver: "3306", mysqlDriver: "3306", postgresDriver: "5432"}

type Tables struct {
	Excluded      []string
	StructureOnly []string
	Obfuscated    Replacements
}

type Connection struct {
	Name   string
	Driver string

	key      string
	raw      string
	url      *url.URL
	password func(ctx context.Context, req config.PasswordRequest) (string, error)
}

type client interface {
	describe(c *Connection, tables Tables) []string
	dump(ctx context.Context, c *Connection, path string, tables Tables) error
	wipe(ctx context.Context, c *Connection) error
	load(ctx context.Context, c *Connection, path string) error
}

func Resolve(ctx context.Context, name string) (*Connection, error) {
	databases := config.From(ctx).Database
	name = cmp.Or(name, databases.Default)
	if settings, ok := databases.Connections[name]; ok {
		return newConnection(name, name, settings)
	}

	connection, err := newConnection("", "", databases.Connection)
	if name != "" && (err != nil || name != connection.Driver) {
		return nil, fmt.Errorf("the database connection %q isn't configured", name)
	}

	return connection, err
}

func newConnection(name, key string, settings config.Connection) (*Connection, error) {
	raw := cmp.Or(settings.WriteURL, settings.URL)
	if raw == "" {
		return nil, errors.New("no database is configured; set DATABASE_URL")
	}

	address, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("the database URL isn't valid")
	}

	driver, err := driverOf(address.Scheme)
	if err != nil {
		return nil, err
	}

	return &Connection{
		Name:     cmp.Or(name, driver),
		Driver:   driver,
		key:      key,
		raw:      raw,
		url:      address,
		password: settings.Password,
	}, nil
}

func driverOf(scheme string) (string, error) {
	switch scheme = strings.ToLower(scheme); scheme {
	case mariadbDriver, mysqlDriver, sqliteDriver:
		return scheme, nil
	case "postgres", "postgresql":
		return postgresDriver, nil
	default:
		return "", fmt.Errorf("databases of the type %q aren't supported", scheme)
	}
}

func (c *Connection) Dump(ctx context.Context, path string, tables Tables) error {
	return c.client().dump(ctx, c, path, tables)
}

func (c *Connection) DescribeDump(tables Tables) []string {
	return c.client().describe(c, tables)
}

func (c *Connection) Import(ctx context.Context, path string) error {
	return c.client().load(ctx, c, path)
}

func (c *Connection) Wipe(ctx context.Context) error {
	return c.client().wipe(ctx, c)
}

func (c *Connection) dropAllTables(ctx context.Context) error {
	ctx = c.outside(ctx)
	login, err := c.login(ctx)
	if err != nil {
		return err
	}
	if err := db.From(ctx).Writer().Schema().DropAllTables(ctx); err != nil {
		return login.redact(fmt.Errorf("the database couldn't be emptied: %w", err))
	}

	return nil
}

func (c *Connection) outside(ctx context.Context) context.Context {
	ctx = db.Outside(ctx)
	if c.key != "" {
		ctx = db.Connection(ctx, c.key)
	}

	return ctx
}

func (c *Connection) database() string {
	return cmp.Or(strings.TrimPrefix(c.url.Path, "/"), c.url.Query().Get("dbname"))
}

func (c *Connection) client() client {
	switch c.Driver {
	case postgresDriver:
		return postgresClient{}
	case sqliteDriver:
		return sqliteClient{}
	default:
		return mysqlClient{}
	}
}

func (c *Connection) login(ctx context.Context) (login, error) {
	query := c.url.Query()
	result := login{
		host:     cmp.Or(c.url.Hostname(), query.Get("host"), "127.0.0.1"),
		port:     cmp.Or(c.url.Port(), query.Get("port"), defaultPorts[c.Driver]),
		user:     query.Get("user"),
		password: query.Get("password"),
		database: c.database(),
	}
	if c.url.User != nil {
		result.user = c.url.User.Username()
		result.password, _ = c.url.User.Password()
	}
	if c.password == nil {
		return result, nil
	}

	port, err := strconv.Atoi(result.port)
	if err != nil {
		return result, errors.New("the database URL's port isn't a number")
	}
	result.password, err = c.password(ctx, config.PasswordRequest{Host: result.host, Port: port, Username: result.user})
	if err != nil {
		return result, result.redact(fmt.Errorf("the database password couldn't be read: %w", err))
	}

	return result, nil
}
