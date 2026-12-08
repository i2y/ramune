//go:build !nosqlite

package ramune

import (
	"container/list"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// stmtCache is an LRU cache for prepared statements.
type stmtCache struct {
	maxSize int
	stmts   map[string]*list.Element
	order   *list.List // front = oldest, back = newest
}

type stmtEntry struct {
	key  string
	stmt *sql.Stmt
}

func newStmtCache(maxSize int) *stmtCache {
	return &stmtCache{
		maxSize: maxSize,
		stmts:   make(map[string]*list.Element),
		order:   list.New(),
	}
}

func (c *stmtCache) get(key string) *sql.Stmt {
	el, ok := c.stmts[key]
	if !ok {
		return nil
	}
	c.order.MoveToBack(el)
	return el.Value.(*stmtEntry).stmt
}

func (c *stmtCache) put(key string, stmt *sql.Stmt) {
	if el, ok := c.stmts[key]; ok {
		c.order.MoveToBack(el)
		return
	}
	if c.order.Len() >= c.maxSize {
		oldest := c.order.Front()
		if oldest != nil {
			e := oldest.Value.(*stmtEntry)
			e.stmt.Close()
			delete(c.stmts, e.key)
			c.order.Remove(oldest)
		}
	}
	el := c.order.PushBack(&stmtEntry{key: key, stmt: stmt})
	c.stmts[key] = el
}

func (c *stmtCache) closeAll() {
	for _, el := range c.stmts {
		el.Value.(*stmtEntry).stmt.Close()
	}
	c.stmts = nil
	c.order = nil
}

// sqliteDB wraps a database connection with transaction and cache state.
type sqliteDB struct {
	db    *sql.DB
	tx    *sql.Tx // nil when no transaction active
	cache *stmtCache
}

// prepareStmt returns a prepared statement, using the cache when possible.
// During a transaction, uncached statements are prepared on the tx directly
// to avoid deadlocking on the single connection held by the tx.
func (sdb *sqliteDB) prepareStmt(sqlStr string) (*sql.Stmt, error) {
	if sdb.tx != nil {
		// In a transaction: check cache and rebind, or prepare on tx.
		if cached := sdb.cache.get(sqlStr); cached != nil {
			return sdb.tx.Stmt(cached), nil
		}
		return sdb.tx.Prepare(sqlStr)
	}
	// Outside transaction: use cache normally.
	if cached := sdb.cache.get(sqlStr); cached != nil {
		return cached, nil
	}
	stmt, err := sdb.db.Prepare(sqlStr)
	if err != nil {
		return nil, err
	}
	sdb.cache.put(sqlStr, stmt)
	return stmt, nil
}

// execStmt executes a non-query statement (INSERT/UPDATE/DELETE).
func (sdb *sqliteDB) execStmt(sqlStr string, params []any) (sql.Result, error) {
	stmt, err := sdb.prepareStmt(sqlStr)
	if err != nil {
		return nil, err
	}
	return stmt.Exec(params...)
}

// queryStmt executes a query statement (SELECT).
func (sdb *sqliteDB) queryStmt(sqlStr string, params []any) (*sql.Rows, error) {
	stmt, err := sdb.prepareStmt(sqlStr)
	if err != nil {
		return nil, err
	}
	return stmt.Query(params...)
}

// sqliteManager maps integer IDs to open database instances.
type sqliteManager struct {
	mu     sync.Mutex
	dbs    map[int]*sqliteDB
	nextID int
	perms  *Permissions // the Runtime's permission policy
}

func newSQLiteManager(perms *Permissions) *sqliteManager {
	return &sqliteManager{
		dbs:   make(map[int]*sqliteDB),
		perms: perms,
	}
}

// openDB opens the database at path. Under a policy that restricts files,
// path is only a file name, of a file scripts may read and write, and SQL
// may attach only such files: a URI file name, the driver's DSN parameters
// (whose _pragma runs SQL as the connection opens) and ATTACH would each
// reach files the policy does not name.
func (m *sqliteManager) openDB(path string) (*sql.DB, error) {
	p := m.perms
	if p.allowsAllFiles() {
		return sql.Open("sqlite", path)
	}
	if strings.HasPrefix(path, "file:") || strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("PermissionDenied: SQLite URI file names and parameters under a permission policy: '%s'", path)
	}
	if path != ":memory:" {
		if err := p.CheckRead(path); err != nil {
			return nil, err
		}
		if err := p.CheckWrite(path); err != nil {
			return nil, err
		}
	}
	drv := &sqlite.Driver{}
	drv.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, _ string) error {
		registerer, ok := conn.(sqlite.AuthorizerRegisterer)
		if !ok {
			return fmt.Errorf("sqlite: the driver has no authorizer")
		}
		return registerer.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, file, _, _, _ string) sqlite.AuthorizerReturnCode {
			if action != sqlite.AuthAttach || file == ":memory:" {
				return sqlite.AuthorizerOK
			}
			// An empty name is also what an expression, such as a bound
			// parameter, gives: its file is not known here.
			if file == "" || strings.HasPrefix(file, "file:") || p.CheckRead(file) != nil || p.CheckWrite(file) != nil {
				return sqlite.AuthorizerDeny
			}
			return sqlite.AuthorizerOK
		})
	})
	return sql.OpenDB(sqliteConnector{driver: drv, dsn: path}), nil
}

