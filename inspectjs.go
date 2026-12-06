package ramune

import _ "embed"

// inspectShimsJS installs the primordials and internal-module shims required
// by Node.js's util.inspect implementation.
//
//go:embed inspect_shims.js
var inspectShimsJS string

// inspectLazyJS reconstructs primordials and Node's internal modules from
// the startup snapshots immediately before the inspect module runs. It is not
// evaluated at Runtime construction.
//
//go:embed inspect_lazy.js
var inspectLazyJS string

// inspectNodeJS is Node.js v26.14.0's lib/internal/util/inspect.js in Node's
// internal-module wrapper, a function expression that the internal-module
// loader evaluates and calls like the other modules of nodelib/.
//
//go:embed inspect_node.js
var inspectNodeJS string

// consoleRuntimeJS is the shared Console Standard implementation. It uses the
// inspection API of inspectNodeJS.
//
//go:embed console_runtime.js
var consoleRuntimeJS string
