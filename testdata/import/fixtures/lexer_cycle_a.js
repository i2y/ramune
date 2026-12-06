exports.a = 1;
0 && (module.exports = { ...require('./lexer_cycle_b.js'), ...require('./lexer_cycle_c.js') });