// sqliteConnector opens connections to dsn through its own driver, whose
// connection hooks apply to those connections alone.
type sqliteConnector struct {
	driver *sqlite.Driver
	dsn    string
}

func (c sqliteConnector) Connect(context.Context) (driver.Conn, error) { return c.driver.Open(c.dsn) }

func (c sqliteConnector) Driver() driver.Driver { return c.driver }

func (m *sqliteManager) open(path string) (int, error) {
	db, err := m.openDB(path)
	if err != nil {
		return 0, fmt.Errorf("sqlite open: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return 0, fmt.Errorf("sqlite ping: %w", err)
	}
	// SQLite only supports one writer at a time. Using a single connection
	// also ensures :memory: databases work correctly with transactions.
	db.SetMaxOpenConns(1)
	// Set safe defaults matching Bun behavior.
	db.Exec("PRAGMA journal_mode=WAL")
	db.Exec("PRAGMA busy_timeout=5000")
	db.Exec("PRAGMA foreign_keys=ON")

	sdb := &sqliteDB{
		db:    db,
		cache: newStmtCache(128),
	}
	m.mu.Lock()
	id := m.nextID
	m.nextID++
	m.dbs[id] = sdb
	m.mu.Unlock()
	return id, nil
}

func (m *sqliteManager) get(id int) (*sqliteDB, error) {
	m.mu.Lock()
	sdb, ok := m.dbs[id]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("sqlite: unknown database id %d", id)
	}
	return sdb, nil
}

func (m *sqliteManager) begin(id int) error {
	sdb, err := m.get(id)
	if err != nil {
		return err
	}
	if sdb.tx != nil {
		return fmt.Errorf("sqlite: transaction already active")
	}
	tx, err := sdb.db.Begin()
	if err != nil {
		return fmt.Errorf("sqlite begin: %w", err)
	}
	sdb.tx = tx
	return nil
}

func (m *sqliteManager) commit(id int) error {
	sdb, err := m.get(id)
	if err != nil {
		return err
	}
	if sdb.tx == nil {
		return fmt.Errorf("sqlite: no active transaction")
	}
	err = sdb.tx.Commit()
	sdb.tx = nil
	return err
}

func (m *sqliteManager) rollback(id int) error {
	sdb, err := m.get(id)
	if err != nil {
		return err
	}
	if sdb.tx == nil {
		return fmt.Errorf("sqlite: no active transaction")
	}
	err = sdb.tx.Rollback()
	sdb.tx = nil
	return err
}

