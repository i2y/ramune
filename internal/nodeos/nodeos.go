// Package nodeos holds Go translations of the libuv operating-system and
// process primitives that Node's os module and process object use.
package nodeos

// Utsname is uv_utsname_t.
type Utsname struct {
	Sysname string
	Release string
	Version string
	Machine string
}

// CPUTimes is uv_cpu_times_t, in milliseconds.
type CPUTimes struct {
	User uint64
	Nice uint64
	Sys  uint64
	Idle uint64
	IRQ  uint64
}

// CPUInfo is uv_cpu_info_t.
type CPUInfo struct {
	Model string
	Speed int
	Times CPUTimes
}

// InterfaceAddress is uv_interface_address_t with its addresses already
// formatted. Family is Node's "IPv4", "IPv6", or "unknown".
type InterfaceAddress struct {
	Name     string
	Address  string
	Netmask  string
	Family   string
	MAC      string
	Internal bool
	ScopeID  uint32
	HasScope bool
}

// Passwd is uv_passwd_t. ShellValid distinguishes a null shell from the
// empty string.
type Passwd struct {
	UID        uint32
	GID        uint32
	Username   string
	HomeDir    string
	Shell      string
	ShellValid bool
}

// Rusage is uv_rusage_t. Times are split into seconds and microseconds; the
// other fields have getrusage's units except MaxRSS, which every platform
// file normalizes to kilobytes as libuv does.
type Rusage struct {
	UtimeSec  int64
	UtimeUsec int64
	StimeSec  int64
	StimeUsec int64
	MaxRSS    int64
	IXRSS     int64
	IDRSS     int64
	ISRSS     int64
	MinFlt    int64
	MajFlt    int64
	NSwap     int64
	InBlock   int64
	OuBlock   int64
	MsgSnd    int64
	MsgRcv    int64
	NSignals  int64
	Nvcsw     int64
	Nivcsw    int64
}
