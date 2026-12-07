// An ES module whose static import has a query, for the cases of modules per URL (cases1.js).
import { count, url } from './url_module.mjs?static';
export { count, url };
