// Package cliflag parses the command lines of the ramune commands whose
// arguments are files or names, not a script's own arguments: their options
// may come before or after those arguments (`ramune compile app.ts -o app`
// as well as `ramune compile -o app app.ts`).
package cliflag

import (
	"flag"
	"strings"
)

// Parse parses args with fs, taking each flag wherever it stands among the
// positional arguments. A flag that takes a value takes the next argument,
// as flag.FlagSet.Parse does; "--" ends the flags, and every argument after
// it is positional. Afterwards fs.Args() returns the positional arguments in
// their order. Unknown flags are left to fs.Parse, which reports them.
func Parse(fs *flag.FlagSet, args []string) error {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil || isBoolFlag(f) {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return fs.Parse(append(append(flags, "--"), positional...))
}

// isBoolFlag reports whether f takes no value, as flag.FlagSet.Parse decides
// it.
func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}
