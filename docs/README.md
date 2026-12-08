# Ramune landing page

Static page served from GitHub Pages at `https://i2y.github.io/ramune/`. The
documentation it links to is built from `../website/` (see its `build.sh`).

Source lives in `src/`, prerendered via `react-dom/server` and bundled for the
client via esbuild. The workflow that publishes the site builds the generated
artifacts (`index.html`, `bundle.js`, `llms.txt`, `llms-full.txt`) again; the
committed copies let the page be previewed without a build.

## Build

```sh
npm install
npm run build
```

Runs three steps:

1. `prerender` — React SSG via `react-dom/server.renderToStaticMarkup`,
   injects the static HTML into `src/index.template.html` at the
   `<!--SSG_CONTENT-->` marker, writes `index.html`.
2. `bundle` — esbuild IIFE → `bundle.js` (client hydration bundle).
3. `sync-llms` — copies root `../llms.txt` / `../llms-full.txt` into `docs/`
   so GitHub Pages serves them at `/ramune/llms.txt` etc.

Commit `index.html`, `bundle.js`, `llms.txt`, `llms-full.txt` along with any
source changes.

## Local preview

```sh
npm run serve
# http://localhost:8000
```

## Edit

- Copy lives in `src/variant-b.jsx`. EN/JA strings are paired via `tr('en','ja')`.
- Design tokens (`RAMUNE_BLUE`, `RAMUNE_AQUA`, `RAMUNE_INK`) are in `src/shared.jsx`.
- `src/app.jsx` mounts `<LangProvider><VariantB /></LangProvider>` via `hydrateRoot`.
- `src/prerender.jsx` is the Node-side entry used by the SSG pass.
- `src/index.template.html` is the HTML shell; `<!--SSG_CONTENT-->` gets
  replaced by the prerendered body. `index.html` is a pure build artifact —
  edit the template, not the output.

## Watch mode

```sh
npm run dev
```

Rebuilds `bundle.js` with sourcemaps on every source change. Does **not**
re-run `prerender`, so `index.html` stays pinned to the last `npm run build`
output while you iterate on the client bundle.

For a full end-to-end hydration check run `npm run build && npm run serve`,
open the site in DevTools, and watch for `Hydration failed` / `did not match`
warnings.

## Deploy

The workflow `.github/workflows/pages.yml` builds this page (`npm ci && npm run
build`) and the documentation of `../website/` (Zensical, served under
`/ramune/docs/` and `/ramune/docs/ja/`), puts them together and publishes them
to GitHub Pages on every push to `main` that touches either. Pages takes its
source from "GitHub Actions" in the repository's settings. The links of the
page into the documentation are relative (`docs/...`, `docs/ja/...` in
Japanese), so open the built site, not this directory alone, to follow them.

## AI crawlers / WebFetch

- `index.html` embeds the full landing prose post-prerender, so tools without
  JS execution (Claude WebFetch, LLM crawlers, SEO bots) see the complete
  content instead of an empty `<div id="root">`.
- `robots.txt` points crawlers at `sitemap.xml`.
- `llms.txt` / `llms-full.txt` mirror the repo-root copies (per
  [llmstxt.org](https://llmstxt.org/) convention).
