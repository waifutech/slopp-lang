package slopp

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	_ "github.com/jackc/pgx/v5/stdlib" // driver "pgx"
	_ "modernc.org/sqlite"             // driver "sqlite"
)

// A database is a handle (<db n>) over a Go connection pool; a
// transaction is a handle (<transaction n>) that ends when the function
// given to @db.transaction returns.

type dbState struct {
	pool   *sql.DB
	kind   string // "sqlite" or "postgres"
	closed bool   // guarded by the handle's mutex
}

type txState struct {
	tx    *sql.Tx
	kind  string
	ended bool // guarded by the handle's mutex
}

// dbTarget works out the driver and data source for @db.open's argument:
// "postgres://..." (or "postgresql://"), ":memory:", or a SQLite file path.
func dbTarget(cname string, scopes []string, arg Value) (driver, dsn, kind string, fl *VFailure) {
	s, fl := wantStr(cname, arg)
	if fl != nil {
		return "", "", "", fl
	}
	if strings.HasPrefix(s, "postgres://") || strings.HasPrefix(s, "postgresql://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return "", "", "", NewFailure("db.open: %q is not a postgres URL (postgres://user:password@host:5432/name)", redactURL(s))
		}
		port := u.Port()
		if port == "" {
			port = "5432"
		}
		for _, sc := range scopes {
			if !strings.Contains(sc, "://") {
				continue
			}
			su, err := url.Parse(sc)
			if err != nil {
				continue
			}
			sp := su.Port()
			if sp == "" {
				sp = "5432"
			}
			if strings.EqualFold(su.Hostname(), u.Hostname()) && sp == port {
				return "pgx", s, "postgres", nil
			}
		}
		return "", "", "", NewFailure("db.open: %s is not an allowed database host (grant db.open:postgres://%s)",
			net.JoinHostPort(u.Hostname(), port), net.JoinHostPort(u.Hostname(), port))
	}
	if s == ":memory:" {
		return "sqlite", ":memory:", "sqlite", nil
	}
	var dirs []string
	for _, sc := range scopes {
		if !strings.Contains(sc, "://") {
			dirs = append(dirs, sc)
		}
	}
	path, fl := scopedPath(cname, dirs, arg, "")
	if fl != nil {
		return "", "", "", NewFailure("db.open: %s is outside the allowed folders (grant db.open:<folder>)", s)
	}
	return "sqlite", "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", "sqlite", nil
}

// redactURL hides a password in a database URL for messages.
func redactURL(s string) string {
	if u, err := url.Parse(s); err == nil && u.User != nil {
		if _, has := u.User.Password(); has {
			u.User = url.UserPassword(u.User.Username(), "xxxxx")
			return u.String()
		}
	}
	return s
}

func (it *Interp) dbOpen(c *Ctx, cname string, scopes []string, a []Value) (Value, error) {
	driver, dsn, kind, fl := dbTarget(cname, scopes, a[0])
	if fl != nil {
		return fl, nil
	}
	pool, err := sql.Open(driver, dsn)
	if err != nil {
		return NewFailure("db.open: %v", err), nil
	}
	if kind == "sqlite" && dsn == ":memory:" {
		pool.SetMaxOpenConns(1) // every connection would be its own empty database
	}
	ctx, cancel := context.WithTimeout(c.It.taskCtx(), 10*time.Second)
	defer cancel()
	if err := pool.PingContext(ctx); err != nil {
		pool.Close()
		if c.It.taskCtx().Err() != nil {
			return nil, &cancelError{}
		}
		return NewFailure("db.open: cannot connect: %v", dbErr(err)), nil
	}
	return it.newHandle("db", &dbState{pool: pool, kind: kind}), nil
}

// dbErr shortens driver errors.
func dbErr(err error) string {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "SQL logic error: ")
	msg = strings.TrimPrefix(msg, "constraint failed: ")
	return sqliteCode.ReplaceAllString(msg, "")
}

var sqliteCode = regexp.MustCompile(` \(\d+\)$`)

// querier is what @db.query and @db.exec run on: a pool or a transaction.
type querier interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

