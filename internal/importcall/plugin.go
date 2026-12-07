package importcall

import (
	"encoding/json"
	"os"
	"path/filepath"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// MetaArguments returns the source text of the arguments of the MetaBinding
// calls of the module of the file path, in the code of a program's entry
// (whose function binds MetaBinding to one that takes them): the path and,
// for the program's entry, true. The empty path stands for the code of the
// program's entry that has no file (standard input).
func MetaArguments(path string, entry bool) string {
	quoted, err := json.Marshal(path)
	if err != nil {
		panic(err) // a string always marshals
	}
	if entry {
		return string(quoted) + ", true"
	}
	return string(quoted)
}

// MetaPlugin returns an esbuild plugin for the bundle of a program's entry:
// it rewrites the import.meta of each JavaScript or TypeScript file the
// bundle loads (RewriteMeta) with the file's MetaArguments, so that each
// module of the bundle has its own import.meta object. The file entry, the
// one esbuild bundles from, is the module of name, the program's entry when
// main is true.
func MetaPlugin(entry, name string, main bool) esbuild.Plugin {
	// esbuild loads the entry from its real path.
	realEntry := entry
	if real, err := filepath.EvalSymlinks(entry); err == nil {
		realEntry = real
	}
	return esbuild.Plugin{
		Name: "ramune-import-meta",
		Setup: func(build esbuild.PluginBuild) {
			build.OnLoad(esbuild.OnLoadOptions{Filter: `\.[cm]?[jt]sx?$`, Namespace: "file"}, func(args esbuild.OnLoadArgs) (esbuild.OnLoadResult, error) {
				source, err := os.ReadFile(args.Path)
				if err != nil {
					return esbuild.OnLoadResult{}, err
				}
				path, isEntry := args.Path, false
				if args.Path == entry || args.Path == realEntry {
					path, isEntry = name, main
				}
				rewritten := RewriteMeta(string(source), args.Path, MetaArguments(path, isEntry))
				if rewritten == string(source) {
					return esbuild.OnLoadResult{}, nil // esbuild loads it as usual
				}
				return esbuild.OnLoadResult{Contents: &rewritten, Loader: loaderOf(args.Path), ResolveDir: filepath.Dir(args.Path)}, nil
			})
		},
	}
}

// loaderOf returns the esbuild loader of the JavaScript or TypeScript file
// path, as esbuild picks it by the file's extension.
func loaderOf(path string) esbuild.Loader {
	switch filepath.Ext(path) {
	case ".ts", ".mts", ".cts":
		return esbuild.LoaderTS
	case ".tsx":
		return esbuild.LoaderTSX
	case ".jsx":
		return esbuild.LoaderJSX
	}
	return esbuild.LoaderJS
}
