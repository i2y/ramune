// Records node-semver's and npm-pick-manifest's answers for semver_test.go:
//
//   node internal/registry/testdata/semver/gen.js > internal/registry/testdata/semver/node.json
//
// NPM_MODULES names npm's node_modules directory (default: Homebrew's npm
// 11.21.3, whose semver is 7.8.6 and npm-pick-manifest 11.0.3).
'use strict';
const path = require('path');
const modules = process.env.NPM_MODULES || '/opt/homebrew/lib/node_modules/npm/node_modules';
const semver = require(path.join(modules, 'semver'));
const pickManifest = require(path.join(modules, 'npm-pick-manifest'));

const versions = [
  '0.0.0', '0.0.0-0', '0.0.1', '0.0.3', '0.0.4', '0.0.4-0', '0.1.0', '0.2.3', '0.2.9', '0.3.0',
  '0.3.0-alpha', '1.0.0-alpha', '1.0.0-alpha.1', '1.0.0-alpha.beta', '1.0.0-beta', '1.0.0-beta.2',
  '1.0.0-beta.11', '1.0.0-rc.1', '1.0.0', '1.2.2', '1.2.3-beta.2', '1.2.3-beta.9', '1.2.3-beta.10',
  '1.2.3', '1.2.4-alpha', '1.2.4', '1.2.5', '1.3.0-0', '1.3.0', '1.9.9', '2.0.0-0', '2.0.0-beta',
  '2.0.0', '2.1.2', '2.3.4', '2.3.5', '2.4.0', '2.5.0', '3.0.0', '3.25.0', '4.0.0', '5.0.0', '7.2.3',
  '7.2.4', 'v1.2.3', '=1.2.3', ' 1.2.3 ', '1.2.3+build.1', '01.2.3', '1.2.3beta', '1.2', 'x', '',
  '1.2.3-01', '1.2.3-1', '9007199254740991.0.0', '9007199254740992.0.0', '1.2.3-9007199254740993',
  '1.2.3-x.7.z.92', '1.2.3--', '1.2.3-a-b', '1.0.0-0.3.7', '1.0.0-x-y-z.--',
];

const ranges = [
  '', '*', 'x', 'X', 'latest', '1', '1.x', '1.X', '1.2', '1.2.x', '1.2.3', '=1.2.3', 'v1.2.3', '^1.2.3',
  '^0.2.3', '^0.0.3', '^0.0', '^0', '^1.2', '^1.x', '^0.x', '^0.0.x', '~1.2.3', '~1.2', '~1', '~0',
  '~>1.2', '~ 1.2.3', '^ 1.2.3', '>1', '>1.2', '>=1.2', '<=1', '<=1.2', '<1.2', '<1', '>=1.2.3 <2.0.0',
  '>= 2.1.2 < 3.0.0', '1.2.3 - 2.3.4', '1.2 - 2.3.4', '1.2.3 - 2.3', '1.2.3 - 2', '1 - 2', '^1.2.3-beta.2',
  '~1.2.3-beta.2', '>=1.0.0-alpha', '1.2.3-beta.10', '^3.25 || ^4.0', '1.x || >=2.5.0 || 5.0.0 - 7.2.3',
  '<0.0.0-0', '>*', '<*', '*.*.*', '1.*.3', 'x.1', '1.2.3+build', '^1.2.3+build.5', '>=1.2.3+abc',
  '01.02.03', '1.2.3beta', '1.2.3-01', '>=0.0.0', '>=0.0.0-0', '^0.0.0', '^0.0.0-0', '~0.0.0', '>=1 <=1',
  '1 || 2', '|| 1', '1 ||', 'garbage', 'next', '> 1.2.3 < 1.2.5', '>=1.2.3\t<1.5', '  ^1.0.0  ',
  '^v1.2.3', '^=1.2.3', '>=1.2.3-beta <1.2.4', '1.2.3 - 1.2.4-rc.1', '<1.2.3-0', '^1.2.3-0', '2.x.x',
  '~2.x', '^2.x.x', '>2.x', '<2.x', '<=2.x', '=2.x', '*||1', '1.0.0 || <0.0.0-0', '<0.0.0-0 || <0.0.0-0',
  '>=1.2.3 <1.2.3', '>1.2.3 <=1.2.3', '>=1.2.3 <=1.2.3', '1.2.3 1.2.4', '^1.2.3 ~1.2.5', '>= 1.2.3',
  '>=  1.2.3', '~> 1.2', '^1.2.3 || garbage', '1.2.3 - ', '- 1.2.3', '^01.2.3', '>=09.0.0',
  '1.0.0 - 2.0.0 || 3', '>=1.0.0 <2.0.0 || >=3.0.0 <4.0.0', '^0.1.0 || ^0.2.0', '~0.0.1', '0.x', '0',
  '^9007199254740991.0.0', '<=1.2.3-beta.2', '>1.2.3-beta.2', '<1.2.3-beta.10', '1.2.3-beta.2 - 1.2.3',
];