func (m *sqliteManager) close(id int) error {
	m.mu.Lock()
	sdb, ok := m.dbs[id]
	if ok {
		delete(m.dbs, id)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	if sdb.tx != nil {
		sdb.tx.Rollback()
		sdb.tx = nil
	}
	sdb.cache.closeAll()
	return sdb.db.Close()
}

func (m *sqliteManager) closeAll() {
	m.mu.Lock()
	for id, sdb := range m.dbs {
		if sdb.tx != nil {
			sdb.tx.Rollback()
		}
		sdb.cache.closeAll()
		sdb.db.Close()
		delete(m.dbs, id)
	}
	m.mu.Unlock()
}

// sqliteErrorNames maps SQLite result codes to their names. The extended
// codes are the ones SQLite 3.54 defines; when SQLite returns one of them,
// its name is more useful than only the primary code's.
var sqliteErrorNames = map[int]string{
	sqlite3.SQLITE_OK:         "SQLITE_OK",
	sqlite3.SQLITE_ERROR:      "SQLITE_ERROR",
	sqlite3.SQLITE_INTERNAL:   "SQLITE_INTERNAL",
	sqlite3.SQLITE_PERM:       "SQLITE_PERM",
	sqlite3.SQLITE_ABORT:      "SQLITE_ABORT",
	sqlite3.SQLITE_BUSY:       "SQLITE_BUSY",
	sqlite3.SQLITE_LOCKED:     "SQLITE_LOCKED",
	sqlite3.SQLITE_NOMEM:      "SQLITE_NOMEM",
	sqlite3.SQLITE_READONLY:   "SQLITE_READONLY",
	sqlite3.SQLITE_INTERRUPT:  "SQLITE_INTERRUPT",
	sqlite3.SQLITE_IOERR:      "SQLITE_IOERR",
	sqlite3.SQLITE_CORRUPT:    "SQLITE_CORRUPT",
	sqlite3.SQLITE_NOTFOUND:   "SQLITE_NOTFOUND",
	sqlite3.SQLITE_FULL:       "SQLITE_FULL",
	sqlite3.SQLITE_CANTOPEN:   "SQLITE_CANTOPEN",
	sqlite3.SQLITE_PROTOCOL:   "SQLITE_PROTOCOL",
	sqlite3.SQLITE_EMPTY:      "SQLITE_EMPTY",
	sqlite3.SQLITE_SCHEMA:     "SQLITE_SCHEMA",
	sqlite3.SQLITE_TOOBIG:     "SQLITE_TOOBIG",
	sqlite3.SQLITE_CONSTRAINT: "SQLITE_CONSTRAINT",
	sqlite3.SQLITE_MISMATCH:   "SQLITE_MISMATCH",
	sqlite3.SQLITE_MISUSE:     "SQLITE_MISUSE",
	sqlite3.SQLITE_NOLFS:      "SQLITE_NOLFS",
	sqlite3.SQLITE_AUTH:       "SQLITE_AUTH",
	sqlite3.SQLITE_FORMAT:     "SQLITE_FORMAT",
	sqlite3.SQLITE_RANGE:      "SQLITE_RANGE",
	sqlite3.SQLITE_NOTADB:     "SQLITE_NOTADB",
	sqlite3.SQLITE_NOTICE:     "SQLITE_NOTICE",
	sqlite3.SQLITE_WARNING:    "SQLITE_WARNING",
	sqlite3.SQLITE_ROW:        "SQLITE_ROW",
	sqlite3.SQLITE_DONE:       "SQLITE_DONE",

	sqlite3.SQLITE_ERROR_KEY:               "SQLITE_ERROR_KEY",
	sqlite3.SQLITE_ERROR_MISSING_COLLSEQ:   "SQLITE_ERROR_MISSING_COLLSEQ",
	sqlite3.SQLITE_ERROR_RESERVESIZE:       "SQLITE_ERROR_RESERVESIZE",
	sqlite3.SQLITE_ERROR_RETRY:             "SQLITE_ERROR_RETRY",
	sqlite3.SQLITE_ERROR_SNAPSHOT:          "SQLITE_ERROR_SNAPSHOT",
	sqlite3.SQLITE_ERROR_UNABLE:            "SQLITE_ERROR_UNABLE",
	sqlite3.SQLITE_IOERR_ACCESS:            "SQLITE_IOERR_ACCESS",
	sqlite3.SQLITE_IOERR_AUTH:              "SQLITE_IOERR_AUTH",
	sqlite3.SQLITE_IOERR_BADKEY:            "SQLITE_IOERR_BADKEY",
	sqlite3.SQLITE_IOERR_BLOCKED:           "SQLITE_IOERR_BLOCKED",
	sqlite3.SQLITE_IOERR_CHECKRESERVEDLOCK: "SQLITE_IOERR_CHECKRESERVEDLOCK",
	sqlite3.SQLITE_IOERR_CLOSE:             "SQLITE_IOERR_CLOSE",
	sqlite3.SQLITE_IOERR_CODEC:             "SQLITE_IOERR_CODEC",
	sqlite3.SQLITE_IOERR_CONVPATH:          "SQLITE_IOERR_CONVPATH",
	sqlite3.SQLITE_IOERR_CORRUPTFS:         "SQLITE_IOERR_CORRUPTFS",
	sqlite3.SQLITE_IOERR_DATA:              "SQLITE_IOERR_DATA",
	sqlite3.SQLITE_IOERR_DELETE:            "SQLITE_IOERR_DELETE",
	sqlite3.SQLITE_IOERR_FSTAT:             "SQLITE_IOERR_FSTAT",
	sqlite3.SQLITE_IOERR_FSYNC:             "SQLITE_IOERR_FSYNC",
	sqlite3.SQLITE_IOERR_GETTEMPPATH:       "SQLITE_IOERR_GETTEMPPATH",
	sqlite3.SQLITE_IOERR_LOCK:              "SQLITE_IOERR_LOCK",
	sqlite3.SQLITE_IOERR_MMAP:              "SQLITE_IOERR_MMAP",
	sqlite3.SQLITE_IOERR_NOMEM:             "SQLITE_IOERR_NOMEM",
	sqlite3.SQLITE_IOERR_RDLOCK:            "SQLITE_IOERR_RDLOCK",
	sqlite3.SQLITE_IOERR_READ:              "SQLITE_IOERR_READ",
	sqlite3.SQLITE_IOERR_SEEK:              "SQLITE_IOERR_SEEK",
	sqlite3.SQLITE_IOERR_SHMLOCK:           "SQLITE_IOERR_SHMLOCK",
	sqlite3.SQLITE_IOERR_SHMMAP:            "SQLITE_IOERR_SHMMAP",
	sqlite3.SQLITE_IOERR_SHMOPEN:           "SQLITE_IOERR_SHMOPEN",
	sqlite3.SQLITE_IOERR_SHMSIZE:           "SQLITE_IOERR_SHMSIZE",
	sqlite3.SQLITE_IOERR_TRUNCATE:          "SQLITE_IOERR_TRUNCATE",
	sqlite3.SQLITE_IOERR_UNLOCK:            "SQLITE_IOERR_UNLOCK",
	sqlite3.SQLITE_IOERR_VNODE:             "SQLITE_IOERR_VNODE",
	sqlite3.SQLITE_IOERR_WRITE:             "SQLITE_IOERR_WRITE",
	sqlite3.SQLITE_LOCKED_SHAREDCACHE:      "SQLITE_LOCKED_SHAREDCACHE",
	sqlite3.SQLITE_LOCKED_VTAB:             "SQLITE_LOCKED_VTAB",
	sqlite3.SQLITE_BUSY_RECOVERY:           "SQLITE_BUSY_RECOVERY",
	sqlite3.SQLITE_BUSY_SNAPSHOT:           "SQLITE_BUSY_SNAPSHOT",
	sqlite3.SQLITE_BUSY_TIMEOUT:            "SQLITE_BUSY_TIMEOUT",
	sqlite3.SQLITE_READONLY_CANTINIT:       "SQLITE_READONLY_CANTINIT",
	sqlite3.SQLITE_READONLY_CANTLOCK:       "SQLITE_READONLY_CANTLOCK",
	sqlite3.SQLITE_READONLY_DBMOVED:        "SQLITE_READONLY_DBMOVED",
	sqlite3.SQLITE_READONLY_DIRECTORY:      "SQLITE_READONLY_DIRECTORY",
	sqlite3.SQLITE_READONLY_RECOVERY:       "SQLITE_READONLY_RECOVERY",
	sqlite3.SQLITE_READONLY_ROLLBACK:       "SQLITE_READONLY_ROLLBACK",
	sqlite3.SQLITE_ABORT_ROLLBACK:          "SQLITE_ABORT_ROLLBACK",
	sqlite3.SQLITE_CONSTRAINT_CHECK:        "SQLITE_CONSTRAINT_CHECK",
	sqlite3.SQLITE_CONSTRAINT_COMMITHOOK:   "SQLITE_CONSTRAINT_COMMITHOOK",
	sqlite3.SQLITE_CONSTRAINT_DATATYPE:     "SQLITE_CONSTRAINT_DATATYPE",
	sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY:   "SQLITE_CONSTRAINT_FOREIGNKEY",
	sqlite3.SQLITE_CONSTRAINT_FUNCTION:     "SQLITE_CONSTRAINT_FUNCTION",
	sqlite3.SQLITE_CONSTRAINT_NOTNULL:      "SQLITE_CONSTRAINT_NOTNULL",
	sqlite3.SQLITE_CONSTRAINT_PINNED:       "SQLITE_CONSTRAINT_PINNED",
	sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:   "SQLITE_CONSTRAINT_PRIMARYKEY",
	sqlite3.SQLITE_CONSTRAINT_ROWID:        "SQLITE_CONSTRAINT_ROWID",
	sqlite3.SQLITE_CONSTRAINT_TRIGGER:      "SQLITE_CONSTRAINT_TRIGGER",
	sqlite3.SQLITE_CONSTRAINT_UNIQUE:       "SQLITE_CONSTRAINT_UNIQUE",
	sqlite3.SQLITE_CONSTRAINT_VTAB:         "SQLITE_CONSTRAINT_VTAB",
	sqlite3.SQLITE_AUTH_USER:               "SQLITE_AUTH_USER",
	sqlite3.SQLITE_CANTOPEN_CONVPATH:       "SQLITE_CANTOPEN_CONVPATH",
	sqlite3.SQLITE_CANTOPEN_DIRTYWAL:       "SQLITE_CANTOPEN_DIRTYWAL",
	sqlite3.SQLITE_CANTOPEN_FULLPATH:       "SQLITE_CANTOPEN_FULLPATH",
	sqlite3.SQLITE_CANTOPEN_ISDIR:          "SQLITE_CANTOPEN_ISDIR",
	sqlite3.SQLITE_CANTOPEN_NOTEMPDIR:      "SQLITE_CANTOPEN_NOTEMPDIR",
	sqlite3.SQLITE_CANTOPEN_SYMLINK:        "SQLITE_CANTOPEN_SYMLINK",
	sqlite3.SQLITE_CORRUPT_INDEX:           "SQLITE_CORRUPT_INDEX",
	sqlite3.SQLITE_CORRUPT_SEQUENCE:        "SQLITE_CORRUPT_SEQUENCE",
	sqlite3.SQLITE_CORRUPT_VTAB:            "SQLITE_CORRUPT_VTAB",
	sqlite3.SQLITE_NOTICE_RBU:              "SQLITE_NOTICE_RBU",
	sqlite3.SQLITE_NOTICE_RECOVER_ROLLBACK: "SQLITE_NOTICE_RECOVER_ROLLBACK",
	sqlite3.SQLITE_NOTICE_RECOVER_WAL:      "SQLITE_NOTICE_RECOVER_WAL",
	sqlite3.SQLITE_WARNING_AUTOINDEX:       "SQLITE_WARNING_AUTOINDEX",
}

// sqliteErrorName returns the result code's name, preferring an extended
// code and falling back to its primary code for a result SQLite adds after
// this table.
func sqliteErrorName(code int) string {
	if name, ok := sqliteErrorNames[code]; ok {
		return name
	}
	if name, ok := sqliteErrorNames[code&0xff]; ok {
		return name
	}
	return "SQLITE_ERROR"
}

type sqliteErrorInfo struct {
	name    string
	errno   int
	message string
}

// sqliteError extracts SQLite's own message from modernc's error form,
// "errstr: errmsg (rc)" (with an extra SQLITE_BUSY note for that result).
// Ramune's operation wrappers are outside the *sqlite.Error in the chain and
// so never reach the message here.
func sqliteError(err error) (sqliteErrorInfo, bool) {
	var sqlErr *sqlite.Error
	if !errors.As(err, &sqlErr) {
		return sqliteErrorInfo{}, false
	}
	message := sqlErr.Error()
	message = strings.TrimSuffix(message, " (SQLITE_BUSY)")
	message = strings.TrimSuffix(message, fmt.Sprintf(" (%d)", sqlErr.Code()))
	if colon := strings.Index(message, ": "); colon >= 0 {
		message = message[colon+2:]
	}
	return sqliteErrorInfo{
		name:    sqliteErrorName(sqlErr.Code()),
		errno:   sqlErr.Code(),
		message: message,
	}, true
}

// sqliteOK and sqliteFailure return the tagged arrays the facade interprets.
// The callbacks do not throw operational errors through the engine, whose
// error conversion differs by backend; JavaScript constructs the Error object
// of the right kind from these fields instead.
func sqliteOK(values ...any) jsArray {
	out := make(jsArray, 0, len(values)+1)
	out = append(out, "ok")
	return append(out, values...)
}

func sqliteFailure(err error) jsArray {
	if info, ok := sqliteError(err); ok {
		return jsArray{"sqlite-error", info.name, info.errno, info.message}
	}
	return jsArray{"error", err.Error()}
}

// sqliteParams converts the facade's tagged arguments to database/sql
// parameters. Each parameter crosses as a tag and a payload, so bytes and
// strings keep their kinds and a BigInt's decimal string cannot collide with
// a text parameter.
func sqliteParams(args []any) ([]any, error) {
	if len(args)%2 != 0 {
		return nil, fmt.Errorf("sqlite params: tag without a payload")
	}
	params := make([]any, 0, len(args)/2)
	for i := 0; i < len(args); i += 2 {
		tag, ok := args[i].(string)
		if !ok {
			return nil, fmt.Errorf("sqlite params: tag %d is not a string", i/2)
		}
		value := args[i+1]
		switch tag {
		case "null":
			params = append(params, nil)
		case "bool":
			v, ok := value.(bool)
			if !ok {
				return nil, fmt.Errorf("sqlite params: boolean parameter %d has type %T", i/2, value)
			}
			params = append(params, v)
		case "number":
			v, ok := value.(float64)
			if !ok {
				return nil, fmt.Errorf("sqlite params: number parameter %d has type %T", i/2, value)
			}
			// As in Bun, a safe integer binds an INTEGER and any other
			// number, -0 included, a REAL.
			if math.Trunc(v) == v && math.Abs(v) <= 1<<53-1 && !(v == 0 && math.Signbit(v)) {
				params = append(params, int64(v))
			} else {
				params = append(params, v)
			}
		case "string":
			v, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("sqlite params: string parameter %d has type %T", i/2, value)
			}
			params = append(params, v)
		case "bigint":
			v, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("sqlite params: bigint parameter %d has type %T", i/2, value)
			}
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("sqlite params: bigint parameter %d is outside int64 range", i/2)
			}
			params = append(params, n)
		case "blob":
			v, ok := value.([]byte)
			if !ok {
				return nil, fmt.Errorf("sqlite params: blob parameter %d has type %T", i/2, value)
			}
			params = append(params, v) // the callback's own copy of the bytes
		default:
			return nil, fmt.Errorf("sqlite params: unknown parameter tag %q", tag)
		}
	}
	return params, nil
}

