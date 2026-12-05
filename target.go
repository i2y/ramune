package ramune

import (
	"github.com/evanw/esbuild/pkg/api"
	"github.com/i2y/ramune/internal/tsgo/core"
)

// esbuildTarget returns the esbuild JS target. JavaScriptCore and Ekuma
// both run modern JavaScript, so nothing is lowered.
func esbuildTarget() api.Target { return api.ESNext }

// tsgoTarget mirrors esbuildTarget for the tsgo-backed TS->JS path.
func tsgoTarget() core.ScriptTarget { return core.ScriptTargetESNext }
