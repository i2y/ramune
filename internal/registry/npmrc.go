package registry

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// npm's configuration as far as fetching packages needs it: the registry
// and the registries of scopes, the credentials sent to each registry,
// where tarballs are fetched from (replace-registry-host), TLS (ca, cafile,
// strict-ssl, client certificates) and proxies. This follows npm 11.21.3
// and the modules it bundles: @npmcli/config 10.14.1 with ini 6.0.0 and
// nopt (the files and their values), npm-registry-fetch 19.1.1 (registries
// and credentials), @npmcli/arborist and pacote 21.5.2 (tarball URLs),
// make-fetch-happen (redirects) and @npmcli/agent (TLS and proxies).
//
// npm's layers are, from the highest precedence: its command line, the
// npm_config_* environment variables, the project's .npmrc, the user's
// (npm_config_userconfig, else ~/.npmrc), the global one
// (npm_config_globalconfig, else {prefix}/etc/npmrc), the npmrc in npm's
// own directory (builtin) and its defaults. Ramune has no command line for
// them. npm's builtin npmrc and default prefix come from the npm and node
// that run it; Ramune takes those on PATH (the builtin npmrc only when npm
// is npm's own bin/npm-cli.js), which running npm in the same shell uses.
//
// Where npm warns and goes on without a setting (a file it cannot read, an
// invalid registry, proxy or cafile), Ramune fails: going on could fetch
// packages from a registry, or through a network path, that the
// configuration meant to avoid.
//
// Values keep JavaScript's types, as ini and nopt leave them: string,
// bool, nil, float64 (a single-quoted number), []any and map[string]any
// (single-quoted JSON). They are tested and printed as JavaScript does
// (jsTruthy, jsString).

// npmrcLayer is one of npm's configuration layers.
type npmrcLayer struct {
	where string // env, project, user, global or builtin, as npm names them
	data  map[string]any
}

// npmConfig is npm's configuration for fetching packages.
type npmConfig struct {
	layers   []npmrcLayer // the highest precedence first
	defaults map[string]any
	env      map[string]string // process.env (names folded on Windows)
	proxyEnv map[string]string // @npmcli/agent's PROXY_ENV
	home     string

	// localPrefix is the project's directory, whose .npmrc is read;
	// workspace is the directory of the workspace npm runs in, when the
	// project holds it among its workspaces.
	localPrefix, workspace string
}

// npmLookPath finds node and npm on PATH; tests replace it.
var npmLookPath = exec.LookPath

// loadNPMConfig reads the configuration npm uses in dir.
func loadNPMConfig(dir string) (*npmConfig, error) {
	return loadNPMConfigFrom(dir, os.Environ(), npmLookPath)
}

func loadNPMConfigFrom(dir string, environ []string, lookPath func(string) (string, error)) (*npmConfig, error) {
	c := &npmConfig{env: map[string]string{}, proxyEnv: map[string]string{}}
	var envEntries []iniEntry
	for _, kv := range environ {
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			// Windows has entries such as "=C:=C:\\", which process.env
			// leaves out.
			continue
		}
		// process.env decodes names and values as UTF-8.
		k, v := decodeUTF8(kv[:i]), decodeUTF8(kv[i+1:])
		c.env[envName(k)] = v
		// PROXY_ENV: the names in lowercase, the last of a name winning.
		switch lk := strings.ToLower(k); lk {
		case "https_proxy", "http_proxy", "proxy", "no_proxy":
			c.proxyEnv[lk] = v
		}
		// @npmcli/config's loadEnv.
		const prefix = "npm_config_"
		if len(k) < len(prefix) || !strings.EqualFold(k[:len(prefix)], prefix) || v == "" {
			continue
		}
		key := k[len(prefix):]
		if !strings.HasPrefix(key, "//") && key != "" {
			// key.replace(/(?!^)_/g, '-').toLowerCase(): nerf-darted keys
			// keep their case.
			key = strings.ToLower(key[:1] + strings.ReplaceAll(key[1:], "_", "-"))
		}
		envEntries = append(envEntries, iniEntry{key, v})
	}
	c.home = c.getenv("HOME")
	if c.home == "" {
		c.home = nodeHomedir()
	}
	c.defaults = map[string]any{
		"registry":              npmRegistryURL,
		"strict-ssl":            true,
		"replace-registry-host": "npmjs",
		"userconfig":            c.parseField("~/.npmrc", "userconfig", false),
		"noproxy":               "",
		"scope":                 "",
	}
	if prefix := c.defaultPrefix(lookPath); prefix != "" {
		c.defaults["prefix"] = c.parseField(prefix, "prefix", false)
	}

	// @npmcli/config's load: builtin, environment, project, user, global,
	// each file's location from the layers before it.
	sources := map[string]string{}
	builtin, err := c.loadFile(c.builtinFile(lookPath), "builtin", sources)
	if err != nil {
		return nil, err
	}
	env := npmrcLayer{where: "env", data: map[string]any{}}
	c.loadObject(&env, envEntries)
	c.layers = []npmrcLayer{env, builtin}

	// The project's .npmrc, unless it is the user's (a home directory
	// with a node_modules).
	userconfig, err := c.filePath("userconfig")
	if err != nil {
		return nil, err
	}
	// In global mode npm looks for no workspace root and reads no project
	// configuration (loadLocalPrefix, loadProjectConfig).
	location := c.get("location")
	if c.localPrefix, c.workspace, err = localPrefix(dir, !jsTruthy(c.get("global")) && location != "global"); err != nil {
		return nil, err
	}
	globalMode := c.get("global") == true || location == "global"
	project := npmrcLayer{where: "project", data: map[string]any{}}
	if projectFile := filepath.Join(c.localPrefix, ".npmrc"); !globalMode && projectFile != userconfig {
		if project, err = c.loadFile(projectFile, "project", sources); err != nil {
			return nil, err
		}
	}
	c.layers = []npmrcLayer{env, project, builtin}

	if userconfig, err = c.filePath("userconfig"); err != nil {
		return nil, err
	}
	userLayer, err := c.loadFile(userconfig, "user", sources)
	if err != nil {
		return nil, err
	}
	c.layers = []npmrcLayer{env, project, userLayer, builtin}

	// globalconfig's default is {prefix}/etc/npmrc, with the prefix of
	// the layers read so far.
	globalFile := ""
	if _, ok := c.lookup("globalconfig"); ok {
		globalFile, err = c.filePath("globalconfig")
	} else if c.get("prefix") != nil {
		var prefix string
		if prefix, err = c.filePath("prefix"); err == nil {
			globalFile, err = filepath.Abs(filepath.Join(prefix, "etc", "npmrc"))
		}
	}
	if err != nil {
		return nil, err
	}
	global, err := c.loadFile(globalFile, "global", sources)
	if err != nil {
		return nil, err
	}
	c.layers = []npmrcLayer{env, project, userLayer, global, builtin}

	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// envName is how process.env names a variable: in any case on Windows.
