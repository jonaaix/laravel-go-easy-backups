package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
)

const (
	rowsPerInsert  = 1000
	bytesPerInsert = 1 << 20
)

type Replace func(row map[string]string) any

type Replacements map[string]map[string]Replace

func (r Replacements) Tables() []string {
	return slices.Sorted(maps.Keys(r))
}

type tableColumn struct {
	name     string
	computed bool
	binary   bool
}

type rowDialect struct {
	setup   []string
	target  string
	columns string
	literal func(column string, binary bool) string
	text    string
	escape  *strings.Replacer
	insert  string
	before  string
	after   string
}

var (
	standardEscapes = strings.NewReplacer("'", "''")

	mysqlRows = rowDialect{
		setup: []string{
			"set names utf8mb4",
			"set session time_zone = '+00:00', session sql_mode = ''",
			"set session transaction isolation level repeatable read",
			"start transaction with consistent snapshot",
		},
		target: "select concat('`', table_name, '`') from information_schema.tables where table_schema = database() and table_name = ? and table_type = 'BASE TABLE'",
		columns: `select column_name, coalesce(generation_expression, '') <> '',
			data_type in ('binary', 'varbinary', 'tinyblob', 'blob', 'mediumblob', 'longblob', 'bit', 'vector', 'geometry', 'point', 'linestring', 'polygon', 'multipoint', 'multilinestring', 'multipolygon', 'geometrycollection', 'geomcollection')
			from information_schema.columns where table_schema = database() and table_name = ? order by ordinal_position`,
		literal: func(column string, binary bool) string {
			if binary {
				return "case when " + column + " is null then 'NULL' when length(" + column + ") = 0 then '''''' else concat('0x', hex(" + column + ")) end"
			}

			return "quote(" + column + ")"
		},
		text:   "cast(%s as char)",
		escape: strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\x00", `\0`, "\n", `\n`, "\r", `\r`, "\x1a", `\Z`),
		insert: "insert into %s (%s) values\n",
		before: "set names utf8mb4;\nset @easy_backups_zone = @@session.time_zone, @easy_backups_mode = @@session.sql_mode, @easy_backups_keys = @@session.foreign_key_checks;\nset session time_zone = '+00:00', session sql_mode = 'NO_AUTO_VALUE_ON_ZERO', session foreign_key_checks = 0;\n",
		after:  "set session time_zone = @easy_backups_zone, session sql_mode = @easy_backups_mode, session foreign_key_checks = @easy_backups_keys;\n",
	}

	postgresRows = rowDialect{
		setup:  []string{"begin isolation level repeatable read read only"},
		target: "select format('%I.%I', n.nspname, c.relname) from pg_class c join pg_namespace n on n.oid = c.relnamespace where c.oid = to_regclass(quote_ident($1)) and c.relkind in ('r', 'p')",
		columns: `select attname, attgenerated <> '', false from pg_attribute
			where attrelid = to_regclass(quote_ident($1)) and attnum > 0 and not attisdropped order by attnum`,
		literal: func(column string, _ bool) string { return "quote_nullable(" + column + "::text)" },
		text:    "%s::text",
		escape:  standardEscapes,
		insert:  "insert into %s (%s) overriding system value values\n",
	}

	sqliteRows = rowDialect{
		target:  `select '"' || replace(name, '"', '""') || '"' from sqlite_master where type = 'table' and name = ? collate nocase`,
		columns: "select name, hidden in (2, 3), false from pragma_table_xinfo(?) where hidden <> 1 order by cid",
		literal: func(column string, _ bool) string { return "quote(" + column + ")" },
		text:    "cast(%s as text)",
		escape:  standardEscapes,
		insert:  "insert into %s (%s) values\n",
	}
)

type rowReader struct {
	dialect rowDialect
	quote   func(identifier string) string
	source  func(table string) string
	conn    *sql.Conn
	login   login
}

func (c *Connection) openRows(ctx context.Context, dialect rowDialect, quote db.Dialect) (*rowReader, error) {
	login, err := c.login(ctx)
	if err != nil {
		return nil, err
	}
	conn, err := db.From(c.outside(ctx)).Writer().Pool().Conn(ctx)
	if err != nil {
		return nil, login.redact(fmt.Errorf("the database can't be read: %w", err))
	}

	reader := &rowReader{dialect: dialect, quote: quote.Quote, source: func(table string) string { return table }, conn: conn, login: login}
	for _, statement := range dialect.setup {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return nil, errors.Join(login.redact(err), reader.close())
		}
	}

	return reader, nil
}

// The connection carries session settings and an open transaction, so the pool must not hand it out again.
func (r *rowReader) close() error {
	if err := r.conn.Raw(func(any) error { return driver.ErrBadConn }); !errors.Is(err, driver.ErrBadConn) {
		return err
	}

	return nil
}

