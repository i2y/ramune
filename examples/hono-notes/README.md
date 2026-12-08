# Notes with Hono

A small web app: an HTML page with a form, and a JSON API, both over `env.DB`
(SQLite with D1's API). The walkthrough is in the docs:
[Web apps with Hono](https://i2y.github.io/ramune/docs/apps/web/).

```bash
cd examples/hono-notes
ramune install
ramune serve app.ts
```

Then open http://localhost:3000/, or:

```bash
curl -X POST localhost:3000/api/notes -H 'content-type: application/json' -d '{"body":"Buy milk"}'
curl localhost:3000/api/notes
```

The notes live in `.ramune/data.db`. `ramune test` runs `app.test.ts`, which
calls the routes with `app.request()` and a stand-in for `env.DB`.
