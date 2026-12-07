package ramune

import (
	"os"
	"os/user"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// envStore is the environment that process.env reads and writes, as
// Node's KVStore is an Environment's (src/node_env_var.cc).
//
// A Runtime's own is the process's environment, which its writes overlay.
// Node's main thread writes the process's environment (RealEnvStore, over
// setenv(3)). A Ramune process runs many Runtimes, which would all see each
// other's writes there, so a Runtime keeps its writes to itself: its
// scripts and the child processes they start see them, as the environment
// process.env lists (child_process in nodecompat.go). A worker's is a map of
// its own (MapKVStore): a copy of its parent's, the Worker's env option, or
// its parent's own (SHARE_ENV).
type envStore struct {
	mu sync.Mutex
	// live: the store is the process's environment overlaid by vals and
	// unset. Otherwise vals is the whole environment.
	live bool
	vals map[string]envVar // by envKey in a live store
	// unset holds the keys deleted from the process's environment.
	unset map[string]bool
	// order holds the keys of vals in the order their variables were added:
	// in a live store only those the process's environment lacked, which
	// setenv(3) puts at the end of the environment.
	order []string
}

type envVar struct{ name, value string }

// newProcessEnv is a Runtime's environment: the process's.
func newProcessEnv() *envStore {
	return &envStore{live: true, vals: map[string]envVar{}, unset: map[string]bool{}}
}

// newMapEnv is an environment of its own with the variables of pairs, as
// MapKVStore::AssignFromObject makes a worker's from its env option.
func newMapEnv(pairs [][2]string) *envStore {
	s := &envStore{vals: map[string]envVar{}}
	for _, p := range pairs {
		s.set(p[0], p[1])
	}
	return s
}

// envKey is the key of a variable of the process's environment: its name,
// without case on Windows, whose variable names have none.
func envKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// cString is s as a C string carries it: up to its first NUL.
func cString(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

// processEnvName reports whether setenv(3) takes name: neither empty nor
// containing '=' (on Windows, Node also ignores names that start with '=',
// its hidden variables).
func processEnvName(name string) bool {
	return name != "" && !strings.Contains(name, "=")
}

// get returns the variable name's value. Both stores look names up as C
// strings, up to a NUL.
func (s *envStore) get(name string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getLocked(cString(name))
}

func (s *envStore) getLocked(name string) (string, bool) {
	if !s.live {
		v, ok := s.vals[name]
		return v.value, ok
	}
	if !processEnvName(name) {
		return "", false
	}
	k := envKey(name)
	if v, ok := s.vals[k]; ok {
		return v.value, true
	}
	if s.unset[k] {
		return "", false
	}
	return os.LookupEnv(name)
}

// set sets the variable name to value. The process's environment takes
// what setenv(3) takes: C strings, and no name it rejects. A map takes any
// name but the empty one, and keeps a NUL (MapKVStore::Set).
func (s *envStore) set(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.live {
		if name == "" {
			return
		}
		if _, ok := s.vals[name]; !ok {
			s.order = append(s.order, name)
		}
		s.vals[name] = envVar{name, value}
		return
	}
	name, value = cString(name), cString(value)
	if !processEnvName(name) {
		return
	}
	k := envKey(name)
	if _, ok := s.vals[k]; !ok {
		if _, inProcess := os.LookupEnv(name); s.unset[k] || !inProcess {
			s.order = append(s.order, k)
		}
	}
	delete(s.unset, k)
	s.vals[k] = envVar{name, value}
}

// delete deletes the variable name.
func (s *envStore) delete(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live {
		name = cString(name)
		if !processEnvName(name) {
			return
		}
		name = envKey(name)
		s.unset[name] = true
	}
	if _, ok := s.vals[name]; !ok {
		return
	}
	delete(s.vals, name)
	for i, k := range s.order {
		if k == name {
			s.order = append(s.order[:i:i], s.order[i+1:]...)
			break
		}
	}
}

// names returns the names of the variables: the process's in the order of
// its environment, followed by those set since, and a map's in the order
// they were added. Node's map is unordered (std::unordered_map), so any
// order is one Node could give.
func (s *envStore) names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.namesLocked()
}

func (s *envStore) namesLocked() []string {
	names := make([]string, 0, len(s.vals))
	if !s.live {
		for _, k := range s.order {
			names = append(names, s.vals[k].name)
		}
		return names
	}
	seen := make(map[string]bool, len(s.order))
	for _, k := range s.order {
		seen[k] = true
	}
	for _, kv := range os.Environ() {
		// Windows lists hidden variables, whose names start with '='.
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			continue
		}
		name := kv[:i]
		k := envKey(name)
		if seen[k] || s.unset[k] {
			continue
		}
		seen[k] = true
		if v, ok := s.vals[k]; ok {
			name = v.name
		}
		names = append(names, name)
	}
	for _, k := range s.order {
		names = append(names, s.vals[k].name)
	}
	// A variable set in place whose name the process's environment lost
	// since (os.Unsetenv in Go code): it is still the Runtime's.
	var lost []string
	for k, v := range s.vals {
		if !seen[k] {
			lost = append(lost, v.name)
		}
	}
	sort.Strings(lost)
	return append(names, lost...)
}

