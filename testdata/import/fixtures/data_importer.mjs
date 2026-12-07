// An ES module that imports the modules of data: URLs (cases1.js).
import value from 'data:text/javascript,export default 41 + 1';
import json from 'data:application/json,{"j":true}' with { type: 'json' };
export { value, json };
