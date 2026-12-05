package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	rslintconfig "github.com/i2y/ramune/internal/rslint/config"
	"github.com/i2y/ramune/internal/rslint/config/discovery"
	"github.com/i2y/ramune/internal/rslint/configjs"
)

// defaultLintConfig is the config `ramune lint` uses when no rslint config
// governs the files: rslint's recommended JavaScript and TypeScript presets,
// as `rslint --init` writes them for a TypeScript project.
const defaultLintConfig = `import { defineConfig, js, ts } from '@rslint/core';

export default defineConfig([js.configs.recommended, ts.configs.recommended]);
`

// rslintConfigLoader loads rslint.config.{js,mjs,cjs,ts,mts,cts} for rslint's
// config discovery the way the rslint CLI's Node host does: it evaluates the
// module, awaits its default export and passes it through normalizeConfig.
// esbuild bundles the module with everything it imports, @rslint/core
// resolving to the config API bundled from the synced rslint sources, so the
// presets always match the vendored rules. The ramune binary runs the bundle:
// linking a JavaScript runtime into the toolchain would add some 60 MB to it.
type rslintConfigLoader struct {
	// loaded keeps each loaded candidate for ActivateConfigs.
	loaded map[string]loadedConfig
}

type loadedConfig struct {
	path string
	// entries is normalizeConfig's output, as JSON.
	entries string
}

func newRslintConfigLoader() *rslintConfigLoader {
	return &rslintConfigLoader{loaded: map[string]loadedConfig{}}
}

func (l *rslintConfigLoader) LoadConfigs(ctx context.Context, request discovery.ConfigLoadBatchRequest) (discovery.ConfigLoadBatchResponse, error) {
	modules := make([]configModule, len(request.Candidates))
	for i, candidate := range request.Candidates {
		modules[i] = configModule{specifier: candidate.ConfigPath, resolveDir: filepath.Dir(filepath.FromSlash(candidate.ConfigPath))}
	}
	outcomes, err := evaluateConfigModules(ctx, modules)
	if err != nil {
		return discovery.ConfigLoadBatchResponse{}, err
	}
	response := discovery.ConfigLoadBatchResponse{TransactionID: request.TransactionID}
	for i, candidate := range request.Candidates {
		outcome := outcomes[i]
		var config rslintconfig.RslintConfig
		if outcome.failure == nil {
			if err := json.Unmarshal([]byte(outcome.entries), &config); err != nil {
				outcome.failure = &discovery.ConfigModuleError{Message: err.Error(), Code: "invalid"}
			}
		}
		result := discovery.ConfigLoadResult{ID: candidate.ID}
		if outcome.failure != nil {
			result.Status, result.Error = "failed", outcome.failure
		} else {
			result.Status, result.Entries = "loaded", config
			l.loaded[candidate.ID] = loadedConfig{path: candidate.ConfigPath, entries: outcome.entries}
		}
		response.Results = append(response.Results, result)
	}
	return response, nil
}

// ActivateConfigs refuses configs that mount ESLint plugins. The rslint CLI
// runs their rules in Node workers, which ramune lint does not have; dropping
// them instead would report a clean result for rules that never ran.
func (l *rslintConfigLoader) ActivateConfigs(ctx context.Context, request discovery.ConfigActivationRequest) (discovery.ConfigActivationResponse, error) {
	for _, id := range request.EffectiveConfigIDs {
		config, ok := l.loaded[id]
		if !ok {
			return discovery.ConfigActivationResponse{}, fmt.Errorf("activate config %q: it was not loaded", id)
		}
		var entries []struct {
			EslintPlugins map[string]json.RawMessage `json:"eslintPlugins"`
		}
		if err := json.Unmarshal([]byte(config.entries), &entries); err != nil {
			return discovery.ConfigActivationResponse{}, fmt.Errorf("%s: %w", filepath.FromSlash(config.path), err)
		}
		var prefixes []string
		for _, entry := range entries {
			for prefix := range entry.EslintPlugins {
				if !slices.Contains(prefixes, prefix) {
					prefixes = append(prefixes, prefix)
				}
			}
		}
		if len(prefixes) > 0 {
			slices.Sort(prefixes)
			return discovery.ConfigActivationResponse{}, fmt.Errorf(
				"%s: ESLint plugins (%s) are not supported; ramune lint runs rslint's built-in rules only",
				filepath.FromSlash(config.path), strings.Join(prefixes, ", "))
		}
	}
	return discovery.ConfigActivationResponse{TransactionID: request.TransactionID}, nil
}

