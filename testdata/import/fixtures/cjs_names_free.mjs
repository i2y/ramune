// An ES module that uses the names a CommonJS module's wrapper binds without declaring
// them: they are not defined.
export const types = [typeof exports, typeof require, typeof module, typeof __filename, typeof __dirname];
export function callRequire() {
  try {
    require('path');
    return 'called';
  } catch (e) {
    return e.name;
  }
}