// installSQLite registers bun:sqlite Go callbacks and the JS module.
// Must be called with rt.mu held.
func (r *Runtime) installSQLite() error {
	mgr := newSQLiteManager(r.perms)
	r.sqliteMgr = mgr

	// __go_sqlite_open(path) → ["ok", db ID] or an error outcome
	if err := r.registerFuncLocked("__go_sqlite_open", func(args []any) (any, error) {
		path := ":memory:"
		if len(args) >= 1 {
			if s, ok := args[0].(string); ok && s != "" {
				path = s
			}
		}
		id, err := mgr.open(path)
		if err != nil {
			return sqliteFailure(err), nil
		}
		return sqliteOK(float64(id)), nil
	}); err != nil {
		return err
	}

	// __go_sqlite_close(dbId)
	if err := r.registerFuncLocked("__go_sqlite_close", func(args []any) (any, error) {
		if len(args) < 1 {
			return sqliteFailure(fmt.Errorf("sqlite close: db id required")), nil
		}
		id, _ := args[0].(float64)
		if err := mgr.close(int(id)); err != nil {
			return sqliteFailure(err), nil
		}
		return sqliteOK(), nil
	}); err != nil {
		return err
	}

	// __go_sqlite_begin(dbId)
	if err := r.registerFuncLocked("__go_sqlite_begin", func(args []any) (any, error) {
		if len(args) < 1 {
			return sqliteFailure(fmt.Errorf("sqlite begin: db id required")), nil
		}
		id, _ := args[0].(float64)
		if err := mgr.begin(int(id)); err != nil {
			return sqliteFailure(err), nil
		}
		return sqliteOK(), nil
	}); err != nil {
		return err
	}

	// __go_sqlite_commit(dbId)
	if err := r.registerFuncLocked("__go_sqlite_commit", func(args []any) (any, error) {
		if len(args) < 1 {
			return sqliteFailure(fmt.Errorf("sqlite commit: db id required")), nil
		}
		id, _ := args[0].(float64)
		if err := mgr.commit(int(id)); err != nil {
			return sqliteFailure(err), nil
		}
		return sqliteOK(), nil
	}); err != nil {
		return err
	}

	// __go_sqlite_rollback(dbId)
	if err := r.registerFuncLocked("__go_sqlite_rollback", func(args []any) (any, error) {
		if len(args) < 1 {
			return sqliteFailure(fmt.Errorf("sqlite rollback: db id required")), nil
		}
		id, _ := args[0].(float64)
		if err := mgr.rollback(int(id)); err != nil {
			return sqliteFailure(err), nil
		}
		return sqliteOK(), nil
	}); err != nil {
		return err
	}

	// __go_sqlite_run(dbId, sql, tag, value, ...) → ["ok", changes, rowid]
	if err := r.registerFuncLocked("__go_sqlite_run", func(args []any) (any, error) {
		if len(args) < 2 {
			return sqliteFailure(fmt.Errorf("sqlite run: db id and sql required")), nil
		}
		id, _ := args[0].(float64)
		sqlStr, _ := args[1].(string)

		sdb, err := mgr.get(int(id))
		if err != nil {
			return sqliteFailure(err), nil
		}

		params, err := sqliteParams(args[2:])
		if err != nil {
			return sqliteFailure(err), nil
		}

		result, err := sdb.execStmt(sqlStr, params)
		if err != nil {
			return sqliteFailure(fmt.Errorf("sqlite run: %w", err)), nil
		}

		changes, _ := result.RowsAffected()
		lastID, _ := result.LastInsertId()
		return sqliteOK(changes, lastID), nil
	}); err != nil {
		return err
	}

	// __go_sqlite_query(dbId, sql, tag, value, ...) → ["ok", columns, rows]
	if err := r.registerFuncLocked("__go_sqlite_query", func(args []any) (any, error) {
		return sqliteQuery(mgr, args, false), nil
	}); err != nil {
		return err
	}

	// __go_sqlite_get is __go_sqlite_query limited to its first row.
	if err := r.registerFuncLocked("__go_sqlite_get", func(args []any) (any, error) {
		return sqliteQuery(mgr, args, true), nil
	}); err != nil {
		return err
	}

	// Install the JS module.
	return r.execLocked(sqliteJSSource())
}

