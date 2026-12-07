// import.meta of a TypeScript ES module.
const meta: ImportMeta = import.meta;
export const url: string = meta.url;
export const filename: string | undefined = meta.filename;
export const dirname: string | undefined = meta.dirname;
export const main: boolean = meta.main;
