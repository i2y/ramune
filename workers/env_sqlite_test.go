//go:build !nosqlite

package workers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/ramune/workers"
)

func TestRegisterEnvDB(t *testing.T) {
	rt := newTestRuntime(t)
	db := filepath.Join(t.TempDir(), "wk.db")

	const module = `
export default {
  route: "/db",
  async fetch(_req, env) {
    env.DB.exec("CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT)");
    env.DB.prepare("INSERT INTO items (name) VALUES (?)").bind("alpha").run();
    env.DB.prepare("INSERT INTO items (name) VALUES (?)").bind("beta").run();
    const rows = env.DB.prepare("SELECT name FROM items ORDER BY id").all();
    const first = env.DB.prepare("SELECT name FROM items ORDER BY id").first("name");
    return Response.json({ rows: rows.results, first });
  },
};
`
	handler, err := workers.Register(rt, "db.ts", module, workers.WithSQLite(db))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/db")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	got := string(body)
	if !strings.Contains(got, `"name":"alpha"`) || !strings.Contains(got, `"name":"beta"`) {
		t.Errorf("expected rows in body, got: %s", got)
	}
	if !strings.Contains(got, `"first":"alpha"`) {
		t.Errorf("expected first=alpha, got: %s", got)
	}
}

func TestRegisterEnvKV(t *testing.T) {
	rt := newTestRuntime(t)
	db := filepath.Join(t.TempDir(), "wk.db")

	const module = `
export default {
  route: "/kv",
  async fetch(_req, env) {
    env.KV.put("a", "1");
    env.KV.put("b", { v: 2 });
    env.KV.put("c", "3");
    const b = env.KV.get("b", { type: "json" });
    env.KV.delete("a");
    const list = env.KV.list();
    const sessions = env.KV.namespace("sessions");
    sessions.put("s1", "one");
    const sList = sessions.list();
    return Response.json({
      b,
      defaultKeys: list.keys.map(k => k.name),
      sessionKeys: sList.keys.map(k => k.name),
    });
  },
};
`
	handler, err := workers.Register(rt, "kv.ts", module, workers.WithSQLite(db))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/kv")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	got := string(body)
	if !strings.Contains(got, `"b":{"v":2}`) {
		t.Errorf("json round-trip failed: %s", got)
	}
	if !strings.Contains(got, `"defaultKeys":["b","c"]`) {
		t.Errorf("default namespace keys wrong: %s", got)
	}
	if !strings.Contains(got, `"sessionKeys":["s1"]`) {
		t.Errorf("session namespace keys wrong: %s", got)
	}
}

func TestEnvDBThrowsWithoutSQLite(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
export default {
  route: "/probe",
  async fetch(_req, env) {
    try {
      env.DB.prepare("SELECT 1").all();
      return new Response("no-error", { status: 200 });
    } catch (e) {
      return new Response("caught: " + e.message, { status: 200 });
    }
  },
};
`
	handler, err := workers.Register(rt, "nodb.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/probe")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "caught:") {
		t.Errorf("expected env.DB to throw, got: %s", body)
	}
	if !strings.Contains(string(body), "not configured") {
		t.Errorf("expected clear error message, got: %s", body)
	}
}

// As D1 does, env.DB refuses ATTACH, and so VACUUM INTO: either would reach
// files outside the database.
func TestEnvDBRefusesAttach(t *testing.T) {
	rt := newTestRuntime(t)
	dir := t.TempDir()
	db := filepath.Join(dir, "wk.db")
	other := filepath.Join(dir, "other.db")

	module := `
export default {
  route: "/attach",
  async fetch(_req, env) {
    const results = [];
    for (const sql of ["ATTACH DATABASE '` + other + `' AS other", "VACUUM INTO '` + other + `'"]) {
      try { env.DB.exec(sql); results.push(sql + ": ran"); }
      catch (e) { if (!/not authorized|authorization denied/.test(String(e && e.message || e))) results.push(sql + ": " + String(e && e.message || e)); }
    }
    env.DB.exec("CREATE TABLE IF NOT EXISTS ok (x TEXT)");
    return new Response(results.join("\n"));
  },
};
`
	handler, err := workers.Register(rt, "attach.ts", module, workers.WithSQLite(db))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/attach")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(body) != 0 {
		t.Errorf("status %d: %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("the other database was created")
	}
}

// first() runs the statement as written: one with its own LIMIT, a trailing
// comment or RETURNING works, and it gives the first row.
func TestEnvDBFirstRunsTheStatementAsWritten(t *testing.T) {
	rt := newTestRuntime(t)
	db := filepath.Join(t.TempDir(), "wk.db")

	const module = `
export default {
  async fetch(_req, env) {
    env.DB.exec("CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)");
    const id = env.DB.prepare("INSERT INTO items (name) VALUES (?) RETURNING id").bind("alpha").first("id");
    env.DB.prepare("INSERT INTO items (name) VALUES (?)").bind("beta").run();
    const limited = env.DB.prepare("SELECT name FROM items ORDER BY id DESC LIMIT 2").first("name");
    const commented = env.DB.prepare("SELECT name FROM items ORDER BY id -- oldest first").first();
    const none = env.DB.prepare("SELECT name FROM items WHERE id = ?").bind(99).first();
    return Response.json({ id, limited, commented, none });
  },
};
`
	handler, err := workers.Register(rt, "first.ts", module, workers.WithSQLite(db))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if got, want := string(body), `{"id":1,"limited":"beta","commented":{"name":"alpha"},"none":null}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
}