// defaultConfig evaluates defaultLintConfig.
func (l *rslintConfigLoader) defaultConfig(ctx context.Context, cwd string) (rslintconfig.RslintConfig, error) {
	outcomes, err := evaluateConfigModules(ctx, []configModule{{specifier: defaultConfigSpecifier, resolveDir: filepath.FromSlash(cwd)}})
	if err != nil {
		return nil, err
	}
	if failure := outcomes[0].failure; failure != nil {
		return nil, fmt.Errorf("default lint config: %s", failure.Message)
	}
	var config rslintconfig.RslintConfig
	if err := json.Unmarshal([]byte(outcomes[0].entries), &config); err != nil {
		return nil, fmt.Errorf("default lint config: %w", err)
	}
	return config, nil
}

const (
	defaultConfigSpecifier = "ramune:default-rslint-config"
	// configStateGlobal holds the loading stage and the result while a
	// config module runs.
	configStateGlobal = "__ramuneRslintConfig"
)

// configModule names a config module and the directory its specifier is
// resolved from.
type configModule struct {
	specifier  string
	resolveDir string
}

// configOutcome is a config module's normalized entries as JSON, or how it
// failed, with the rslint CLI's codes: "load" while the module is bundled or
// evaluated, "invalid" once normalizeConfig rejects what it exported.
type configOutcome struct {
	entries string
	failure *discovery.ConfigModuleError
}