func envName(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

func (c *npmConfig) getenv(name string) string { return c.env[envName(name)] }

func (c *npmConfig) lookupEnv(name string) (string, bool) {
	v, ok := c.env[envName(name)]
	return v, ok
}

// nodeHomedir is Node's os.homedir(): HOME (USERPROFILE on Windows), else
// the home directory of the user database.
func nodeHomedir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// defaultPrefix is @npmcli/config's loadGlobalPrefix: PREFIX, else the
// directory above the bin directory of the node that runs npm (on Windows
// node.exe's own directory).
func (c *npmConfig) defaultPrefix(lookPath func(string) (string, error)) string {
	if p := c.getenv("PREFIX"); p != "" {
		return p
	}
	node, err := lookPath("node")
	if err != nil {
		return ""
	}
	// process.execPath is the node binary itself, symbolic links resolved.
	if real, err := filepath.EvalSymlinks(node); err == nil {
		node = real
	}
	node, _ = filepath.Abs(node)
	if runtime.GOOS == "windows" {
		return filepath.Dir(node)
	}
	prefix := filepath.Dir(filepath.Dir(node))
	if d := c.getenv("DESTDIR"); d != "" {
		prefix = filepath.Join(d, prefix)
	}
	return prefix
}

// builtinFile is the npmrc in npm's own directory, for the npm on PATH, or
// "".
func (c *npmConfig) builtinFile(lookPath func(string) (string, error)) string {
	npm, err := lookPath("npm")
	if err != nil {
		return ""
	}
	if runtime.GOOS == "windows" {
		// npm.cmd runs node_modules\npm\bin\npm-cli.js beside it.
		abs, err := filepath.Abs(npm)
		if err != nil {
			return ""
		}
		return filepath.Join(filepath.Dir(abs), "node_modules", "npm", "npmrc")
	}
	cli, err := filepath.EvalSymlinks(npm)
	if err != nil || filepath.Base(cli) != "npm-cli.js" {
		return ""
	}
	cli, _ = filepath.Abs(cli)
	return filepath.Join(filepath.Dir(filepath.Dir(cli)), "npmrc")
}

// localPrefix is @npmcli/config's loadLocalPrefix from dir (see
// findLocalPrefix). npm walks up from process.cwd(), a path without
// symbolic links, so the walk starts from dir's real path.
func localPrefix(dir string, workspaces bool) (prefix, workspace string, err error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir, "", nil
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return findLocalPrefix(abs, workspaces)
}

// filePath is the value of key, a path npm reads a file from or resolves
// one against.
func (c *npmConfig) filePath(key string) (string, error) {
	switch v := c.get(key).(type) {
	case string:
		return v, nil
	case nil:
		if _, set := c.lookup(key); !set {
			return "", nil
		}
	}
	return "", fmt.Errorf("npm config %s: %s is not a path", key, jsString(c.get(key)))
}

// loadFile reads an npmrc file as a layer. A missing file is an empty
// layer, as for npm, and so is "", no file. npm also goes on without a
// file it cannot read; Ramune fails.
func (c *npmConfig) loadFile(file, where string, sources map[string]string) (npmrcLayer, error) {
	l := npmrcLayer{where: where, data: map[string]any{}}
	if file == "" {
		return l, nil
	}
	if prev, ok := sources[file]; ok {
		return l, fmt.Errorf("npm config: double-loading config %q as %q, previously loaded as %q", file, where, prev)
	}
	sources[file] = where
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, fmt.Errorf("reading the %s npm config: %w", where, err)
	}
	entries, err := iniDecode(decodeUTF8(string(b)))
	if err != nil {
		return l, fmt.Errorf("%s: %w", file, err)
	}
	c.loadObject(&l, entries)
	return l, nil
}

