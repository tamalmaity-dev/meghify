package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// The control plane's repositories are written with SQLite-style `?`
// placeholders and run unchanged on both dialects. pgx understands `$1`
// placeholders only, so a thin database/sql driver wrapper rewrites each query
// before it reaches pgx. Keeping the translation at the driver boundary means
// every repository, transaction and ad-hoc query gets Postgres support without
// a per-query dialect fork.
func init() {
	sql.Register("postgres", &rebindDriver{base: stdlib.GetDefaultDriver()})
}

type rebindDriver struct {
	base driver.Driver
}

func (d *rebindDriver) Open(name string) (driver.Conn, error) {
	conn, err := d.base.Open(name)
	if err != nil {
		return nil, err
	}
	return &rebindConn{Conn: conn}, nil
}

type rebindConn struct {
	driver.Conn
}

func (c *rebindConn) Prepare(query string) (driver.Stmt, error) {
	return c.Conn.Prepare(rebindPostgres(query))
}

func (c *rebindConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if pc, ok := c.Conn.(driver.ConnPrepareContext); ok {
		return pc.PrepareContext(ctx, rebindPostgres(query))
	}
	return c.Prepare(query)
}

func (c *rebindConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if ex, ok := c.Conn.(driver.ExecerContext); ok {
		return ex.ExecContext(ctx, rebindPostgres(query), args)
	}
	return nil, driver.ErrSkip
}

func (c *rebindConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if qc, ok := c.Conn.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, rebindPostgres(query), args)
	}
	return nil, driver.ErrSkip
}

func (c *rebindConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if bt, ok := c.Conn.(driver.ConnBeginTx); ok {
		return bt.BeginTx(ctx, opts)
	}
	if opts.Isolation != 0 || opts.ReadOnly {
		return nil, errors.New("postgres driver does not support transaction options")
	}
	return c.Conn.Begin()
}

