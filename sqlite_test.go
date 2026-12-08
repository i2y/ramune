//go:build !nosqlite

package ramune_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/i2y/ramune"
)

func newNodeCompatOrSkip(t *testing.T) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	return r
}

func TestSQLiteBasic(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// Create table, insert, and query.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)");
			db.run("INSERT INTO users (name) VALUES (?)", ["Alice"]);
			db.run("INSERT INTO users (name) VALUES (?)", ["Bob"]);
			var rows = db.all("SELECT * FROM users ORDER BY id");
			db.close();
			return JSON.stringify(rows);
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	got := val.String()
	expected := `[{"id":1,"name":"Alice"},{"id":2,"name":"Bob"}]`
	if got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteParams(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// Parameterized query.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, price REAL)");
			db.run("INSERT INTO items (name, price) VALUES (?, ?)", ["Widget", 9.99]);
			db.run("INSERT INTO items (name, price) VALUES (?, ?)", ["Gadget", 24.50]);
			var row = db.get("SELECT * FROM items WHERE name = ?", ["Widget"]);
			db.close();
			return JSON.stringify(row);
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	got := val.String()
	expected := `{"id":1,"name":"Widget","price":9.99}`
	if got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteMemory(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// In-memory database with default constructor.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database();
			db.run("CREATE TABLE test (val TEXT)");
			db.run("INSERT INTO test (val) VALUES (?)", ["hello"]);
			var row = db.get("SELECT val FROM test");
			db.close();
			return row.val;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	if got := val.String(); got != "hello" {
		t.Errorf("got %q, want %q", got, "hello")
	}
}

func TestSQLiteGetNull(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// db.get on empty result returns null.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE empty (id INTEGER)");
			var row = db.get("SELECT * FROM empty");
			db.close();
			return row;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	if !val.IsNull() {
		t.Errorf("expected null for empty result, got %v", val.String())
	}
}

func TestSQLiteRunResult(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// db.run returns changes and lastInsertRowid in Bun's key order, with
	// lastInsertRowId kept as a non-enumerable compatibility alias.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER)");
			var result = db.run("INSERT INTO counter (n) VALUES (?)", [42]);
			db.close();
			return [
				Object.keys(result).join(','),
				JSON.stringify(result),
				result.lastInsertRowid,
				result.lastInsertRowId,
				Object.prototype.propertyIsEnumerable.call(result, 'lastInsertRowId')
			].join('|');
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	got := val.String()
	expected := `changes,lastInsertRowid|{"changes":1,"lastInsertRowid":1}|1|1|false`
	if got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLitePrepare(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// db.prepare returns a statement with run/all/get.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE kv (key TEXT, value TEXT)");
			var ins = db.prepare("INSERT INTO kv (key, value) VALUES (?, ?)");
			ins.run("a", "1");
			ins.run("b", "2");
			var sel = db.prepare("SELECT value FROM kv WHERE key = ?");
			var row = sel.get("b");
			db.close();
			return row.value;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	if got := val.String(); got != "2" {
		t.Errorf("got %q, want %q", got, "2")
	}
}

func TestSQLiteWAL(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			var row = db.get("PRAGMA journal_mode");
			db.close();
			return row.journal_mode;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	got := val.String()
	// In-memory databases use "memory" journal mode; WAL applies to file-based.
	// Just verify the PRAGMA works without error.
	if got != "memory" && got != "wal" {
		t.Errorf("got %q, want 'memory' or 'wal'", got)
	}
}

func TestSQLiteTransaction(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)");

			var insertMany = db.transaction(function(names) {
				for (var i = 0; i < names.length; i++) {
					db.run("INSERT INTO items (name) VALUES (?)", [names[i]]);
				}
			});
			insertMany(["Alice", "Bob", "Charlie"]);

			var rows = db.all("SELECT name FROM items ORDER BY id");
			db.close();
			return JSON.stringify(rows);
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `[{"name":"Alice"},{"name":"Bob"},{"name":"Charlie"}]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteTransactionRollback(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)");
			db.run("INSERT INTO items (name) VALUES (?)", ["existing"]);

			var failInsert = db.transaction(function() {
				db.run("INSERT INTO items (name) VALUES (?)", ["should_rollback"]);
				throw new Error("intentional failure");
			});

			try { failInsert(); } catch(e) {}

			var rows = db.all("SELECT name FROM items");
			db.close();
			return JSON.stringify(rows);
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `[{"name":"existing"}]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s (rollback failed)", got, expected)
	}
}

func TestSQLiteQuery(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run("CREATE TABLE kv (key TEXT, value TEXT)");
			db.run("INSERT INTO kv (key, value) VALUES (?, ?)", ["x", "10"]);
			db.run("INSERT INTO kv (key, value) VALUES (?, ?)", ["y", "20"]);

			var q = db.query("SELECT value FROM kv WHERE key = ?");
			var row = q.get("x");
			var all = db.query("SELECT * FROM kv ORDER BY key").all();
			db.close();
			return JSON.stringify({row: row, all: all});
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `{"row":{"value":"10"},"all":[{"key":"x","value":"10"},{"key":"y","value":"20"}]}`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteBindBigInt(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			function probe(x) {
				var row = db.query('select cast(? as text) as s, typeof(?) as t').get(x, x);
				return row.s + ':' + row.t;
			}
			var out = [
				probe(42n),
				probe(-(2n ** 63n)),
				probe((2n ** 63n) - 1n)
			].join('|');
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `42:integer|-9223372036854775808:integer|9223372036854775807:integer`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteBindBigIntRange(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			var out;
			try {
				db.query('select ?').get(2n ** 63n);
				out = 'no throw';
			} catch (e) {
				out = [e instanceof RangeError, e.name, e.constructor && e.constructor.name].join('|');
			}
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `true|RangeError|RangeError`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteBindBlobTypes(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run('create table blobs (data blob)');
			function bytes(v) {
				return Array.prototype.join.call(v, ',');
			}
			function probe(label, v) {
				try {
					db.run('insert into blobs (data) values (?)', [v]);
					var row = db.query('select data from blobs order by rowid desc limit 1').get();
					return label + ':' + (row.data instanceof Uint8Array) + ':' + row.data.constructor.name + ':' + bytes(row.data);
				} catch (e) {
					return label + ':err:' + String(e && e.message || e);
				}
			}
			var ab = new ArrayBuffer(3);
			new Uint8Array(ab).set([4, 5, 253]);
			var backing = new ArrayBuffer(4);
			new Uint8Array(backing).set([9, 6, 7, 252]);
			var out = [
				probe('u8', new Uint8Array([0, 1, 255])),
				probe('buffer', Buffer.from([2, 3, 254])),
				probe('arraybuffer', ab),
				probe('dataview', new DataView(backing, 1, 2))
			].join('|');
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `u8:true:Uint8Array:0,1,255|buffer:true:Uint8Array:2,3,254|arraybuffer:true:Uint8Array:4,5,253|dataview:true:Uint8Array:6,7`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteBindScalars(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			function probe(v) {
				var row = db.query('select typeof(?) as t, ? as v').get(v, v);
				return row.t + ':' + String(row.v);
			}
			var out = [
				probe(true),
				probe(false),
				probe(42),
				probe(42.5),
				probe(null),
				probe(undefined),
				probe('sqlite')
			].join('|');
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `integer:1|integer:0|integer:42|real:42.5|null:null|null:null|text:sqlite`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteBindInvalidTypes(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			function attempt(label, fn) {
				try {
					fn();
					return label + ':no throw';
				} catch (e) {
					return label + ':' + (e instanceof TypeError) + ':' + e.name + ':' + e.message;
				}
			}
			var out = [
				attempt('object', function() { db.query('select ?').all({}); }),
				attempt('array', function() { db.query('select ?, ?').all([], 1); }),
				attempt('date', function() { db.query('select ?').all(new Date(0)); })
			].join('|');
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	message := `Binding expected string, TypedArray, boolean, number, bigint or null`
	expected := `object:true:TypeError:` + message + `|array:true:TypeError:` + message + `|date:true:TypeError:` + message
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteBlobResult(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			var row = db.get("select x'0001ff' as b");
			var b = row && row.b;
			var out = b && [
				b instanceof Uint8Array,
				b.constructor && b.constructor.name,
				b.length,
				Array.prototype.join.call(b, ',')
			].join('|');
			db.close();
			return out || 'missing blob';
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `true|Uint8Array|3|0,1,255`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteColumnOrderAndDuplicates(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run('create table dup (b text, a integer)');
			db.run('insert into dup values (?, ?)', ['x', 1]);
			var q = db.query('SELECT b, a, a AS b FROM dup');
			var allRow = q.all()[0];
			var getRow = q.get();
			var vals = q.values();
			db.close();
			return [
				Object.keys(allRow).join(','),
				allRow.b + ',' + allRow.a,
				Object.keys(getRow).join(','),
				getRow.b + ',' + getRow.a,
				JSON.stringify(vals)
			].join('|');
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `b,a|1,1|b,a|1,1|[["x",1,1]]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteValuesMethods(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run('create table vals (b text, a integer)');
			db.run('insert into vals values (?, ?)', ['x', 1]);
			var queryValues = db.query('select b, a from vals').values;
			var stmtValues = db.prepare('select b, a from vals').values;
			var out;
			if (typeof queryValues !== 'function' || typeof stmtValues !== 'function') {
				out = typeof queryValues + ',' + typeof stmtValues;
			} else {
				out = typeof queryValues + ',' + typeof stmtValues + '|' +
					JSON.stringify(db.query('select b, a from vals').values()) + '|' +
					JSON.stringify(db.prepare('select b, a from vals').values());
			}
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `function,function|[["x",1]]|[["x",1]]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteEmptyResults(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run('create table empty (id integer)');
			function show(fn) {
				try {
					var v = fn();
					return v === null ? 'null' : JSON.stringify(v);
				} catch (e) {
					return 'err';
				}
			}
			var out = [
				show(function() { return db.all('select * from empty'); }),
				show(function() { return db.query('select * from empty').all(); }),
				show(function() { return db.get('select * from empty'); }),
				show(function() { return db.query('select * from empty').get(); }),
				show(function() { return db.query('select * from empty').values(); }),
				show(function() { return db.prepare('select * from empty').values(); })
			].join('|');
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `[]|[]|null|null|[]|[]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteErrorSyntax(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			var out;
			try {
				db.run('SELEC nonsense');
				out = 'no throw';
			} catch (e) {
				out = [
					e instanceof Error,
					e && e.name,
					e && e.constructor && e.constructor.name,
					e && e.code,
					e && e.errno,
					e && e.message,
					Object.prototype.toString.call(e)
				].join('|');
			}
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `true|SQLiteError|Error|SQLITE_ERROR|1|near "SELEC": syntax error|[object Error]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteErrorPrimaryKey(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			db.run('create table u (k text primary key)');
			db.run('insert into u values (?)', ['x']);
			var out;
			try {
				db.run('insert into u values (?)', ['x']);
				out = 'no throw';
			} catch (e) {
				out = [
					e instanceof Error,
					e && e.name,
					e && e.constructor && e.constructor.name,
					e && e.code,
					e && e.errno,
					e && e.message,
					Object.prototype.toString.call(e)
				].join('|');
			}
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `true|SQLiteError|Error|SQLITE_CONSTRAINT_PRIMARYKEY|1555|UNIQUE constraint failed: u.k|[object Error]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteErrorBusy(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	dbPath := filepath.Join(t.TempDir(), "busy.db")
	val, err := r.Eval(fmt.Sprintf(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db1 = new Database(%q);
			var db2 = new Database(%q);
			function errorInfo(e) {
				return [
					e instanceof Error,
					e && e.name,
					e && e.constructor && e.constructor.name,
					e && e.code,
					e && e.errno,
					e && e.message,
					Object.prototype.toString.call(e)
				].join('|');
			}
			var out;
			db1.run('create table locked (id integer)');
			db2.exec('PRAGMA busy_timeout = 0');
			db1.exec('BEGIN IMMEDIATE');
			try {
				try {
					db2.run('insert into locked values (1)');
					out = 'no throw';
				} catch (e) {
					out = errorInfo(e);
				}
			} finally {
				try { db1.exec('ROLLBACK'); } catch (rollbackError) {}
			}
			db1.close();
			db2.close();
			return out;
		})()
	`, dbPath, dbPath))
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `true|SQLiteError|Error|SQLITE_BUSY|5|database is locked|[object Error]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteBindNumberKinds(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// As in Bun, a safe integer binds an INTEGER and any other number, -0
	// included, a REAL.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			var out = [2 ** 53 - 1, -(2 ** 53 - 1), 2 ** 53, -(2 ** 53), 2 ** 63, -0, 0, 1.5].map(function(v) {
				return db.query('select typeof(?) as t').get(v).t;
			}).join('|');
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `integer|integer|real|real|real|real|integer|real`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSQLiteExecIsRun(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// As in Bun, exec takes parameters and returns run's result.
	val, err := r.Eval(`
		(function() {
			var Database = require('bun:sqlite').Database;
			var db = new Database(':memory:');
			var created = db.exec('create table t(a)');
			var inserted = db.exec('insert into t values (?), (?)', 7, 8);
			var out = JSON.stringify([created, inserted, db.query('select a from t').values()]);
			db.close();
			return out;
		})()
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	defer val.Close()

	expected := `[{"changes":0,"lastInsertRowid":0},{"changes":2,"lastInsertRowid":2},[[7],[8]]]`
	if got := val.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}