// loadObject is @npmcli/config's #loadObject: each key's ${VAR} references
// are replaced, and each value goes through parseField.
func (c *npmConfig) loadObject(l *npmrcLayer, entries []iniEntry) {
	for _, e := range entries {
		k := envReplace(e.key, c.lookupEnv)
		l.data[k] = c.parseField(e.value, k, false)
	}
}

// noptType is the type list of one of npm's definitions, as nopt reads it.
type noptType struct {
	null, true_, false_ bool // the literals null, true and false
	literals            []string
	boolean, array      bool
	str, path, url      bool
}

// npmTypes are the types of npm's definitions of the keys used here. Other
// keys get nopt's default types.
var npmTypes = map[string]noptType{
	"ca":                    {null: true, str: true, array: true},
	"cafile":                {null: true, path: true},
	"cert":                  {null: true, str: true},
	"global":                {boolean: true},
	"globalconfig":          {path: true},
	"https-proxy":           {null: true, url: true},
	"key":                   {null: true, str: true},
	"noproxy":               {str: true, array: true},
	"prefix":                {path: true},
	"proxy":                 {null: true, false_: true, url: true},
	"registry":              {url: true},
	"replace-registry-host": {literals: []string{"npmjs", "never", "always"}, str: true},
	"scope":                 {str: true},
	"strict-ssl":            {boolean: true},
	"userconfig":            {path: true},
}

// noptDefaultType is nopt's typeDefault, for keys without a definition.
var noptDefaultType = noptType{null: true, true_: true, false_: true, str: true, array: true}

// parseField is @npmcli/config's parseField.
func (c *npmConfig) parseField(f any, key string, listElement bool) any {
	t, typed := npmTypes[key]
	isPath := t.path
	isBool := t.boolean
	isString := isPath || t.str
	isList := !listElement && t.array && typed
	if a, ok := f.([]any); ok {
		if !isList {
			return f
		}
		out := make([]any, len(a))
		for i, v := range a {
			out[i] = c.parseField(v, key, true)
		}
		return out
	}
	s, ok := f.(string)
	if !ok {
		return f
	}
	s = jsTrim(s)
	if isList {
		// Lists come from the environment separated by blank lines.
		parts := strings.Split(s, "\n\n")
		out := make([]any, len(parts))
		for i, p := range parts {
			out[i] = p
		}
		return c.parseField(out, key, false)
	}
	if isBool && !isString && s == "" {
		return true
	}
	if !isString {
		switch s {
		case "true":
			return true
		case "false":
			return false
		case "null", "undefined":
			return nil
		}
	}
	s = envReplace(s, c.lookupEnv)
	if isPath {
		return c.resolvePath(s)
	}
	return s
}

