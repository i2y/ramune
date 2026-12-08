package importcall

import (
	"regexp"
	"strconv"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// NodeConditions returns the conditions under which the bundle of a program
// resolves the exports and imports of packages: those of Node v26, as the
// runtime's own loader has them (inspect_lazy.js), where esbuild adds
// "import" to an import's and "require" to a require()'s, and "default" is
// always on. Naming "import" here would make a require() of a package that
// has both entries take its ES module one.
func NodeConditions() []string {
	return []string{"node", "module-sync"}
}

// NodeMainFields returns the package.json fields from which the bundle of a
// program takes the entry of a package that has no exports: Node's, "main"
// alone. A "module" field, which bundlers read and Node does not, would give
// a require() of the package its ES module.
func NodeMainFields() []string {
	return []string{"main"}
}

// Build runs esbuild.Build with options. Node resolves a require() when it
// runs, so a require() of a package that is missing, or whose exports have
// no entry for require(), throws only if it runs, where esbuild fails the
// whole bundle. When esbuild cannot resolve the path of a package, Build
// adds to options a plugin that leaves each require() of that package that
// esbuild cannot resolve to the runtime, and builds again. The plugin stays
// in options for the caller's later builds. It resolves each require() of
// those packages a second time, through a resolver of its own that reads the
// directories again, so a program whose packages all resolve is built once,
// without it.
func Build(options *esbuild.BuildOptions) esbuild.BuildResult {
	result := esbuild.Build(*options)
	paths := unresolvedPackages(result.Errors)
	if len(paths) == 0 {
		return result
	}
	plugins := options.Plugins[:len(options.Plugins):len(options.Plugins)]
	options.Plugins = append(plugins, requirePlugin(paths))
	return esbuild.Build(*options)
}

// unresolvedMessage matches the error esbuild reports for an import path
// that it cannot resolve (ResolveFailureErrorTextSuggestionNotes in
// internal/bundler), the path quoted as Go quotes it.
var unresolvedMessage = regexp.MustCompile(`^Could not resolve ("(?:[^"\\]|\\.)*")$`)

// unresolvedPackages returns the package paths among the import paths that
// errors say esbuild could not resolve.
func unresolvedPackages(errors []esbuild.Message) map[string]bool {
	var paths map[string]bool
	for _, msg := range errors {
		m := unresolvedMessage.FindStringSubmatch(msg.Text)
		if m == nil {
			continue
		}
		path, err := strconv.Unquote(m[1])
		if err != nil || !packagePath.MatchString(path) {
			continue
		}
		if paths == nil {
			paths = map[string]bool{}
		}
		paths[path] = true
	}
	return paths
}

// packagePath matches the paths that requirePlugin leaves to the runtime:
// package names only. A relative path would resolve at run time from the
// program's entry, not from the module that requires it, and so would a
// package's own "#" imports.
var packagePath = regexp.MustCompile(`^[^./#]`)

// requirePlugin returns an esbuild plugin that marks external each require()
// of the given package paths that esbuild cannot resolve. The runtime then
// resolves it when it runs, from the program's entry, as it resolves a
// require() in a try block, which esbuild leaves alone: a package installed
// in a nested node_modules folder only is not found from there.
func requirePlugin(paths map[string]bool) esbuild.Plugin {
	return esbuild.Plugin{
		Name: "ramune-require",
		Setup: func(build esbuild.PluginBuild) {
			build.OnResolve(esbuild.OnResolveOptions{Filter: packagePath.String()}, func(args esbuild.OnResolveArgs) (esbuild.OnResolveResult, error) {
				if args.Kind != esbuild.ResolveJSRequireCall || !paths[args.Path] {
					return esbuild.OnResolveResult{}, nil
				}
				if _, again := args.PluginData.(esbuildResolves); again {
					return esbuild.OnResolveResult{}, nil
				}
				// The same path can resolve from another module.
				resolved := build.Resolve(args.Path, esbuild.ResolveOptions{
					Importer:   args.Importer,
					Namespace:  args.Namespace,
					ResolveDir: args.ResolveDir,
					Kind:       args.Kind,
					PluginData: esbuildResolves{},
					With:       args.With,
				})
				if len(resolved.Errors) == 0 {
					return esbuild.OnResolveResult{}, nil // esbuild resolves it as usual
				}
				return esbuild.OnResolveResult{Path: args.Path, External: true}, nil
			})
		},
	}
}

// esbuildResolves marks the resolution requirePlugin asks of esbuild, which
// the plugin leaves to esbuild's own.
type esbuildResolves struct{}
