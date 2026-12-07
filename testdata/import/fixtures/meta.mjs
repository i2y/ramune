// import.meta of an ES module that import() loads (cases1.js).
export const meta = import.meta;
export function again() {
  return import.meta;
}
