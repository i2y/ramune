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
  const out = { ini: [], envReplace: [], nerfDart: [], auth: [], config: [] };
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
        registries: (c.names || []).map((n) => regFetch.pickRegistry(n, flat)),
        auth: (c.auth || []).map(({ uri, spec }) => authHeader(uri, { ...flat, spec })),
      };
    } catch (e) {
      result = { error: e.code || 'error' };
    }
    fs.rmSync(root, { recursive: true, force: true });
    out.config.push({ ...c, result: JSON.parse(JSON.stringify(result).replaceAll(root, '{root}')) });
  }
  console.log(JSON.stringify(out, null, 1));
};
main();
