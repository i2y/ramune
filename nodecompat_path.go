package ramune

import (
	"fmt"
	"runtime"

	"github.com/i2y/ramune/internal/nodepath"
)

// loaderPath is the path module of the runtime's own module loaders
// (nodecompat.go): Node's path.win32 on Windows and path.posix elsewhere,
// as Node's loaders have it.
var loaderPath = func() nodepath.Path {
	if runtime.GOOS == "windows" {
		return nodepath.Win32
	}
	return nodepath.Posix
}()

// pathNatives are the natives of the loaders' path functions
// (nodecompat.go), which validate their arguments as Node's functions do
// and pass them strings only.
var pathNatives = map[string]GoFunc{
	// __go_path_resolve(...paths) is path.resolve(...paths), or, where Node
	// reads a working directory, [device], the device whose directory it
	// reads: '' for process.cwd(), or a drive on Windows.
	"__go_path_resolve": func(args []any) (any, error) {
		paths, err := pathArguments(args)
		if err != nil {
			return nil, err
		}
		resolved, device, ok := loaderPath.Resolve(paths, nil)
		if !ok {
			return jsArray{device}, nil
		}
		return resolved, nil
	},
	// __go_path_resolve_in(dir, ...paths) is path.resolve(...paths) where
	// the working directory Node reads is dir.
	"__go_path_resolve_in": func(args []any) (any, error) {
		paths, err := pathArguments(args)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, fmt.Errorf("path.resolve: no working directory")
		}
		resolved, _, ok := loaderPath.Resolve(paths[1:], &paths[0])
		if !ok {
			return nil, fmt.Errorf("path.resolve: the working directory did not resolve the path")
		}
		return resolved, nil
	},
	"__go_path_join": func(args []any) (any, error) {
		paths, err := pathArguments(args)
		if err != nil {
			return nil, err
		}
		return loaderPath.Join(paths), nil
	},
	"__go_path_normalize":   pathNative(loaderPath.Normalize),
	"__go_path_dirname":     pathNative(loaderPath.Dirname),
	"__go_path_basename":    pathNative(loaderPath.Basename),
	"__go_path_extname":     pathNative(loaderPath.Extname),
	"__go_path_is_absolute": pathNative(loaderPath.IsAbsolute),
}

// pathNative is the native of a path function of one string.
func pathNative[T any](fn func(string) T) GoFunc {
	return func(args []any) (any, error) {
		paths, err := pathArguments(args)
		if err != nil {
			return nil, err
		}
		if len(paths) != 1 {
			return nil, fmt.Errorf("path: %d arguments where 1 is expected", len(paths))
		}
		return fn(paths[0]), nil
	}
}

// pathArguments are the arguments of a path native, which are strings.
func pathArguments(args []any) ([]string, error) {
	paths := make([]string, len(args))
	for i, arg := range args {
		s, ok := arg.(string)
		if !ok {
			return nil, fmt.Errorf("path: argument %d is not a string", i)
		}
		paths[i] = s
	}
	return paths, nil
}

func goHrtime(args []any) (any, error) {
	// Node's high-resolution time is relative to an arbitrary epoch and is
	// not subject to wall-clock drift. Go's monotonic clock has exactly those
	// semantics. https://nodejs.org/api/process.html#processhrtimetime
	ns := monotonicNanoseconds()
	sec := ns / 1e9
	nsec := ns % 1e9
	result := fmt.Sprintf("[%d,%d]", sec, nsec)
	return result, nil
}
