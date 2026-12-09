// A TypeScript ES module that declares __dirname with a type.
import path from 'path';
import { fileURLToPath } from 'url';

const __dirname: string = path.dirname(fileURLToPath(import.meta.url));
export const dirnameIsFixtures: boolean = path.basename(__dirname) === 'fixtures';
