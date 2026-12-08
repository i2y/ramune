import { Hono } from "hono";
import { html } from "hono/html";
import { logger } from "hono/logger";

type Note = { id: number; body: string };

const app = new Hono<{ Bindings: Env }>();

app.use(logger());

// Create the table once per runtime, before the first request uses it.
let ready = false;
app.use(async (c, next) => {
  if (!ready) {
    c.env.DB.exec("CREATE TABLE IF NOT EXISTS notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)");
    ready = true;
  }
  await next();
});

app.get("/", async (c) => {
  const { results } = await c.env.DB.prepare("SELECT id, body FROM notes ORDER BY id").all<Note>();
  return c.html(html`<!doctype html>
    <title>Notes</title>
    <h1>Notes</h1>
    <ul>
      ${results.map((note) => html`<li>${note.body}</li>`)}
    </ul>
    <form method="post" action="/notes">
      <input name="body" required>
      <button>Add</button>
    </form>`);
});

app.post("/notes", async (c) => {
  const form = await c.req.parseBody();
  await c.env.DB.prepare("INSERT INTO notes (body) VALUES (?)").bind(String(form.body)).run();
  return c.redirect("/");
});

app.get("/api/notes", async (c) => {
  const { results } = await c.env.DB.prepare("SELECT id, body FROM notes ORDER BY id").all<Note>();
  return c.json(results);
});

app.post("/api/notes", async (c) => {
  const { body } = await c.req.json<{ body?: string }>();
  if (!body) return c.json({ error: "body is required" }, 400);
  const { meta } = await c.env.DB.prepare("INSERT INTO notes (body) VALUES (?)").bind(body).run();
  return c.json({ id: meta.last_row_id, body }, 201);
});

export default app;