// resolvePath is path.resolve with ~/ (also ~\ on Windows) for the home
// directory, as parseField and nopt resolve paths.
func (c *npmConfig) resolvePath(s string) string {
	if c.home != "" && (strings.HasPrefix(s, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(s, `~\`))) {
		s = filepath.Join(c.home, s[2:])
	}
	if abs, err := filepath.Abs(s); err == nil {
		return abs
	}
	return s
}

// validate is what @npmcli/config's validate does to the layers but the
// builtin one before npm's commands run, in its order (global, user,
// project, env): nopt cleans their values, and credentials that are not
// scoped to a registry are refused in the global, user and project files.
// nopt drops an invalid value with a warning; Ramune fails, but for an
// empty proxy, which npm then goes without too. (npm fails for an invalid
// registry in the user, project or env layer: it makes the registry's
// nerf dart before it cleans them.)
func (c *npmConfig) validate() error {
	var invalid, problems []string
	for _, where := range []string{"global", "user", "project", "env"} {
		i := slices.IndexFunc(c.layers, func(l npmrcLayer) bool { return l.where == where })
		l := &c.layers[i]
		invalid = append(invalid, c.noptClean(l)...)
		if where == "env" {
			continue
		}
		has := func(key string) bool { return jsTruthy(l.data[key]) }
		for _, key := range []string{"_authtoken", "-authtoken"} {
			if has(key) {
				problems = append(problems, fmt.Sprintf("`%s` is not allowed in %s config", key, where))
			}
		}
		for _, key := range []string{"_auth", "_authToken", "username", "_password"} {
			if !has(key) {
				continue
			}
			if (key == "username" && !has("_password")) || (key == "_password" && !has("username")) {
				problems = append(problems, fmt.Sprintf("`%s` is not allowed in %s config", key, where))
			} else {
				problems = append(problems, fmt.Sprintf("`%s` must be renamed to `%s:%s` in %s config", key, nerfDart(c.registry()), key, where))
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid auth configuration found: %s\n(npm refuses it too; `npm config fix` repairs it)", strings.Join(problems, ", "))
	}
	if len(invalid) > 0 {
		return fmt.Errorf("invalid npm config: %s", strings.Join(invalid, ", "))
	}
	reg := c.registry()
	if u, err := url.Parse(reg); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid npm config: registry=%s is not an http or https URL", reg)
	}
	return nil
}

// noptClean is nopt's clean of a layer's values: strings are trimmed and
// the literals their types allow parsed, then each value is validated (and
// converted) by its key's types. It returns the values nopt finds invalid,
// which it removes.
func (c *npmConfig) noptClean(l *npmrcLayer) (invalid []string) {
	for k, val := range l.data {
		t, typed := npmTypes[k]
		if !typed {
			t = noptDefaultType
		}
		vals, isArray := val.([]any)
		if !isArray {
			vals = []any{val}
		}
		out := make([]any, 0, len(vals))
		for _, v := range vals {
			if s, ok := v.(string); ok {
				s = jsTrim(s)
				v = s
				switch {
				case s == "null" && t.null:
					v = nil
				case s == "true" && (t.true_ || t.boolean):
					v = true
				case s == "false" && (t.false_ || t.boolean):
					v = false
				}
			}
			if !typed {
				out = append(out, v)
				continue
			}
			if v == false && t.null && !t.false_ && !t.boolean {
				v = nil
			}
			nv, ok := c.noptValidate(t, v)
			if !ok {
				if !((k == "https-proxy" || k == "proxy") && v == "") {
					invalid = append(invalid, fmt.Sprintf("%s=%s in %s config", k, jsString(v), l.where))
				}
				continue
			}
			out = append(out, nv)
		}
		switch {
		case len(out) == 0 && !t.array:
			delete(l.data, k)
		case isArray:
			l.data[k] = out
		default:
			l.data[k] = out[0]
		}
	}
	return invalid
}

// noptValidate is nopt's validate of v by the types t, in the order npm's
// definitions list them (literals first).
func (c *npmConfig) noptValidate(t noptType, v any) (any, bool) {
	switch {
	case v == nil && t.null:
		return nil, true
	case v == false && t.false_:
		return false, true
	}
	if s, ok := v.(string); ok && slices.Contains(t.literals, s) {
		return s, true
	}
	switch {
	case t.boolean:
		// validateBoolean: a numeric string is its number's truth, "null"
		// and "false" are false and other strings true.
		if s, ok := v.(string); ok {
			if numeric, zero := jsNumericString(s); numeric {
				return !zero, true
			}
			return s != "null" && s != "false", true
		}
		return jsTruthy(v), true
	case t.str:
		return jsString(v), true
	case t.path:
		// npm's validatePath takes strings only.
		if s, ok := v.(string); ok {
			return c.resolvePath(s), true
		}
	case t.url:
		// validateUrl: url.parse(String(v)) needs a host, and the value
		// becomes its href.
		if href, ok := legacyHref(jsString(v)); ok {
			return href, true
		}
	}
	return nil, false
}

// legacyHref is Node's url.parse(s).href for the URLs nopt accepts (those
// with a host): the scheme and host in lowercase, and "/" for the empty
// path of the schemes url.parse gives slashes.
func legacyHref(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", false
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" && u.RawPath == "" {
		switch u.Scheme {
		case "http", "https", "ftp", "gopher", "file":
			u.Path = "/"
		}
	}
	return u.String(), true
}

// lookup is the value of key in the highest layer that has it.
func (c *npmConfig) lookup(key string) (any, bool) {
	for _, l := range c.layers {
		if v, ok := l.data[key]; ok {
			return v, true
		}
	}
	return nil, false
}

// get is the value of key, or its default.
func (c *npmConfig) get(key string) any {
	if v, ok := c.lookup(key); ok {
		return v
	}
	return c.defaults[key]
}

// registry is the registry option (npm-registry-fetch's opts.registry).
func (c *npmConfig) registry() string {
	if v := c.get("registry"); jsTruthy(v) {
		return jsString(v)
	}
	return npmRegistryURL
}

// pickRegistry is npm-registry-fetch's pickRegistry for a package: the
// registry of its scope, else the registry of the scope config's scope,
// else the registry.
func (c *npmConfig) pickRegistry(name string) string {
	if scope := packageScope(name); scope != "" {
		if r := c.get(scope + ":registry"); jsTruthy(r) {
			return jsString(r)
		}
	}
	if s := c.get("scope"); jsTruthy(s) {
		scope := jsString(s)
		if !strings.HasPrefix(scope, "@") {
			scope = "@" + scope
		}
		if r := c.get(scope + ":registry"); jsTruthy(r) {
			return jsString(r)
		}
	}
	return c.registry()
}

// authRegistry is auth.js's getRegistry: the registry of the package's own
// scope, else the registry.
func (c *npmConfig) authRegistry(name string) string {
	if scope := packageScope(name); scope != "" {
		if r := c.get(scope + ":registry"); jsTruthy(r) {
			return jsString(r)
		}
	}
	return c.registry()
}

// packageScope is npm-package-arg's scope of a package name.
func packageScope(name string) string {
	if strings.HasPrefix(name, "@") {
		if i := strings.IndexByte(name, '/'); i > 1 {
			return name[:i]
		}
	}
	return ""
}

// whatwgHostname is the WHATWG URL's hostname: lowercase, an IPv6 address
// in brackets.
func whatwgHostname(u *url.URL) string {
	h := strings.ToLower(u.Hostname())
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	return h
}

// whatwgHost is the WHATWG URL's host: the hostname and a port that is not
// the scheme's default.
func whatwgHost(u *url.URL) string {
	h := whatwgHostname(u)
	if p := u.Port(); p != "" && !(u.Scheme == "https" && p == "443") && !(u.Scheme == "http" && p == "80") {
		h += ":" + p
	}
	return h
}

// whatwgPathname is the WHATWG URL's pathname: "/" for an empty path.
func whatwgPathname(u *url.URL) string {
	if u.Opaque != "" {
		return u.Opaque
	}
	if p := u.EscapedPath(); p != "" {
		return p
	}
	return "/"
}

// nerfDart is @npmcli/config's nerf-dart: //host/ and the URL's
// directory.
func nerfDart(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	dir := whatwgPathname(u)
	dir = dir[:strings.LastIndexByte(dir, '/')+1]
	return "//" + whatwgHost(u) + dir
}

// regFromURI is auth.js's regFromURI: the longest //host/path prefix of
// uri that has credentials.
func (c *npmConfig) regFromURI(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	regKey := "//" + whatwgHost(u) + whatwgPathname(u)
	for len(regKey) > len("//") {
		if c.hasAuth(regKey) {
			return regKey
		}
		// regKey.replace(/([^/]+|\/)$/, ''): the last segment, or the
		// trailing slash.
		if strings.HasSuffix(regKey, "/") {
			regKey = regKey[:len(regKey)-1]
		} else {
			regKey = regKey[:strings.LastIndexByte(regKey, '/')+1]
		}
	}
	return ""
}

func (c *npmConfig) hasAuth(regKey string) bool {
	set := func(k string) bool { return jsTruthy(c.get(regKey + ":" + k)) }
	return set("_authToken") || set("_auth") || (set("username") && set("_password")) || (set("certfile") && set("keyfile"))
}

// npmAuth is what auth.js's getAuth finds for a request.
type npmAuth struct {
	header            string // the authorization header
	certfile, keyfile string
}

// authFor is auth.js's getAuth(uri, {spec: name}) and the authorization
// header npm-registry-fetch's getHeaders makes of it.
func (c *npmConfig) authFor(uri, name string) (npmAuth, error) {
	var a npmAuth
	regKey := c.regFromURI(uri)
	if regKey == "" {
		// No credentials for the URI: one on the host of the package's
		// registry gets the registry's.
		reg := c.authRegistry(name)
		if reg != "" && uri != reg && sameHost(uri, reg) {
			return c.authFor(reg, name)
		}
		return a, nil
	}
	token := c.get(regKey + ":_authToken")
	auth := c.get(regKey + ":_auth")
	username := c.get(regKey + ":username")
	password := c.get(regKey + ":_password")
	switch {
	case jsTruthy(token):
		a.header = "Bearer " + jsString(token)
	case jsTruthy(auth):
		a.header = "Basic " + jsString(auth)
	case jsTruthy(username) && jsTruthy(password):
		// Buffer.from(password, 'base64').toString('utf8'), which throws
		// for a password that is not a string.
		p, ok := password.(string)
		if !ok {
			return a, fmt.Errorf("npm config %s:_password: %s is not a string", regKey, jsString(password))
		}
		plain := decodeUTF8(string(nodeBase64Decode(p)))
		a.header = "Basic " + base64.StdEncoding.EncodeToString([]byte(jsString(username)+":"+plain))
	}
	certfile, keyfile := c.get(regKey+":certfile"), c.get(regKey+":keyfile")
	if jsTruthy(certfile) && jsTruthy(keyfile) {
		cf, ok1 := certfile.(string)
		kf, ok2 := keyfile.(string)
		if !ok1 || !ok2 {
			return a, fmt.Errorf("npm config %s:certfile and keyfile must be paths", regKey)
		}
		a.certfile, a.keyfile = cf, kf
	}
	return a, nil
}

// clientCert is the client certificate and key npm presents with auth:
// the registry's certfile and keyfile when both read (a missing or empty
// file is none), else the cert and key configs, or none ("").
func (c *npmConfig) clientCert(a npmAuth) (cert, key string, err error) {
	if a.certfile != "" && a.keyfile != "" {
		if cert, err = maybeReadFile(a.certfile); err != nil {
			return "", "", err
		}
		if key, err = maybeReadFile(a.keyfile); err != nil {
			return "", "", err
		}
		if cert != "" && key != "" {
			return cert, key, nil
		}
	}
	cert, key = "", ""
	if v := c.get("cert"); jsTruthy(v) {
		cert = jsString(v)
	}
	if v := c.get("key"); jsTruthy(v) {
		key = jsString(v)
	}
	if cert == "" || key == "" {
		return "", "", nil
	}
	return cert, key, nil
}

// maybeReadFile is auth.js's and the cafile definition's: a file's text,
// "" when it does not exist.
func maybeReadFile(file string) (string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("npm config: %w", err)
	}
	return decodeUTF8(string(b)), nil
}

func sameHost(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && whatwgHost(ua) == whatwgHost(ub)
}

// nodeBase64Decode decodes as Node's Buffer.from(s, 'base64'): characters
// outside the base64 and base64url alphabets are skipped, and decoding
// stops at the first =.
func nodeBase64Decode(s string) []byte {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '=':
			i = len(s)
		case ch == '-':
			b.WriteByte('+')
		case ch == '_':
			b.WriteByte('/')
		case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', ch == '+', ch == '/':
			b.WriteByte(ch)
		}
	}
	t := b.String()
	if len(t)%4 == 1 {
		t = t[:len(t)-1]
	}
	out, _ := base64.RawStdEncoding.DecodeString(t)
	return out
}

// strictSSL is make-fetch-happen's rejectUnauthorized: strict-ssl !==
// false, or, when strict-ssl is null, NODE_TLS_REJECT_UNAUTHORIZED !==
// '0'.
func (c *npmConfig) strictSSL() bool {
	v := c.get("strict-ssl")
	if v == nil {
		return c.getenv("NODE_TLS_REJECT_UNAUTHORIZED") != "0"
	}
	return v != false
}

// caList is the ca option npm's agent gets: the certificates of cafile
// when it reads and is not empty, else ca. set is false when it is null,
// for the system's authorities.
func (c *npmConfig) caList() (cas []string, set bool, err error) {
	if f := c.get("cafile"); jsTruthy(f) {
		file, ok := f.(string)
		if !ok {
			return nil, false, fmt.Errorf("npm config cafile: %s is not a path", jsString(f))
		}
		raw, err := maybeReadFile(file)
		if err != nil {
			return nil, false, err
		}
		if raw != "" {
			const delim = "-----END CERTIFICATE-----"
			cas = []string{}
			for _, section := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), delim) {
				if jsTrim(section) != "" {
					cas = append(cas, strings.TrimLeftFunc(section, isJSSpace)+delim)
				}
			}
			return cas, true, nil
		}
	}
	switch v := c.get("ca").(type) {
	case nil:
		return nil, false, nil
	case []any:
		cas = []string{}
		for _, e := range v {
			cas = append(cas, jsString(e))
		}
		return cas, true, nil
	default:
		if !jsTruthy(v) {
			return nil, false, nil
		}
		return []string{jsString(v)}, true, nil
	}
}

// tlsConfig is the TLS configuration of npm's agent: ca, the only
// authorities trusted when set, and strict-ssl. nil is Go's defaults.
func (c *npmConfig) tlsConfig() (*tls.Config, error) {
	cas, caSet, err := c.caList()
	if err != nil {
		return nil, err
	}
	strict := c.strictSSL()
	if !caSet && strict {
		return nil, nil
	}
	cfg := &tls.Config{InsecureSkipVerify: !strict}
	if caSet {
		// Node's tls adds the certificates of each PEM text; one without
		// any adds none, and with none at all nothing is trusted.
		pool := x509.NewCertPool()
		for _, ca := range cas {
			pool.AppendCertsFromPEM([]byte(ca))
		}
		cfg.RootCAs = pool
	}
	return cfg, nil
}

// configuredProxy is npm-registry-fetch's proxy option: https-proxy, else
// proxy, or "".
func (c *npmConfig) configuredProxy() string {
	if v := c.get("https-proxy"); jsTruthy(v) {
		return jsString(v)
	}
	if v := c.get("proxy"); jsTruthy(v) {
		return jsString(v)
	}
	return ""
}

// noProxyConfig is the noProxy option: noproxy, an array's names joined
// with commas, or "".
func (c *npmConfig) noProxyConfig() string {
	switch v := c.get("noproxy").(type) {
	case []any:
		return jsString(v)
	default:
		if jsTruthy(v) {
			return jsString(v)
		}
	}
	return ""
}

var urlSchemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// tarballURL is the URL npm fetches a resolved tarball URL from, as
// replace-registry-host says: arborist's #registryResolved moves a URL on
// the host it names (registry.npmjs.org for npmjs, any host for always, a
// host and path prefix for a URL) to the registry, keeping the registry's
// path; then pacote's RemoteFetcher moves a URL whose host is the one
// named to the registry's origin.
func (c *npmConfig) tarballURL(resolved string) (string, error) {
	rrh := "npmjs"
	if v := c.get("replace-registry-host"); jsTruthy(v) {
		rrh = jsString(v)
	}
	if rrh == "npmjs" {
		rrh = "registry.npmjs.org"
	}
	registry := c.registry()
	u, err := url.Parse(resolved)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid tarball URL %q", resolved)
	}

	// arborist (this.registry has one trailing slash).
	reg, err := url.Parse(strings.TrimRight(registry, "/") + "/")
	if err != nil {
		return "", fmt.Errorf("invalid npm config: registry=%s", registry)
	}
	registryPath := strings.TrimSuffix(whatwgPathname(reg), "/")
	matchHost, matchPath := rrh, ""
	if urlSchemeRe.MatchString(rrh) {
		if mu, err := url.Parse(rrh); err == nil {
			matchHost = whatwgHostname(mu)
			matchPath = strings.TrimSuffix(whatwgPathname(mu), "/")
		}
	}
	hasPathPrefix := func(p, prefix string) bool { return p == prefix || strings.HasPrefix(p, prefix+"/") }
	path := whatwgPathname(u)
	if (rrh == "always" || matchHost == whatwgHostname(u)) && (matchPath == "" || hasPathPrefix(path, matchPath)) {
		moved := *u
		moved.Scheme = reg.Scheme
		moved.Host = reg.Host
		switch {
		case matchPath != "":
			path = registryPath + path[len(matchPath):]
		case registryPath != "" && !hasPathPrefix(path, registryPath):
			path = registryPath + path
		}
		unescaped, err := url.PathUnescape(path)
		if err != nil {
			return "", fmt.Errorf("invalid tarball URL %q", resolved)
		}
		moved.Path, moved.RawPath = unescaped, path
		u = &moved
	}

	// pacote (this.registry without trailing slashes).
	if rrh != "never" && (rrh == "always" || rrh == whatwgHost(u)) {
		base, err := url.Parse(strings.TrimRight(registry, "/"))
		if err != nil {
			return "", fmt.Errorf("invalid npm config: registry=%s", registry)
		}
		// new URL(pathname, registry): the registry's origin and the path.
		if u, err = base.Parse(whatwgPathname(u)); err != nil {
			return "", fmt.Errorf("invalid tarball URL %q", resolved)
		}
	}
	return u.String(), nil
}

// proxyFor is @npmcli/agent's getProxy for a request URL: https-proxy,
// else proxy, else the environment's (https_proxy; for an http URL also
// http_proxy and proxy, in any case), unless the URL's host name ends with
// one of noproxy's (else no_proxy's) names. It is nil for no proxy. Go
// resolves a socks5 proxy's names on the proxy (socks5h), where npm
// resolves them itself; socks4 is not supported.
func (c *npmConfig) proxyFor(u *url.URL) (*url.URL, error) {
	proxy := c.configuredProxy()
	if proxy == "" {
		proxy = c.proxyEnv["https_proxy"]
		if u.Scheme != "https" {
			for _, k := range []string{"http_proxy", "proxy"} {
				if proxy == "" {
					proxy = c.proxyEnv[k]
				}
			}
		}
	}
	noProxy := c.noProxyConfig()
	if noProxy == "" {
		noProxy = c.proxyEnv["no_proxy"]
	}
	if proxy == "" || isNoProxy(u, noProxy) {
		return nil, nil
	}
	p, err := url.Parse(proxy)
	if err != nil || p.Host == "" {
		return nil, fmt.Errorf("invalid proxy URL %q", proxy)
	}
	switch p.Scheme {
	case "http", "https", "socks5", "socks5h":
	case "socks":
		p.Scheme = "socks5"
	default:
		return nil, fmt.Errorf("invalid protocol `%s:` connecting to proxy `%s`", p.Scheme, p.Host)
	}
	return p, nil
}

// isNoProxy is @npmcli/agent's isNoProxy: whether the host name ends with
// the dot-separated labels of one of the names.
func isNoProxy(u *url.URL, noProxy string) bool {
	host := strings.Split(whatwgHostname(u), ".")
	slices.Reverse(host)
	for _, no := range strings.Split(noProxy, ",") {
		if no = jsTrim(no); no == "" {
			continue
		}
		var labels []string
		for _, l := range strings.Split(no, ".") {
			if l != "" {
				labels = append(labels, l)
			}
		}
		if len(labels) == 0 || len(labels) > len(host) {
			continue
		}
		slices.Reverse(labels)
		if slices.Equal(host[:len(labels)], labels) {
			return true
		}
	}
	return false
}

// jsTruthy is JavaScript's ToBoolean of a configuration value.
func jsTruthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0 && !math.IsNaN(v)
	case json.Number:
		// JSON numbers out of range are infinities and zeros.
		f, _ := strconv.ParseFloat(string(v), 64)
		return f != 0
	}
	return true
}

// jsString is JavaScript's String() of a configuration value.
func jsString(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(v)
	case string:
		return v
	case float64:
		switch {
		case math.IsNaN(v):
			return "NaN"
		case math.IsInf(v, 1):
			return "Infinity"
		case math.IsInf(v, -1):
			return "-Infinity"
		}
		return jsNumberToString(v)
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			if e != nil {
				parts[i] = jsString(e)
			}
		}
		return strings.Join(parts, ",")
	case map[string]any:
		return "[object Object]"
	}
	return fmt.Sprint(v)
}

var jsDecimalRe = regexp.MustCompile(`^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

// jsNumericString is whether JavaScript's Number(s) is a number (not NaN)
// and whether it is zero.
func jsNumericString(s string) (numeric, zero bool) {
	s = jsTrim(s)
	switch s {
	case "":
		return true, true
	case "Infinity", "+Infinity", "-Infinity":
		return true, false
	}
	if len(s) > 2 && s[0] == '0' {
		digits := ""
		switch s[1] {
		case 'x', 'X':
			digits = "0123456789abcdefABCDEF"
		case 'o', 'O':
			digits = "01234567"
		case 'b', 'B':
			digits = "01"
		}
		if digits != "" {
			for _, ch := range s[2:] {
				if !strings.ContainsRune(digits, ch) {
					return false, false
				}
			}
			return true, strings.Trim(s[2:], "0") == ""
		}
	}
	if !jsDecimalRe.MatchString(s) {
		return false, false
	}
	mant, _, _ := strings.Cut(strings.ToLower(s), "e")
	return true, strings.Trim(mant, "+-.0") == ""
}

// decodeUTF8 is s with each ill-formed UTF-8 subsequence replaced as the
// WHATWG decoder and V8 (Node's Buffer toString) replace them: one U+FFFD
// for each maximal subpart.
func decodeUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r != utf8.RuneError || size > 1 {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}
		b.WriteRune(utf8.RuneError)
		i += maximalSubpart(s[i:])
	}
	return b.String()
}

// maximalSubpart is the length of the ill-formed sequence at the start of
// s that one U+FFFD replaces: the longest start of a well-formed sequence,
// at least one byte.
func maximalSubpart(s string) int {
	need, lo, hi := 0, byte(0x80), byte(0xBF)
	switch b := s[0]; {
	case b >= 0xC2 && b <= 0xDF:
		need = 1
	case b == 0xE0:
		need, lo = 2, 0xA0
	case b >= 0xE1 && b <= 0xEC, b == 0xEE, b == 0xEF:
		need = 2
	case b == 0xED:
		need, hi = 2, 0x9F
	case b == 0xF0:
		need, lo = 3, 0x90
	case b >= 0xF1 && b <= 0xF3:
		need = 3
	case b == 0xF4:
		need, hi = 3, 0x8F
	default:
		return 1
	}
	n := 1
	for ; n <= need && n < len(s); n++ {
		if s[n] < lo || s[n] > hi {
			break
		}
		lo, hi = 0x80, 0xBF
	}
	return n
}

// iniEntry is a top-level key of an ini file and its value.
type iniEntry struct {
	key   string
	value any
}

// jsDot is JavaScript's . in a regular expression: any character but a
// line terminator.
const jsDot = `[^\n\r\x{2028}\x{2029}]`

var (
	iniLineRe  = regexp.MustCompile(`^\[([^\]]*)\][` + jsSpace + `]*$|^([^=]+)(=(` + jsDot + `*))?$`)
	iniLinesRe = regexp.MustCompile(`[\r\n]+`)
)

// iniDecode is ini's decode for the keys before the first section, which
// are the keys npm reads: bracketed arrays (key[]), true, false and null
// values, quoted values, and comments after ; or #.
func iniDecode(s string) ([]iniEntry, error) {
	var out []iniEntry
	index := map[string]int{}
	for _, line := range iniLinesRe.Split(s, -1) {
		if t := jsTrim(line); t == "" || t[0] == ';' || t[0] == '#' {
			continue
		}
		m := iniLineRe.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		if m[2] >= 0 {
			// A [section]: the keys from here on are the section's.
			break
		}
		keyRaw := iniUnsafe(line[m[4]:m[5]])
		if keyRaw == nil {
			// keyRaw.length of null throws in ini, and npm fails.
			return nil, fmt.Errorf("invalid key %s", line[m[4]:m[5]])
		}
		key := jsString(keyRaw)
		isArray := false
		if s, ok := keyRaw.(string); ok && len(s) > 2 && strings.HasSuffix(s, "[]") {
			isArray, key = true, s[:len(s)-2]
		}
		if key == "__proto__" {
			continue
		}
		var value any = true
		if m[6] >= 0 {
			value = iniUnsafe(line[m[8]:m[9]])
			switch value {
			case "true":
				value = true
			case "false":
				value = false
			case "null":
				value = nil
			}
		}
		i, seen := index[key]
		switch {
		case isArray && !seen:
			index[key] = len(out)
			out = append(out, iniEntry{key, []any{value}})
		case isArray:
			if a, ok := out[i].value.([]any); ok {
				out[i].value = append(a, value)
			} else {
				out[i].value = []any{out[i].value, value}
			}
		case seen:
			// A key set again: an array (from key[]) gets the value too.
			if a, ok := out[i].value.([]any); ok {
				out[i].value = append(a, value)
			} else {
				out[i].value = value
			}
		default:
			index[key] = len(out)
			out = append(out, iniEntry{key, value})
		}
	}
	return out, nil
}

// iniUnsafe is ini's unsafe: a quoted value is JSON.parse'd (single quotes
// dropped first), and left as it is where that fails; else ; and # start a
// comment unless escaped with \.
func iniUnsafe(val string) any {
	val = jsTrim(val)
	if (strings.HasPrefix(val, `"`) && strings.HasSuffix(val, `"`)) || (strings.HasPrefix(val, "'") && strings.HasSuffix(val, "'")) {
		v := val
		if v[0] == '\'' {
			if len(v) >= 2 {
				v = v[1 : len(v)-1]
			} else {
				v = ""
			}
		}
		d := json.NewDecoder(strings.NewReader(v))
		d.UseNumber()
		var parsed, extra any
		if err := d.Decode(&parsed); err == nil && d.Decode(&extra) == io.EOF {
			return jsonToJS(parsed)
		}
		return v
	}
	var b strings.Builder
	esc := false
	for i := 0; i < len(val); i++ {
		ch := val[i]
		switch {
		case esc:
			if ch == '\\' || ch == ';' || ch == '#' {
				b.WriteByte(ch)
			} else {
				b.WriteByte('\\')
				b.WriteByte(ch)
			}
			esc = false
		case ch == ';' || ch == '#':
			i = len(val)
		case ch == '\\':
			esc = true
		default:
			b.WriteByte(ch)
		}
	}
	if esc {
		b.WriteByte('\\')
	}
	return jsTrim(b.String())
}

// jsonToJS is a decoded JSON value with JavaScript's numbers.
func jsonToJS(v any) any {
	switch v := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(v.String(), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return math.NaN()
		}
		return f
	case []any:
		for i, e := range v {
			v[i] = jsonToJS(e)
		}
	case map[string]any:
		for k, e := range v {
			v[k] = jsonToJS(e)
		}
	}
	return v
}

var envExprRe = regexp.MustCompile(`(\\*)\$\{([^${}?]+)(\?)?\}`)

// envReplace is @npmcli/config's env-replace: ${NAME} is the variable's
// value (left as it is when unset), ${NAME?} empty when unset, and an odd
// number of backslashes before $ escapes the reference.
func envReplace(s string, lookup func(string) (string, bool)) string {
	return envExprRe.ReplaceAllStringFunc(s, func(orig string) string {
		m := envExprRe.FindStringSubmatch(orig)
		esc, name, modifier := m[1], m[2], m[3]
		val, ok := lookup(name)
		if !ok {
			val = "${" + name + "}"
			if modifier == "?" {
				val = ""
			}
		}
		if len(esc)%2 == 1 {
			return orig[(len(esc)+1)/2:]
		}
		return esc[len(esc)/2:] + val
	})
}
