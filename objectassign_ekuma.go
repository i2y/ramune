//go:build !jsc

package ramune

import _ "embed"

// objectAssignJS makes Object.assign of the realm it is evaluated in a
// function that does not crash Ekuma v0.5.0 (see the script).
//
//go:embed objectassign_ekuma.js
var objectAssignJS string

// objectAssignScriptName names the script in Ekuma's traces, which leave its
// calls out (see stackTraceScriptName).
const objectAssignScriptName = "node:internal/ramune/object_assign"

// objectAssignScript replaces Object.assign in a realm (see
// installRealmBuiltins).
var objectAssignScript = &realmScript{name: objectAssignScriptName, source: objectAssignJS, what: "Object.assign"}