func (c *rebindConn) Ping(ctx context.Context) error {
	if p, ok := c.Conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *rebindConn) ResetSession(ctx context.Context) error {
	if r, ok := c.Conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *rebindConn) IsValid() bool {
	if v, ok := c.Conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *rebindConn) CheckNamedValue(nv *driver.NamedValue) error {
	if nc, ok := c.Conn.(driver.NamedValueChecker); ok {
		return nc.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

// postgresDSN selects pgx's simple query protocol, which executes the
// multi-statement migration files in one Exec and works behind PgBouncer in
// transaction mode. The control plane is low-QPS, so the small latency tradeoff
// is irrelevant next to having one predictable execution model. It also tags
// the connection with an application_name so operators can spot the panel's
// sessions in pg_stat_activity.
func postgresDSN(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return dsn
	}
	lower := strings.ToLower(dsn)
	isURL := strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://")
	appendParam := func(key, value string) {
		if strings.Contains(strings.ToLower(dsn), key+"=") {
			return
		}
		if isURL {
			sep := "?"
			if strings.Contains(dsn, "?") {
				sep = "&"
			}
			dsn += sep + key + "=" + value
		} else {
			dsn += " " + key + "=" + value
		}
	}
	appendParam("default_query_exec_mode", "simple_protocol")
	appendParam("application_name", "meghify")
	return dsn
}

// rebindPostgres converts `?` placeholders to `$1`, `$2`, ... while leaving
// question marks inside quoted literals, identifiers, dollar-quoted strings
// and comments untouched.
func rebindPostgres(query string) string {
	if !strings.ContainsRune(query, '?') {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	next := 0

	for i := 0; i < len(query); {
		switch query[i] {
		case '\'':
			j := i + 1
			for j < len(query) {
				if query[j] == '\'' {
					if j+1 < len(query) && query[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			b.WriteString(query[i:j])
			i = j
		case '"':
			j := i + 1
			for j < len(query) {
				if query[j] == '"' {
					if j+1 < len(query) && query[j+1] == '"' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			b.WriteString(query[i:j])
			i = j
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				j := strings.IndexByte(query[i:], '\n')
				if j < 0 {
					b.WriteString(query[i:])
					i = len(query)
				} else {
					j = i + j + 1
					b.WriteString(query[i:j])
					i = j
				}
				continue
			}
			b.WriteByte(query[i])
			i++
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				depth := 0
				j := i
				for j < len(query) {
					if j+1 < len(query) && query[j] == '/' && query[j+1] == '*' {
						depth++
						j += 2
						continue
					}
					if j+1 < len(query) && query[j] == '*' && query[j+1] == '/' {
						depth--
						j += 2
						if depth == 0 {
							break
						}
						continue
					}
					j++
				}
				b.WriteString(query[i:j])
				i = j
				continue
			}
			b.WriteByte(query[i])
			i++
		case '$':
			if tagLen := postgresDollarTagLen(query[i:]); tagLen > 0 {
				tag := query[i : i+tagLen]
				if end := strings.Index(query[i+tagLen:], tag); end >= 0 {
					endPos := i + tagLen + end + tagLen
					b.WriteString(query[i:endPos])
					i = endPos
				} else {
					b.WriteString(query[i:])
					i = len(query)
				}
				continue
			}
			b.WriteByte(query[i])
			i++
		case '?':
			next++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(next))
			i++
		default:
			b.WriteByte(query[i])
			i++
		}
	}
	return b.String()
}

// postgresDollarTagLen returns the length of a dollar-quote opener at the start
// of s ($$, $tag$, $tag_1$), or 0 when s starts with a positional parameter such
// as $1.
func postgresDollarTagLen(s string) int {
	if len(s) < 2 || s[0] != '$' {
		return 0
	}
	if s[1] == '$' {
		return 2
	}
	if !isDollarTagStart(s[1]) {
		return 0
	}
	for i := 2; i < len(s); i++ {
		if s[i] == '$' {
			return i + 1
		}
		if !isDollarTagPart(s[i]) {
			return 0
		}
	}
	return 0
}

func isDollarTagStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDollarTagPart(c byte) bool {
	return isDollarTagStart(c) || (c >= '0' && c <= '9')
}

// ValidatePostgresDSN checks that raw is a usable postgres:// URL with a host,
// user and database name. It is used by the first-run setup screen before any
// connection attempt so typos fail fast with an actionable message.
func ValidatePostgresDSN(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("PostgreSQL connection URL is required")
	}
	if strings.ContainsAny(raw, "\r\n\t") {
		return errors.New("PostgreSQL connection URL must be a single line")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid PostgreSQL connection URL: %v", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "postgres" && scheme != "postgresql" {
		return errors.New("PostgreSQL URL must start with postgres:// or postgresql://")
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return errors.New("PostgreSQL URL must include a host, e.g. postgres://user:password@db.example.com:5432/meghify")
	}
	if parsed.User == nil || parsed.User.Username() == "" {
		return errors.New("PostgreSQL URL must include a username")
	}
	if strings.Trim(parsed.Path, "/") == "" {
		return errors.New("PostgreSQL URL must include a database name, e.g. /meghify")
	}
	if _, err := pgx.ParseConfig(raw); err != nil {
		return fmt.Errorf("invalid PostgreSQL connection URL: %v", err)
	}
	return nil
}

// TestPostgres opens a short-lived connection, verifies it with a ping and
// returns the server version. It does not create any schema or tables.
func TestPostgres(ctx context.Context, dsn string) (string, error) {
	if err := ValidatePostgresDSN(dsn); err != nil {
		return "", err
	}
	handle, err := sql.Open("postgres", postgresDSN(dsn))
	if err != nil {
		return "", fmt.Errorf("open PostgreSQL: %w", err)
	}
	defer handle.Close()
	handle.SetMaxOpenConns(1)

	if err := handle.PingContext(ctx); err != nil {
		return "", fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	var version string
	if err := handle.QueryRowContext(ctx, `SELECT current_setting('server_version')`).Scan(&version); err != nil {
		return "", fmt.Errorf("read PostgreSQL version: %w", err)
	}
	return version, nil
}
