//go:build darwin || linux

package nodeos

import (
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
)

var libcDB struct {
	once                                                                        sync.Once
	getpwuid, getpwnam, getgrnam, initgroups, strerror, getifaddrs, freeifaddrs uintptr
}

func loadLibcDB() {
	libcDB.once.Do(func() {
		names := []string{"/usr/lib/libSystem.B.dylib"}
		if runtime.GOOS == "linux" {
			names = []string{"libc.so.6", "libc.musl-x86_64.so.1", "libc.musl-aarch64.so.1"}
		}
		for _, name := range names {
			lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				continue
			}
			libcDB.getpwuid, _ = purego.Dlsym(lib, "getpwuid_r")
			libcDB.getpwnam, _ = purego.Dlsym(lib, "getpwnam_r")
			libcDB.getgrnam, _ = purego.Dlsym(lib, "getgrnam_r")
			libcDB.initgroups, _ = purego.Dlsym(lib, "initgroups")
			libcDB.strerror, _ = purego.Dlsym(lib, "strerror")
			libcDB.getifaddrs, _ = purego.Dlsym(lib, "getifaddrs")
			libcDB.freeifaddrs, _ = purego.Dlsym(lib, "freeifaddrs")
			return
		}
	})
}