// dbHandle resolves the first argument of query/exec: a db or a
// transaction handle, still open. unlock must be called when done.
func dbHandle(op string, v Value) (q querier, unlock func(), fl *VFailure) {
	h, ok := v.(*VHandle)
	if !ok || (h.Kind != "db" && h.Kind != "transaction") {
		got := article(v)
		if ok {
			got = "a " + handleKinds[h.Kind]
		}
		return nil, nil, NewFailure("@%s needs a database from @db.open (or a transaction), got %s", op, got)
	}
	h.Mu.Lock()
	switch st := h.State.(type) {
	case *dbState:
		if st.closed {
			h.Mu.Unlock()
			return nil, nil, NewFailure("db %d is closed", h.N)
		}
		h.Mu.Unlock() // the pool is safe for concurrent use
		return st.pool, func() {}, nil
	case *txState:
		if st.ended {
			h.Mu.Unlock()
			return nil, nil, NewFailure("transaction %d has ended", h.N)
		}
		return st.tx, h.Mu.Unlock, nil // one statement at a time on a transaction
	}
	h.Mu.Unlock()
	return nil, nil, NewFailure("@%s needs a database", op)
}

// dbParams converts the params list.
func dbParams(op string, a []Value) ([]any, *VFailure) {
	if len(a) < 3 {
		return nil, nil
	}
	l, ok := a[2].(*VList)
	if !ok {
		return nil, NewFailure("%s needs the parameters as a list, got %s", op, article(a[2]))
	}
	out := make([]any, l.Len())
	for i, v := range l.Elems() {
		switch x := v.(type) {
		case VNil:
			out[i] = nil
		case VBool:
			out[i] = bool(x)
		case VString:
			out[i] = string(x)
		case VInt:
			if n, ok := x.Int64(); ok {
				out[i] = n
			} else {
				return nil, NewFailure("%s: parameter %d is an integer outside the database's 64-bit range", op, i+1)
			}
		case VNumber:
			f := float64(x)
			if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
				out[i] = int64(f)
			} else {
				out[i] = f
			}
		default:
			return nil, NewFailure("%s: parameter %d must be text, a number, a boolean or nil, got %s", op, i+1, article(v))
		}
	}
	return out, nil
}

// dbValue converts a column value to Slopp.
func dbValue(op, col string, v any) (Value, *VFailure) {
	switch x := v.(type) {
	case nil:
		return VNil{}, nil
	case int64:
		return NewInt(x), nil
	case int32:
		return NewInt(int64(x)), nil
	case int16:
		return NewInt(int64(x)), nil
	case float64:
		return VNumber(x), nil
	case float32:
		return VNumber(float64(x)), nil
	case bool:
		return VBool(x), nil
	case string:
		return VString(x), nil
	case []byte:
		if !utf8.Valid(x) {
			return nil, NewFailure("db: a column holds binary data, which Slopp can't read yet")
		}
		return VString(x), nil
	case time.Time:
		return VString(x.UTC().Format(time.RFC3339Nano)), nil
	}
	return VString(fmt.Sprint(v)), nil
}

func dbStmt(_ *Ctx, op string, a []Value) (querier, func(), string, []any, Value) {
	q, unlock, fl := dbHandle(op, a[0])
	if fl != nil {
		return nil, nil, "", nil, fl
	}
	sqlText, fl := wantStr("@"+op, a[1])
	if fl == nil {
		var params []any
		params, fl = dbParams(op, a)
		if fl == nil {
			return q, unlock, sqlText, params, nil
		}
	}
	unlock()
	return nil, nil, "", nil, fl
}

// dbFail turns a driver error into a failure, or a cancellation.
func dbFail(c *Ctx, op string, err error) (Value, error) {
	if c.It.taskCtx().Err() != nil {
		return nil, &cancelError{}
	}
	return NewFailure("%s: %s", op, dbErr(err)), nil
}

