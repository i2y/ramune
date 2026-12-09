package registry

import (
	"fmt"
	"regexp"
	"strings"
)

// specType is npm-package-arg's type of a registry spec.
type specType int

const (
	specRange specType = iota
	specVersion
	specTag
)

// depSpec is a parsed dependency spec of the kinds Ramune installs: a
// registry spec (a version, a range or a dist-tag), directly or behind an
// npm: alias.
type depSpec struct {
	// pkgName is the package fetched: the alias's target, else the
	// dependency's own name.
	pkgName string
	alias   bool
	typ     specType
	// fetch is the version, range or tag, trimmed (npa's fetchSpec).
	fetch string
}

// unsupportedSpecError reports a dependency that is not a package of the
// registry: a git repository, a URL, a file or a directory.
type unsupportedSpecError struct {
	name, spec string
}

func (e *unsupportedSpecError) Error() string {
	return fmt.Sprintf("%s@%s: only packages of the npm registry can be installed (git, URL, file and directory dependencies are not supported)", e.name, e.spec)
}

var (
	// npm-package-arg's patterns (Unix forms).
	isPosixFileRe = regexp.MustCompile(`^(?:[.]|~[/]|[/]|[a-zA-Z]:)`)
	isURLRe       = regexp.MustCompile(`(?i)^(?:git[+])?[a-z]+:`)
	isGitRe       = regexp.MustCompile(`(?i)^[^@]+@[^:.]+\.[^:]+:.+$`)
	isFileTypeRe  = regexp.MustCompile(`(?i)[.](?:tgz|tar.gz|tar)$`)
)

// parseDepSpec is npm-package-arg's resolve(name, spec) for the specs
// Ramune supports.
func parseDepSpec(name, spec string) (*depSpec, error) {
	if spec == "" {
		spec = "*"
	}
	lower := strings.ToLower(spec)
	if strings.HasPrefix(lower, "npm:") {
		subName, subSpec := splitNameSpec(spec[4:])
		if subName == "" {
			return nil, fmt.Errorf("%s@%s: aliases must have a name", name, spec)
		}
		if err := validPackageName(subName); err != nil {
			return nil, fmt.Errorf("%s@%s: %w", name, spec, err)
		}
		if strings.HasPrefix(strings.ToLower(subSpec), "npm:") {
			return nil, fmt.Errorf("%s@%s: nested aliases not supported", name, spec)
		}
		sub, err := parseRegistrySpec(subName, subSpec)
		if err != nil {
			return nil, err
		}
		sub.alias = true
		return sub, nil
	}
	if strings.HasPrefix(lower, "file:") || isPosixFileRe.MatchString(spec) ||
		strings.ContainsAny(spec, "/:") || isFileTypeRe.MatchString(spec) {
		return nil, &unsupportedSpecError{name, spec}
	}
	return parseRegistrySpec(name, spec)
}

// splitNameSpec splits name@spec as npm-package-arg does, the @ of a scope
// not ending the name; a missing spec is *.
func splitNameSpec(arg string) (name, spec string) {
	if len(arg) > 1 {
		if i := strings.IndexByte(arg[1:], '@'); i >= 0 {
			name, spec = arg[:i+1], arg[i+2:]
			if spec == "" {
				spec = "*"
			}
			return name, spec
		}
	}
	return arg, "*"
}

// parseRegistrySpec is npm-package-arg's fromRegistry.
func parseRegistrySpec(name, spec string) (*depSpec, error) {
	fetch := jsTrim(spec)
	ds := &depSpec{pkgName: name, fetch: fetch}
	if _, ok := validVersion(fetch, true); ok {
		ds.typ = specVersion
	} else if validRange(fetch, true) {
		ds.typ = specRange
	} else if urlSafe(fetch) {
		ds.typ = specTag
	} else {
		return nil, fmt.Errorf("%s@%s: invalid tag name %q: tags may not have any characters that encodeURIComponent encodes", name, spec, fetch)
	}
	return ds, nil
}