// sqliteQuery returns every row as a tagged jsArray. Columns and rows are
// nested jsArrays so their elements use goToJS conversion; in particular a
// []byte cell becomes a Uint8Array instead of crossing through JSON.
func sqliteQuery(mgr *sqliteManager, args []any, singleRow bool) any {
	if len(args) < 2 {
		return sqliteFailure(fmt.Errorf("sqlite query: db id and sql required"))
	}
	id, _ := args[0].(float64)
	sqlStr, _ := args[1].(string)

	sdb, err := mgr.get(int(id))
	if err != nil {
		return sqliteFailure(err)
	}

	params, err := sqliteParams(args[2:])
	if err != nil {
		return sqliteFailure(err)
	}

	rows, err := sdb.queryStmt(sqlStr, params)
	if err != nil {
		return sqliteFailure(fmt.Errorf("sqlite query: %w", err))
	}
	fail := func(err error) any {
		rows.Close()
		return sqliteFailure(err)
	}

	cols, err := rows.Columns()
	if err != nil {
		return fail(fmt.Errorf("sqlite columns: %w", err))
	}
	columns := make(jsArray, 0, len(cols))
	for _, col := range cols {
		columns = append(columns, col)
	}

	results := jsArray{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return fail(fmt.Errorf("sqlite scan: %w", err))
		}
		row := make(jsArray, 0, len(cols))
		for i := range vals {
			row = append(row, normalizeValue(vals[i]))
		}
		results = append(results, row)
		if singleRow {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return fail(fmt.Errorf("sqlite rows: %w", err))
	}
	if err := rows.Close(); err != nil {
		return sqliteFailure(fmt.Errorf("sqlite rows close: %w", err))
	}
	return sqliteOK(columns, results)
}