func (r *rowReader) target(ctx context.Context, table string) (string, error) {
	var target string
	err := r.conn.QueryRowContext(ctx, r.dialect.target, table).Scan(&target)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("the table %q can't be obfuscated because it doesn't exist", table)
	}

	return target, r.login.redactNonNil(err)
}

func (r *rowReader) value(ctx context.Context, query string, args ...any) (string, error) {
	var value string
	err := r.conn.QueryRowContext(ctx, query, args...).Scan(&value)

	return value, r.login.redactNonNil(err)
}

func (r *rowReader) columns(ctx context.Context, table string, replaced map[string]Replace) ([]tableColumn, error) {
	rows, err := r.conn.QueryContext(ctx, r.dialect.columns, table)
	if err != nil {
		return nil, r.login.redact(err)
	}
	defer rows.Close()

	var stored []tableColumn
	known := map[string]bool{}
	for rows.Next() {
		var column tableColumn
		if err := rows.Scan(&column.name, &column.computed, &column.binary); err != nil {
			return nil, err
		}
		known[column.name] = !column.computed
		if !column.computed {
			stored = append(stored, column)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(replaced)) {
		switch writable, exists := known[name]; {
		case !exists:
			return nil, fmt.Errorf("the column %q can't be obfuscated because the table %q doesn't have it", name, table)
		case !writable:
			return nil, fmt.Errorf("the column %q of the table %q can't be obfuscated because the database computes it", name, table)
		}
	}

	return stored, r.login.redactNonNil(rows.Err())
}

func (r *rowReader) writeAll(ctx context.Context, w io.Writer, replacements Replacements) error {
	if _, err := io.WriteString(w, r.dialect.before); err != nil {
		return err
	}
	for _, table := range replacements.Tables() {
		if err := r.write(ctx, w, table, replacements[table]); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, r.dialect.after)

	return err
}

func (r *rowReader) write(ctx context.Context, w io.Writer, table string, replaced map[string]Replace) error {
	target, err := r.target(ctx, table)
	if err != nil {
		return err
	}
	columns, err := r.columns(ctx, table, replaced)
	if err != nil {
		return err
	}

	var names, expressions []string
	for _, column := range columns {
		name := r.quote(column.name)
		names = append(names, name)
		expressions = append(expressions, r.dialect.literal(name, column.binary), fmt.Sprintf(r.dialect.text, name))
	}
	rows, err := r.conn.QueryContext(ctx, "select "+strings.Join(expressions, ", ")+" from "+r.source(target))
	if err != nil {
		return r.login.redact(err)
	}
	defer rows.Close()

	statement := insertWriter{w: w, head: fmt.Sprintf(r.dialect.insert, target, strings.Join(names, ", "))}
	literals, texts := make([]string, len(columns)), make([]sql.NullString, len(columns))
	var fields []any
	for i := range columns {
		fields = append(fields, &literals[i], &texts[i])
	}
	for rows.Next() {
		if err := rows.Scan(fields...); err != nil {
			return r.login.redact(err)
		}
		r.replace(columns, literals, texts, replaced)
		if err := statement.add("(" + strings.Join(literals, ", ") + ")"); err != nil {
			return err
		}
	}

	return errors.Join(r.login.redactNonNil(rows.Err()), statement.end())
}

func (r *rowReader) replace(columns []tableColumn, literals []string, texts []sql.NullString, replaced map[string]Replace) {
	row := make(map[string]string, len(columns))
	for i, column := range columns {
		if literals[i] != "NULL" {
			row[column.name] = texts[i].String
		}
	}
	for i, column := range columns {
		if replace, ok := replaced[column.name]; ok && literals[i] != "NULL" {
			literals[i] = r.literal(replace(row))
		}
	}
}

func (r *rowReader) literal(value any) string {
	var text string
	switch value := value.(type) {
	case nil:
		return "NULL"
	case bool:
		text = "0"
		if value {
			text = "1"
		}
	case time.Time:
		text = value.UTC().Format("2006-01-02 15:04:05.999999")
	case []byte:
		text = string(value)
	default:
		text = fmt.Sprint(value)
	}

	return "'" + r.dialect.escape.Replace(text) + "'"
}

type insertWriter struct {
	w     io.Writer
	head  string
	rows  int
	bytes int
}

func (i *insertWriter) add(row string) error {
	if i.rows == rowsPerInsert || i.bytes > bytesPerInsert {
		if err := i.end(); err != nil {
			return err
		}
	}

	separator := ",\n"
	if i.rows == 0 {
		separator = i.head
	}
	i.rows++
	i.bytes += len(row)
	_, err := io.WriteString(i.w, separator+row)

	return err
}

func (i *insertWriter) end() error {
	if i.rows == 0 {
		return nil
	}
	i.rows, i.bytes = 0, 0
	_, err := io.WriteString(i.w, ";\n")

	return err
}