// evaluateConfigModules evaluates modules in one ramune process, one after
// another as Node would import them. The error is reserved for failures that
// end discovery.
func evaluateConfigModules(ctx context.Context, modules []configModule) ([]configOutcome, error) {
	outcomes := make([]configOutcome, len(modules))
	var functions []string
	var evaluated []int
	for i, module := range modules {
		function, err := bundleConfigFunction(module)
		if err != nil {
			outcomes[i].failure = &discovery.ConfigModuleError{Message: err.Error(), Code: "load"}
			continue
		}
		functions = append(functions, function)
		evaluated = append(evaluated, i)
	}
	if len(functions) == 0 {
		return outcomes, nil
	}

	ramuneBin, err := ramuneExecutable()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "ramune-lint-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	resultPath := filepath.Join(dir, "result.json")
	// The script is CommonJS so that ramune run takes it as it is.
	scriptPath := filepath.Join(dir, "evaluate.cjs")
	script := `const evaluations = [
` + strings.Join(functions, ",\n") + `
];
(async () => {
  const results = [];
  for (const evaluate of evaluations) results.push(await evaluate());
  require("fs").writeFileSync(` + jsString(resultPath) + `, JSON.stringify(results));
})().then(
  // A timer or handle a config leaves open must not keep the process alive.
  () => process.exit(0),
  (error) => {
    console.error(error);
    process.exit(1);
  },
);
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		return nil, err
	}
	// Configs run in the current directory with the lint run's own
	// streams, as under the rslint CLI.
	cmd := exec.CommandContext(ctx, ramuneBin, "run", scriptPath)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("evaluate rslint configs with %s: %w", ramuneBin, err)
	}
	data, err := os.ReadFile(resultPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("evaluate rslint configs with %s: it exited before they settled", ramuneBin)
	}
	if err != nil {
		return nil, err
	}
	var results []struct {
		Entries *string `json:"entries"`
		Code    string  `json:"code"`
		Message string  `json:"message"`
	}
	if err := json.Unmarshal(data, &results); err != nil {
		return nil, fmt.Errorf("read rslint config results: %w", err)
	}
	if len(results) != len(evaluated) {
		return nil, fmt.Errorf("read rslint config results: got %d, want %d", len(results), len(evaluated))
	}
	for i, result := range results {
		if result.Entries != nil {
			outcomes[evaluated[i]].entries = *result.Entries
		} else {
			outcomes[evaluated[i]].failure = &discovery.ConfigModuleError{Message: result.Message, Code: result.Code}
		}
	}
	return outcomes, nil
}

// ramuneExecutable finds the ramune binary that evaluates rslint configs:
// the one that started this toolchain, one installed next to it, or one on
// PATH.
func ramuneExecutable() (string, error) {
	if path := os.Getenv("RAMUNE_EXECUTABLE"); path != "" {
		return path, nil
	}
	name := "ramune"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	if path, err := exec.LookPath("ramune"); err == nil {
		return path, nil
	}
	return "", errors.New("ramune not found: ramune lint evaluates rslint configs with it; install it next to ramune-toolchain or on PATH")
}

// bundleConfigFunction bundles a config module into a JavaScript async
// function that evaluates it and resolves to {entries} or {code, message},
// as evaluateConfigModules reads them.
func bundleConfigFunction(module configModule) (string, error) {
	// The module graph keeps ES module semantics, top-level await included,
	// so the bundle is an ES module. Node builtins are left external.
	entry := fmt.Sprintf(`import { __normalizeConfig } from "@rslint/core";
import * as config from %s;
const state = globalThis.%s;
const raw = await (config.default ?? config);
state.stage = "invalid";
state.entries = JSON.stringify(__normalizeConfig(raw));
`, jsString(module.specifier), configStateGlobal)
	bundled, err := esbuildBundle(api.BuildOptions{
		Stdin: &api.StdinOptions{
			Contents:   entry,
			ResolveDir: module.resolveDir,
			// .mjs: import its CommonJS dependencies the way Node does.
			Sourcefile: "ramune-rslint-config-loader.mjs",
			Loader:     api.LoaderJS,
		},
		Plugins: []api.Plugin{rslintCorePlugin, defaultConfigPlugin, moduleLocationPlugin},
	})
	if err != nil {
		return "", err
	}
	// The imports left are the Node builtins. Taking them from the runtime's
	// require leaves a script whose only module syntax is top-level await,
	// which an async function body accepts.
	script, err := esbuildBundle(api.BuildOptions{
		Stdin: &api.StdinOptions{
			Contents:   bundled,
			Sourcefile: "ramune-rslint-config.mjs",
			Loader:     api.LoaderJS,
		},
		Plugins: []api.Plugin{runtimeRequirePlugin},
	})
	if err != nil {
		return "", err
	}
	return `async () => {
const state = globalThis.` + configStateGlobal + ` = { stage: "load" };
try {
await (async () => {
` + script + `
})();
return { entries: state.entries };
} catch (error) {
return { code: state.stage, message: error instanceof Error ? error.message : String(error) };
} finally {
delete globalThis.` + configStateGlobal + `;
}
}`, nil
}

func esbuildBundle(options api.BuildOptions) (string, error) {
	options.Bundle = true
	options.Format = api.FormatESModule
	options.Platform = api.PlatformNode
	options.Target = api.ESNext
	options.Write = false
	options.LogLevel = api.LogLevelSilent
	result := api.Build(options)
	if len(result.Errors) > 0 {
		messages := make([]string, len(result.Errors))
		for i, m := range result.Errors {
			messages[i] = m.Text
			if loc := m.Location; loc != nil {
				messages[i] = fmt.Sprintf("%s:%d:%d: %s", loc.File, loc.Line, loc.Column+1, m.Text)
			}
		}
		return "", errors.New(strings.Join(messages, "\n"))
	}
	if len(result.OutputFiles) != 1 {
		return "", fmt.Errorf("esbuild wrote %d files, want 1", len(result.OutputFiles))
	}
	return string(result.OutputFiles[0].Contents), nil
}

// rslintCorePlugin resolves @rslint/core to the embedded config API, whatever
// version a project has installed, so configs see the presets of the rules
// ramune lint runs.
var rslintCorePlugin = api.Plugin{
	Name: "rslint-core",
	Setup: func(build api.PluginBuild) {
		build.OnResolve(api.OnResolveOptions{Filter: `^@rslint/core$`}, func(api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: "@rslint/core", Namespace: "rslint-core"}, nil
		})
		build.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "rslint-core"}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
			source := configjs.Source
			return api.OnLoadResult{Contents: &source, Loader: api.LoaderJS}, nil
		})
	},
}

var defaultConfigPlugin = api.Plugin{
	Name: "ramune-default-rslint-config",
	Setup: func(build api.PluginBuild) {
		build.OnResolve(api.OnResolveOptions{Filter: "^" + regexp.QuoteMeta(defaultConfigSpecifier) + "$"}, func(api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: defaultConfigSpecifier, Namespace: "ramune-default-config"}, nil
		})
		build.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "ramune-default-config"}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
			source := defaultLintConfig
			return api.OnLoadResult{Contents: &source, Loader: api.LoaderTS}, nil
		})
	},
}

var moduleLocationTokens = regexp.MustCompile(`import\.meta|__dirname|__filename`)

// moduleLocationPlugin gives every bundled file its own import.meta.url,
// import.meta.dirname and import.meta.filename (and __dirname and __filename,
// which a CommonJS module has), as Node does. A bundle has one scope for all
// of them, so they are substituted per file with a define.
var moduleLocationPlugin = api.Plugin{
	Name: "module-location",
	Setup: func(build api.PluginBuild) {
		build.OnLoad(api.OnLoadOptions{Filter: `\.[cm]?[jt]sx?$`, Namespace: "file"}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			source, err := os.ReadFile(args.Path)
			if err != nil {
				return api.OnLoadResult{}, err
			}
			if !moduleLocationTokens.Match(source) {
				return api.OnLoadResult{}, nil // esbuild loads it as usual
			}
			loader := api.LoaderJS
			switch filepath.Ext(args.Path) {
			case ".ts", ".mts", ".cts":
				loader = api.LoaderTS
			case ".tsx":
				loader = api.LoaderTSX
			case ".jsx":
				loader = api.LoaderJSX
			}
			dir := filepath.Dir(args.Path)
			result := api.Transform(string(source), api.TransformOptions{
				Loader:     loader,
				Sourcefile: args.Path,
				Define: map[string]string{
					"import.meta.url":      jsString(fileURL(args.Path)),
					"import.meta.dirname":  jsString(dir),
					"import.meta.filename": jsString(args.Path),
					"__dirname":            jsString(dir),
					"__filename":           jsString(args.Path),
				},
				LogLevel: api.LogLevelSilent,
			})
			if len(result.Errors) > 0 {
				return api.OnLoadResult{Errors: result.Errors}, nil
			}
			code := string(result.Code)
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderJS, ResolveDir: dir}, nil
		})
	},
}

// runtimeRequirePlugin turns every import of the module it bundles into a
// CommonJS module that takes its exports from the runtime's require.
var runtimeRequirePlugin = api.Plugin{
	Name: "runtime-require",
	Setup: func(build api.PluginBuild) {
		build.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			return api.OnResolveResult{Path: args.Path, Namespace: "runtime-require"}, nil
		})
		build.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "runtime-require"}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			source := "module.exports = globalThis.require(" + jsString(args.Path) + ");\n"
			return api.OnLoadResult{Contents: &source, Loader: api.LoaderJS}, nil
		})
	},
}

func fileURL(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // a Windows drive path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// jsString quotes s as a JavaScript string literal.
func jsString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err) // a string always marshals
	}
	return string(b)
}
