import { expect, test } from "bun:test";
import app from "./app";

// A stand-in for env.DB with the D1 methods the app calls.
function fakeDB() {
  const notes: { id: number; body: string }[] = [];
  return {
    exec() {},
    prepare() {
      let params: unknown[] = [];
      const statement = {
        bind(...values: unknown[]) {
          params = values;
          return statement;
        },
        async all() {
          return { results: notes };
        },
        async run() {
          const id = notes.length + 1;
          notes.push({ id, body: String(params[0]) });
          return { meta: { last_row_id: id } };
        },
      };
      return statement;
    },
  };
}

test("POST /api/notes adds a note that GET lists", async () => {
  const env = { DB: fakeDB() };
  const created = await app.request("/api/notes", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ body: "Buy milk" }),
  }, env);
  expect(created.status).toBe(201);
  const list = await app.request("/api/notes", {}, env);
  expect(await list.json()).toEqual([{ id: 1, body: "Buy milk" }]);
});

test("POST /api/notes without a body is a 400", async () => {
  const res = await app.request("/api/notes", { method: "POST", body: "{}" }, { DB: fakeDB() });
  expect(res.status).toBe(400);
});