func dbQuery(c *Ctx, a []Value) (Value, error) {
	q, unlock, sqlText, params, fl := dbStmt(c, "db.query", a)
	if fl != nil {
		return fl, nil
	}
	defer unlock()
	rows, err := q.QueryContext(c.It.taskCtx(), sqlText, params...)
	if err != nil {
		return dbFail(c, "db.query", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return dbFail(c, "db.query", err)
	}
	// SQLite has no booleans: a column declared BOOLEAN reads 0/1 as false/true.
	isBool := make([]bool, len(cols))
	if types, err := rows.ColumnTypes(); err == nil {
		for i, t := range types {
			d := strings.ToUpper(t.DatabaseTypeName())
			isBool[i] = d == "BOOLEAN" || d == "BOOL"
		}
	}
	var out []Value
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return dbFail(c, "db.query", err)
		}
		fields := make([]Value, len(cols))
		for i, v := range vals {
			if n, ok := v.(int64); ok && isBool[i] && (n == 0 || n == 1) {
				v = n == 1
			}
			sv, fl := dbValue("db.query", cols[i], v)
			if fl != nil {
				return fl, nil
			}
			fields[i] = sv
		}
		out = append(out, NewRecord(cols, fields))
		c.It.steps++ // a row costs a step, so the budget bounds huge results
		if c.It.MaxSteps > 0 && c.It.steps > c.It.MaxSteps {
			return nil, &SloppError{Kind: "runtime", Msg: "step budget exceeded", Line: c.At.Line, Col: c.At.Col, Detail: "reading rows from @db.query"}
		}
	}
	if err := rows.Err(); err != nil {
		return dbFail(c, "db.query", err)
	}
	return NewList(out), nil
}

func dbExec(c *Ctx, a []Value) (Value, error) {
	q, unlock, sqlText, params, fl := dbStmt(c, "db.exec", a)
	if fl != nil {
		return fl, nil
	}
	defer unlock()
	res, err := q.ExecContext(c.It.taskCtx(), sqlText, params...)
	if err != nil {
		return dbFail(c, "db.exec", err)
	}
	changed, _ := res.RowsAffected()
	var last Value = VNil{}
	if id, err := res.LastInsertId(); err == nil {
		last = NewInt(id)
	}
	return NewRecord([]string{"changed", "last_id"}, []Value{NewInt(changed), last}), nil
}

// dbTransaction is @db.transaction(db, tx -> ...): commit when f returns a
// value, roll back when it returns a failure or stops.
func dbTransaction(c *Ctx, a []Value) (Value, error) {
	h, ok := a[0].(*VHandle)
	if ok && h.Kind == "transaction" {
		return NewFailure("db.transaction: a transaction can't start inside another; use tx directly"), nil
	}
	if !ok || h.Kind != "db" {
		got := article(a[0])
		if ok {
			got = "a " + handleKinds[h.Kind]
		}
		return NewFailure("@db.transaction needs a database from @db.open, got %s", got), nil
	}
	f, fl := wantFunc("@db.transaction", a[1])
	if fl != nil {
		return fl, nil
	}
	h.Mu.Lock()
	st := h.State.(*dbState)
	if st.closed {
		h.Mu.Unlock()
		return NewFailure("db %d is closed", h.N), nil
	}
	h.Mu.Unlock()
	tx, err := st.pool.BeginTx(c.It.taskCtx(), nil)
	if err != nil {
		return dbFail(c, "db.transaction", err)
	}
	th := c.It.newHandle("transaction", &txState{tx: tx, kind: st.kind})
	end := func() {
		th.Mu.Lock()
		th.State.(*txState).ended = true
		th.Mu.Unlock()
	}
	v, err := c.Call(f, th)
	end()
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if _, failed := v.(*VFailure); failed {
		tx.Rollback()
		return v, nil
	}
	if err := tx.Commit(); err != nil {
		return dbFail(c, "db.transaction", err)
	}
	return v, nil
}

var dbOps = map[string]handleOpDef{
	"db.query":       {2, 3, dbQuery},
	"db.exec":        {2, 3, dbExec},
	"db.transaction": {2, 2, dbTransaction},
	"db.close": {1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		h, fl := wantHandle("db.close", "db", "@db.open", a[0])
		if fl != nil {
			return fl
		}
		h.Mu.Lock()
		defer h.Mu.Unlock()
		st := h.State.(*dbState)
		if !st.closed {
			st.closed = true
			st.pool.Close()
		}
		return VNil{}
	})},
}
