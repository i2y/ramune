// A module and the module it imports each have their own import.meta.
import { meta as imported } from './meta.mjs';
export const meta = import.meta;
export { imported };