// pairs returns the variables that allow takes as "name=value" strings,
// the environment of a child process (KVStore::Pairs).
func (s *envStore) pairs(allow func(string) bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.namesLocked()
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		if !allow(name) {
			continue
		}
		if v, ok := s.getLocked(name); ok {
			pairs = append(pairs, name+"="+v)
		}
	}
	return pairs
}

// clone is a copy of the store, as a map: a worker's environment, which
// Node copies from its parent's when the Worker is made (KVStore::Clone).
func (s *envStore) clone() *envStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.namesLocked()
	c := &envStore{vals: make(map[string]envVar, len(names)), order: make([]string, 0, len(names))}
	for _, name := range names {
		if v, ok := s.getLocked(name); ok {
			c.order = append(c.order, name)
			c.vals[name] = envVar{name, v}
		}
	}
	return c
}

// homedirEnv is the variable that names the home directory, which
// uv_os_homedir reads before the user database.
func homedirEnv() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}

// installEnvLocked registers __go_env(op, name, value), the native of
// process.env: get, has, set and delete of a variable, keys, the names, and
// pairs, the environment of a child process. A script reads only the
// variables its permissions allow, and setting or deleting another throws.
// homedir is os.homedir(): the home directory variable of the process's
// environment (a worker's, Node's real environment, is its main Runtime's),
// or the user database's.
func (r *Runtime) installEnvLocked() error {
	if r.env == nil {
		r.env = newProcessEnv()
	}
	if r.procEnv == nil {
		r.procEnv = r.env
	}
	env := r.env
	allow := func(name string) bool { return r.perms.CheckEnv(name) == nil }
	return r.registerFuncLocked("__go_env", func(args []any) (any, error) {
		op, _ := goFuncArg(args, 0).(string)
		name, _ := goFuncArg(args, 1).(string)
		switch op {
		case "get":
			if v, ok := env.get(name); ok && allow(cString(name)) {
				return v, nil
			}
			return nil, nil
		case "has":
			_, ok := env.get(name)
			return ok && allow(cString(name)), nil
		case "set":
			if err := r.perms.CheckEnv(cString(name)); err != nil {
				return nil, err
			}
			value, _ := goFuncArg(args, 2).(string)
			env.set(name, value)
			return nil, nil
		case "delete":
			if err := r.perms.CheckEnv(cString(name)); err != nil {
				return nil, err
			}
			env.delete(name)
			return nil, nil
		case "keys":
			names := env.names()
			out := make(jsArray, 0, len(names))
			for _, name := range names {
				if allow(name) {
					out = append(out, name)
				}
			}
			return out, nil
		case "pairs":
			pairs := env.pairs(allow)
			out := make(jsArray, len(pairs))
			for i, p := range pairs {
				out[i] = p
			}
			return out, nil
		case "homedir":
			name := homedirEnv()
			if err := r.perms.CheckEnv(name); err != nil {
				return nil, err
			}
			if v, ok := r.procEnv.get(name); ok {
				return v, nil
			}
			u, err := user.Current()
			if err != nil {
				return nil, err
			}
			return u.HomeDir, nil
		}
		return nil, nil
	})
}
