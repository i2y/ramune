// Records what npm's own modules answer for the cases of npmrc_test.go:
//   node gen.js "$(npm root -g)/npm" > npmrc.json
// (npm 11.21.3: ini 6.0.0, @npmcli/config 10.14.1, npm-registry-fetch 19.1.1)
'use strict';
const fs = require('fs');
const os = require('os');
const path = require('path');
const npmDir = process.argv[2];
const mod = (p) => require(path.join(npmDir, 'node_modules', p));
const ini = mod('ini');
const envReplace = mod('@npmcli/config/lib/env-replace.js');
const nerfDart = mod('@npmcli/config/lib/nerf-dart.js');
const Config = mod('@npmcli/config');
const { definitions, flatten, nerfDarts, shorthands } = mod('@npmcli/config/lib/definitions');
const regFetch = mod('npm-registry-fetch');
const { minimatch, Minimatch } = mod('minimatch');
const mapWorkspaces = mod('@npmcli/map-workspaces');
const cases = require('./cases.json');

const header = (a) => (a.token ? 'Bearer ' + a.token : a.auth ? 'Basic ' + a.auth : '');
const authHeader = (uri, opts) => {
  try {
    return header(regFetch.getAuth(uri, opts));
  } catch {
    return 'error';
  }
};

const main = async () => {
  const out = { ini: [], envReplace: [], nerfDart: [], auth: [], config: [], minimatch: [], braces: [], canon: [], classes: [], workspaces: [] };
  for (const src of cases.ini) {
    let top = null;
    try {
      top = {};
      // The keys outside sections, which are the ones npm reads; sections
      // are objects without a prototype.
      for (const [k, v] of Object.entries(ini.parse(src))) {
        if (v !== null && typeof v === 'object' && Object.getPrototypeOf(v) === null) continue;
        top[k] = v;
      }
    } catch {
      top = 'error';
    }
    out.ini.push({ src, top });
  }
  for (const [s, env] of cases.envReplace) out.envReplace.push({ s, env, out: envReplace(s, env) });
  for (const u of cases.nerfDart) out.nerfDart.push({ url: u, out: nerfDart(u) });
  for (const { uri, spec, name } of cases.auth) {
    out.auth.push({ uri, spec, name, header: authHeader(uri, { ...cases.authConfig, spec }) });
  }

  // Whole configurations: the files under a root, npm's load, validate and
  // flat options, and what npm-registry-fetch makes of them.
  for (const c of cases.config) {
    const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'npmrc-')));
    const sub = (s) => s.replaceAll('{root}', root);
    for (const [f, text] of Object.entries(c.files || {})) {
      fs.mkdirSync(path.dirname(path.join(root, f)), { recursive: true });
      fs.writeFileSync(path.join(root, f), sub(text));
    }
    fs.mkdirSync(path.join(root, c.cwd), { recursive: true });
    const env = { HOME: path.join(root, 'home') };
    for (const [k, v] of Object.entries(c.env || {})) env[k] = sub(v);
    let result;
    try {
      const config = new Config({
        definitions, flatten, nerfDarts, shorthands,
        npmPath: path.join(root, 'npm'),
        env,
        argv: [process.execPath, 'npm'],
        execPath: path.join(root, 'prefix', 'bin', 'node'),
        cwd: path.join(root, c.cwd),
        warn: false,
      });
      await config.load();
      config.validate();
      const flat = config.flat;
      result = {
        registry: flat.registry,
        rejectUnauthorized: flat.strictSSL === undefined || flat.strictSSL === null
          ? env.NODE_TLS_REJECT_UNAUTHORIZED !== '0' : flat.strictSSL !== false,
        ca: flat.ca ?? null,
        cert: flat.cert ?? null,
        key: flat.key ?? null,
        proxy: flat.httpsProxy || flat.proxy || null,
        noProxy: flat.noProxy || null,
        replaceRegistryHost: flat.replaceRegistryHost,
        localPrefix: config.localPrefix,
        member: (config.get('workspace', 'default') || [])[0] ?? null,
        registries: (c.names || []).map((n) => regFetch.pickRegistry(n, flat)),
        auth: (c.auth || []).map(({ uri, spec }) => authHeader(uri, { ...flat, spec })),
      };
    } catch (e) {
      result = { error: e.code || 'error' };
    }
    fs.rmSync(root, { recursive: true, force: true });
    out.config.push({ ...c, result: JSON.parse(JSON.stringify(result).replaceAll(root, '{root}')) });
  }
  // minimatch(path, pattern, {dot, partial, nocase}) for each pattern and
  // path: one string of 0s and 1s over the paths per (dot, partial, nocase).
  for (const pattern of cases.minimatch.patterns) {
    const results = [];
    for (const dot of [false, true]) {
      for (const partial of [false, true]) {
        for (const nocase of [false, true]) {
          results.push(cases.minimatch.paths.map((p) => (minimatch(p, pattern, { dot, partial, nocase }) ? '1' : '0')).join(''));
        }
      }
    }
    out.minimatch.push({ pattern, results });
  }
  // minimatch's brace expansions, without duplicates as Minimatch keeps them,
  // and glob's, with its braceExpandMax, where they differ. A long one is its
  // number of patterns and the SHA-256 of the patterns joined by NULs.
  const digest = (r) => (r.length > 100
    ? { count: r.length, sha256: require('crypto').createHash('sha256').update(r.join('\0')).digest('hex') }
    : { result: r });
  for (const pattern of cases.braces) {
    const r = [...new Set(minimatch.braceExpand(pattern))];
    const g = [...new Set(minimatch.braceExpand(pattern, { braceExpandMax: 10_000 }))];
    const c = { pattern, ...digest(r) };
    if (g.length !== r.length || g.some((s, i) => s !== r[i])) {
      c.glob = digest(g);
    }
    out.braces.push(c);
  }
  // Canonicalize of each code unit for a regular expression with the i
  // flag and without the u flag, where it is not the unit itself.
  for (let u = 0; u < 0x10000; u++) {
    const up = String.fromCharCode(u).toUpperCase();
    const cu = up.length === 1 ? up.charCodeAt(0) : u;
    if (cu !== u && !(u >= 128 && cu < 128)) out.canon.push(u, cu);
  }
  // The code units (outside the surrogates, and not /) that a one-part
  // pattern matches as glob's Ignore matches, with dot and nocase: ranges.
  for (const pattern of cases.classes) {
    const mm = new Minimatch(pattern, { dot: true, nocase: true });
    const ranges = [];
    for (let u = 0; u < 0x10000; u++) {
      if ((u >= 0xd800 && u < 0xe000) || u === 0x2f || !mm.match(String.fromCharCode(u))) continue;
      const last = ranges[ranges.length - 1];
      if (last && last[1] === u - 1) last[1] = u;
      else ranges.push([u, u]);
    }
    out.classes.push({ pattern, ranges });
  }
  // mapWorkspaces over trees whose every directory has a package.json
  // named after its path: the directories it lists.
  for (const c of cases.workspaces) {
    const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'ws-')));
    for (const d of c.tree) {
      fs.mkdirSync(path.join(root, d), { recursive: true });
      fs.writeFileSync(path.join(root, d, 'package.json'), JSON.stringify({ name: d.replaceAll('/', '-') }));
    }
    for (const d of c.bare || []) fs.mkdirSync(path.join(root, d), { recursive: true });
    let result;
    try {
      const ws = await mapWorkspaces({ cwd: root, pkg: { workspaces: c.workspaces } });
      result = [...ws.values()].map((p) => path.relative(root, p)).sort();
    } catch (e) {
      result = { error: e.code || 'error' };
    }
    fs.rmSync(root, { recursive: true, force: true });
    out.workspaces.push({ ...c, result });
  }
  console.log(JSON.stringify(out, null, 1));
};
main();
