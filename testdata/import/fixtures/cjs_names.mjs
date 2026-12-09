// An ES module that declares the names a CommonJS module's wrapper binds, as an ES module
// may: it has none of those bindings.
import path from 'path';
import { fileURLToPath } from 'url';
import { createRequire } from 'module';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const require = createRequire(import.meta.url);
let exports = 'own exports';
export const module = 'own module';
export { exports };
export const dirname = __dirname;
export const filename = __filename;
export const requireType = typeof require;
export const sep = require('path').sep === path.sep;
export const shorthand = Object.keys({ module, exports, require });
export function inner(module) {
  const { exports, require: required = 'default' } = module;
  return [exports, required];
}
