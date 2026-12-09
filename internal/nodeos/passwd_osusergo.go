//go:build linux && osusergo

package nodeos

import (
	"os"
	"syscall"
)

// The osusergo lookup is glibc's files backend and nothing else. It cannot
// consult the other nsswitch sources libc may use (sss, ldap, systemd or
// winbind, for example) or their caches.

func readPasswdDatabase() (string, error) {
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// PasswdEntry is uv_os_get_passwd2 over /etc/passwd. A uid no entry has is
// ENOENT, the error the libc implementation reports when getpwuid_r leaves
// its result null.
func PasswdEntry(uid uint32) (Passwd, error) {
	contents, err := readPasswdDatabase()
	if err != nil {
		return Passwd{}, err
	}
	if entry, ok := lookupPasswdUID(contents, uid); ok {
		return entry, nil
	}
	return Passwd{}, syscall.ENOENT
}

// UserUID resolves a user name through /etc/passwd.
func UserUID(name string) (uint32, bool) {
	contents, err := readPasswdDatabase()
	if err != nil {
		return 0, false
	}
	entry, ok := lookupPasswdName(contents, name)
	return uint32(entry.UID), ok
}

// UserName resolves a uid through /etc/passwd.
func UserName(uid uint32) (string, bool) {
	p, err := PasswdEntry(uid)
	if err != nil {
		return "", false
	}
	return p.Username, true
}

// GroupGID resolves a group name through /etc/group.
func GroupGID(name string) (uint32, bool) {
	b, err := os.ReadFile("/etc/group")
	if err != nil {
		return 0, false
	}
	return lookupGroupGID(string(b), name)
}

// initGroups is initgroups(3) over /etc/group. It uses only the files
// database, so memberships that come from another nsswitch source are not
// part of the list it installs.
func initGroups(user string, gid uint32) error {
	if user == "" {
		return syscall.EINVAL
	}
	b, err := os.ReadFile("/etc/group")
	if err != nil {
		return err
	}
	ids := initGroupIDs(string(b), user, gid)
	gids := make([]int, len(ids))
	for i, id := range ids {
		gids[i] = int(id)
	}
	return syscall.Setgroups(gids)
}