// normalizeValue converts sql driver values to types goToJS carries with
// their kinds. database/sql returns int64, float64, []byte, string, bool, or nil.
func normalizeValue(v any) any {
	switch val := v.(type) {
	case []byte:
		return val // Scan into *any gives a copy of the bytes
	case int64:
		return val
	case float64:
		return val
	case bool:
		return val
	case string:
		return val
	case nil:
		return nil
	default:
		return fmt.Sprintf("%v", val)
	}
}

func sqliteJSSource() string {
	return `
(function() {
	var bindingTypeError = 'Binding expected string, TypedArray, boolean, number, bigint or null';
	var minBigInt = -(2n ** 63n);
	var maxBigInt = (2n ** 63n) - 1n;

	function isByteSource(value) {
		return value instanceof ArrayBuffer || ArrayBuffer.isView(value) ||
			(typeof SharedArrayBuffer === 'function' && value instanceof SharedArrayBuffer);
	}

	function packOne(value, packed) {
		if (value === null || value === undefined) {
			packed.push('null', null);
		} else if (typeof value === 'boolean') {
			packed.push('bool', value);
		} else if (typeof value === 'number') {
			packed.push('number', value);
		} else if (typeof value === 'string') {
			packed.push('string', value);
		} else if (typeof value === 'bigint') {
			if (value < minBigInt || value > maxBigInt) {
				throw new RangeError('BigInt is outside the SQLite INTEGER range');
			}
			packed.push('bigint', value.toString());
		} else if (isByteSource(value)) {
			packed.push('blob', value);
		} else {
			throw new TypeError(bindingTypeError);
		}
	}

	function collectParams(args, start) {
		var params = Array.prototype.slice.call(args, start);
		if (params.length === 1 && Array.isArray(params[0])) return params[0];
		return params;
	}

	function packParams(params) {
		var packed = [];
		for (var i = 0; i < params.length; i++) packOne(params[i], packed);
		return packed;
	}

	function invoke(fn, id, sql, params) {
		var packed = packParams(params);
		var args = [id, sql];
		for (var i = 0; i < packed.length; i++) args.push(packed[i]);
		return fn.apply(null, args);
	}

	function sqliteError(code, errno, message) {
		var err = new Error(message);
		Object.defineProperty(err, 'name', {
			value: 'SQLiteError', writable: true, enumerable: false, configurable: true
		});
		Object.defineProperty(err, 'code', {
			value: code, writable: false, enumerable: true, configurable: false
		});
		Object.defineProperty(err, 'errno', {
			value: errno, writable: false, enumerable: true, configurable: false
		});
		return err;
	}

	function checkOutcome(outcome) {
		if (outcome && outcome[0] === 'ok') return outcome;
		if (outcome && outcome[0] === 'sqlite-error') throw sqliteError(outcome[1], outcome[2], outcome[3]);
		if (outcome && outcome[0] === 'error') throw new Error(String(outcome[1]));
		throw new Error('sqlite: operation failed');
	}

	function invokeControl(fn, db) {
		checkOpen(db);
		checkOutcome(fn(db._id));
	}

	function makeRunResult(changes, lastInsertRowid) {
		var result = { changes: changes, lastInsertRowid: lastInsertRowid };
		Object.defineProperty(result, 'lastInsertRowId', {
			value: lastInsertRowid, writable: true, enumerable: false, configurable: true
		});
		return result;
	}

	function checkOpen(db) {
		if (!db || db._closed) throw new Error('sqlite: database is closed');
	}

	function checkSQL(sql) {
		if (typeof sql !== 'string') throw new TypeError('sqlite: SQL must be a string');
	}

	function runSQL(db, sql, params) {
		checkOpen(db);
		checkSQL(sql);
		var outcome = invoke(__go_sqlite_run, db._id, sql, params);
		checkOutcome(outcome);
		return makeRunResult(outcome[1], outcome[2]);
	}

	function querySQL(db, sql, params, singleRow) {
		checkOpen(db);
		checkSQL(sql);
		var outcome = invoke(singleRow ? __go_sqlite_get : __go_sqlite_query, db._id, sql, params);
		checkOutcome(outcome);
		return { columns: outcome[1], rows: outcome[2] };
	}

	function rowObjects(result) {
		var columns = result.columns;
		var rows = result.rows;
		var objects = [];
		for (var i = 0; i < rows.length; i++) {
			var values = rows[i];
			var row = {};
			for (var j = 0; j < columns.length; j++) {
				Object.defineProperty(row, columns[j], {
					value: values[j], writable: true, enumerable: true, configurable: true
				});
			}
			objects.push(row);
		}
		return objects;
	}

	function allSQL(db, sql, params) {
		return rowObjects(querySQL(db, sql, params));
	}

	function getSQL(db, sql, params) {
		var rows = rowObjects(querySQL(db, sql, params, true));
		return rows.length === 0 ? null : rows[0];
	}

	function valuesSQL(db, sql, params) {
		return querySQL(db, sql, params).rows;
	}

	function statement(db, sql) {
		return {
			run: function() {
				return runSQL(db, sql, collectParams(arguments, 0));
			},
			all: function() {
				return allSQL(db, sql, collectParams(arguments, 0));
			},
			get: function() {
				return getSQL(db, sql, collectParams(arguments, 0));
			},
			values: function() {
				return valuesSQL(db, sql, collectParams(arguments, 0));
			}
		};
	}

	function Database(path) {
		if (path !== undefined && typeof path !== 'string') {
			throw new TypeError("Expected 'filename' to be a string, got '" + typeof path + "'");
		}
		var outcome = __go_sqlite_open(path || ':memory:');
		checkOutcome(outcome);
		this._id = outcome[1];
		this._closed = false;
	}

	Database.prototype.run = function(sql) {
		return runSQL(this, sql, collectParams(arguments, 1));
	};

	Database.prototype.all = function(sql) {
		return allSQL(this, sql, collectParams(arguments, 1));
	};

	Database.prototype.get = function(sql) {
		return getSQL(this, sql, collectParams(arguments, 1));
	};

	Database.prototype.close = function() {
		if (this._closed) return;
		invokeControl(__go_sqlite_close, this);
		this._closed = true;
	};

	// As in Bun, exec is run.
	Database.prototype.exec = Database.prototype.run;

	Database.prototype.prepare = function(sql) {
		return statement(this, sql);
	};

	Database.prototype.query = function(sql) {
		return statement(this, sql);
	};

	Database.prototype.transaction = function(fn) {
		var self = this;
		return function() {
			invokeControl(__go_sqlite_begin, self);
			var result;
			try {
				result = fn.apply(this, arguments);
			} catch(e) {
				invokeControl(__go_sqlite_rollback, self);
				throw e;
			}
			invokeControl(__go_sqlite_commit, self);
			return result;
		};
	};

	var _sqliteModule = {
		Database: Database
	};

	// Register as bun:sqlite module.
	var ramuneUtil = globalThis.__ramuneUtil;
	if (ramuneUtil && typeof ramuneUtil.setBuiltinModule === 'function') ramuneUtil.setBuiltinModule('bun:sqlite', _sqliteModule);
	// Also store on globalThis for direct access and require fallback.
	globalThis.__sqliteModule = _sqliteModule;
})();
`
}
