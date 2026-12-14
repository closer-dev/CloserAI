package lookup

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
	_ "modernc.org/sqlite"
)

// All identifiers were validated at compilation. Only values use bind markers.
func (t *Tool) statement() string {
	s := t.spec
	quote := func(n string) string {
		switch s.Driver {
		case "mysql", "mariadb":
			return "\x60" + n + "\x60"
		case "sqlserver", "sqlite":
			// SQLite can treat unknown double-quoted columns as string literals.
			return "[" + n + "]"
		default:
			return "\"" + n + "\""
		}
	}
	table := quote(s.Table)
	if s.Schema != "" {
		table = quote(s.Schema) + "." + table
	}
	prefix, suffix := "SELECT ", " LIMIT 2"
	if s.Driver == "sqlserver" {
		prefix, suffix = "SELECT TOP (2) ", ""
	}
	cols := t.columns()
	var conditions []string
	for i, n := range cols {
		cols[i] = quote(n)
		if i >= len(cols)-len(s.Fields) {
			continue
		}
		marker := "?"
		switch s.Driver {
		case "postgres":
			marker = fmt.Sprintf("$%d", i+1)
		case "sqlserver":
			marker = fmt.Sprintf("@p%d", i+1)
		}
		conditions = append(conditions, cols[i]+" = "+marker)
	}
	return prefix + strings.Join(cols, ", ") + " FROM " + table + " WHERE " + strings.Join(conditions, " AND ") + suffix
}

func (t *Tool) query(ctx context.Context, keys []string) ([]string, error) {
	driver, dsn := t.spec.Driver, t.secret
	switch driver {
	case "postgres":
		driver = "pgx"
	case "mariadb":
		driver = "mysql"
	case "sqlite":
		u := url.URL{Scheme: "file", Path: dsn, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)"}
		dsn = u.String()
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	rows, err := db.QueryContext(ctx, t.statement(), args...)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	var row []string
	for rows.Next() {
		if row != nil {
			return nil, ErrMissing
		}
		cells := make([]sql.NullString, len(t.columns()))
		dst := make([]any, len(cells))
		for i := range cells {
			dst[i] = &cells[i]
		}
		if err := rows.Scan(dst...); err != nil {
			return nil, ErrUnavailable
		}
		for _, v := range cells {
			row = append(row, v.String)
		}
	}
	if rows.Err() != nil {
		return nil, ErrUnavailable
	}
	return row, nil
}