// satisfiedBy is Arborist's depValid for a registry spec: whether the
// package pkgName@version (resolved from resolved) meets the spec.
func (s *depSpec) satisfiedBy(pkgName, version, resolved string) bool {
	if s.alias && pkgName != s.pkgName {
		return false
	}
	switch s.typ {
	case specRange:
		if s.fetch == "*" {
			return true
		}
		return satisfies(version, s.fetch, semverLoose)
	case specVersion:
		return satisfies(version, s.fetch, semverLoose)
	}
	// A tag is met by any package from the registry.
	return resolved != ""
}

// urlSafe reports whether encodeURIComponent leaves s as it is.
func urlSafe(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("-_.!~*'()", c) >= 0:
		default:
			return false
		}
	}
	return true
}

var scopedPackageRe = regexp.MustCompile(`^(?:@([^/]+?)[/])?([^/]+?)$`)

// validPackageName is validate-npm-package-name's validForOldPackages:
// the names npm accepts for dependencies, which are also safe as the
// directory names of node_modules.
func validPackageName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("invalid package name %q: name length must be greater than zero", name)
	case strings.HasPrefix(name, "."):
		return fmt.Errorf("invalid package name %q: name cannot start with a period", name)
	case strings.HasPrefix(name, "_"):
		return fmt.Errorf("invalid package name %q: name cannot start with an underscore", name)
	case jsTrim(name) != name:
		return fmt.Errorf("invalid package name %q: name cannot contain leading or trailing spaces", name)
	}
	switch strings.ToLower(name) {
	case "node_modules", "favicon.ico":
		return fmt.Errorf("invalid package name %q: %s is not a valid package name", name, strings.ToLower(name))
	}
	if urlSafe(name) {
		return nil
	}
	if m := scopedPackageRe.FindStringSubmatch(name); m != nil {
		if strings.HasPrefix(m[2], ".") {
			return fmt.Errorf("invalid package name %q: name cannot start with a period", name)
		}
		if urlSafe(m[1]) && urlSafe(m[2]) {
			return nil
		}
	}
	return fmt.Errorf("invalid package name %q: name can only contain URL-friendly characters", name)
}

// ParseArg parses a package argument of the command line as npm install
// takes it (name, name@spec, @scope/name@spec, alias@npm:name@spec) into
// the dependency's name and its spec, * when none is given. Arguments
// that name a git repository, a URL, a file or a directory are refused.
func ParseArg(arg string) (name, spec string, err error) {
	if isURLRe.MatchString(arg) || isGitRe.MatchString(arg) {
		return "", "", &unsupportedSpecError{arg, ""}
	}
	nameEndsAt := -1
	if len(arg) > 1 {
		if i := strings.IndexByte(arg[1:], '@'); i >= 0 {
			nameEndsAt = i + 1
		}
	}
	namePart := arg
	if nameEndsAt > 0 {
		namePart = arg[:nameEndsAt]
	}
	if !strings.HasPrefix(namePart, "@") && (strings.ContainsAny(namePart, `/\`) || isFileTypeRe.MatchString(namePart)) {
		return "", "", &unsupportedSpecError{arg, ""}
	}
	if nameEndsAt > 0 {
		name, spec = namePart, arg[nameEndsAt+1:]
		if spec == "" {
			spec = "*"
		}
	} else {
		name, spec = arg, "*"
	}
	if err := validPackageName(name); err != nil {
		return "", "", err
	}
	if _, err := parseDepSpec(name, spec); err != nil {
		return "", "", err
	}
	return name, spec, nil
}

// ParsePackageSpec splits "lodash@4" into ("lodash", "4") and
// "@scope/pkg@1" into ("@scope/pkg", "1"); without a version the version
// is "*".
func ParsePackageSpec(spec string) (name, version string) {
	s := spec
	if strings.HasPrefix(s, "@") {
		slashIdx := strings.Index(s, "/")
		if slashIdx < 0 {
			return s, "*"
		}
		rest := s[slashIdx+1:]
		if atIdx := strings.Index(rest, "@"); atIdx >= 0 {
			return s[:slashIdx+1+atIdx], rest[atIdx+1:]
		}
		return s, "*"
	}
	if atIdx := strings.Index(s, "@"); atIdx > 0 {
		return s[:atIdx], s[atIdx+1:]
	}
	return s, "*"
}