// A row's keys come in the order of the statement's columns, as D1's do,
// a column named __proto__ included, and raw() gives the values in that
// order, the columns' names first with { columnNames: true }.
func TestEnvDBKeepsColumnOrder(t *testing.T) {
	rt := newTestRuntime(t)
	db := filepath.Join(t.TempDir(), "wk.db")

	const module = `
export default {
  async fetch(_req, env) {
    env.DB.exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)");
    env.DB.prepare("INSERT INTO users (name, age) VALUES (?, ?)").bind("Ada", 36).run();
    env.DB.prepare("INSERT INTO users (name, age) VALUES (?, ?)").bind("Bob", 41).run();
    const sql = "SELECT name, id, age AS __proto__, age AS zeta, 'x' AS alpha FROM users ORDER BY id";
    const all = env.DB.prepare(sql).all().results;
    const first = env.DB.prepare(sql).first();
    return Response.json({
      keys: Object.keys(all[0]),
      all,
      first,
      proto: Object.getPrototypeOf(first) === Object.prototype,
      raw: env.DB.prepare(sql).raw(),
      named: env.DB.prepare(sql).raw({ columnNames: true }),
      empty: env.DB.prepare("SELECT name, id FROM users WHERE id = 0").raw({ columnNames: true }),
      dupRaw: env.DB.prepare("SELECT name AS a, id AS a FROM users ORDER BY id").raw(),
      dupAll: env.DB.prepare("SELECT name AS a, id AS a FROM users ORDER BY id").all().results,
    });
  },
};
`
	handler, err := workers.Register(rt, "order.ts", module, workers.WithSQLite(db))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	want := `{"keys":["name","id","__proto__","zeta","alpha"],` +
		`"all":[{"name":"Ada","id":1,"__proto__":36,"zeta":36,"alpha":"x"},{"name":"Bob","id":2,"__proto__":41,"zeta":41,"alpha":"x"}],` +
		`"first":{"name":"Ada","id":1,"__proto__":36,"zeta":36,"alpha":"x"},` +
		`"proto":true,` +
		`"raw":[["Ada",1,36,36,"x"],["Bob",2,41,41,"x"]],` +
		`"named":[["name","id","__proto__","zeta","alpha"],["Ada",1,36,36,"x"],["Bob",2,41,41,"x"]],` +
		`"empty":[["name","id"]],` +
		`"dupRaw":[["Ada",1],["Bob",2]],` +
		`"dupAll":[{"a":1},{"a":2}]}`
	if got := string(body); got != want {
		t.Fatalf("body =\n%s\nwant\n%s", got, want)
	}
}