const modes = { loose: { loose: true }, strict: {}, pre: { includePrerelease: true } };
const out = { versions, ranges, satisfies: {}, validRange: {}, validVersion: {}, clean: {}, pick: [] };
for (const [name, opts] of Object.entries(modes)) {
  out.satisfies[name] = ranges.map((r) => versions.map((v) => (semver.satisfies(v, r, opts) ? '1' : '0')).join(''));
  out.validRange[name] = ranges.map((r) => semver.validRange(r, opts));
}
out.validVersion.loose = versions.map((v) => semver.valid(v, { loose: true }));
out.validVersion.strict = versions.map((v) => semver.valid(v));
out.clean = versions.map((v) => semver.clean(v, { loose: true }));
// compare: one row per loose-valid version, a character per other version
// (- less, 0 equal, + greater).
out.compareVersions = versions.filter((v) => semver.valid(v, { loose: true }));
out.compare = out.compareVersions.map((a) => out.compareVersions.map((b) => '-0+'[semver.compare(a, b, { loose: true }) + 1]).join(''));
// subset: one row per sub range, a character per range of ranges
// (1 subset, 0 not, t throws).
out.subsetRanges = ['^1.2.3', '^0.2.3', '^0.0.3', '^1.2.3-beta.2', '^1.0.0', '^2.0.0', '^0.0.0', '^3.25.0', '^4.0.0', '1.2.3', '>=1.2.3 <2'];
out.subset = out.subsetRanges.map((sub) => ranges.map((dom) => {
  try { return semver.subset(sub, dom, { loose: true }) ? '1' : '0'; } catch (e) { return 't'; }
}).join(''));

// intersects: per mode, one row per range of intersectRanges, a character
// per range of ranges (1 intersects, 0 not, t throws), as Arborist's
// overrides call it.
out.intersectRanges = ['', '*', '1.2.3', '=1.2.3', '^1.2.3', '~1.2', '1.x', '2.x', '<2', '>=1.2.3 <2.0.0', '<1.0.0',
  '>2.0.0', '>1.2.3', '<=1.2.3', '1.x || >=2.5.0', '<0.0.0-0', '>=0.0.0', '1.2.3-beta.2', '^1.2.3-beta.2',
  '>=1.0.0-alpha', '^0.0.3', '<1.2.3-0', '>=1.2.3 <1.2.3', '1.2.3 - 2.3.4', '>=1.2.3-beta <1.2.4', '>=2.0.0-0',
  'latest', 'garbage', '01.2.3'];
out.intersects = {};
for (const [name, opts] of Object.entries(modes)) {
  out.intersects[name] = out.intersectRanges.map((r1) => ranges.map((r2) => {
    try { return semver.intersects(r1, r2, opts) ? '1' : '0'; } catch (e) { return 't'; }
  }).join(''));
}

// pick-manifest: which version npm picks for a spec.
const manifest = (v, extra) => Object.assign({ name: 'p', version: v, dist: { tarball: 'https://r/p-' + v + '.tgz' } }, extra);
const packuments = {
  plain: { versions: ['1.0.0', '1.1.0', '1.2.0', '2.0.0-beta.1', '2.0.0', '2.1.0', '3.0.0-rc.1'], latest: '2.0.0', tags: { next: '3.0.0-rc.1', old: '1.1.0' } },
  deprecated: { versions: ['1.0.0', '1.1.0', '1.2.0'], latest: '1.2.0', deprecated: ['1.2.0', '1.1.0'] },
  alldeprecated: { versions: ['1.0.0', '1.1.0'], latest: '1.1.0', deprecated: ['1.0.0', '1.1.0'] },
  engines: { versions: ['1.0.0', '1.1.0', '1.2.0'], latest: '1.2.0', engines: { '1.2.0': '>=99', '1.1.0': '>=18' } },
  prelatest: { versions: ['1.0.0', '2.0.0-beta.1'], latest: '2.0.0-beta.1' },
  nolatest: { versions: ['1.0.0', '1.5.0'], latest: null },
};
const specs = ['', '*', 'latest', 'next', 'old', '^1.0.0', '1.1.0', '^2.0.0', '>=1', '2.0.0-beta.1', '^2.0.0-beta.1', '<2', 'nope', '9.9.9', '^9', '1.x', '>=2.0.0-0'];
for (const [pname, p] of Object.entries(packuments)) {
  const packument = { name: 'p', 'dist-tags': Object.assign({}, p.latest ? { latest: p.latest } : {}, p.tags || {}), versions: {} };
  for (const v of p.versions) {
    const extra = {};
    if ((p.deprecated || []).includes(v)) extra.deprecated = 'old';
    if (p.engines && p.engines[v]) extra.engines = { node: p.engines[v] };
    packument.versions[v] = manifest(v, extra);
  }
  for (const spec of specs) {
    let r;
    try { r = pickManifest(packument, spec, { nodeVersion: 'v26.14.0' }).version; } catch (e) { r = 'error:' + e.code; }
    out.pick.push({ packument: pname, spec, result: r });
  }
}
out.packuments = packuments;
process.stdout.write(JSON.stringify(out, null, 1) + '\n');
