package ramune

import "testing"

// The translation table is platform-independent data, so every entry can be
// checked without Windows.
func TestUVWindowsErrorNames(t *testing.T) {
	want := map[uint32]string{
		10013: "EACCES",
		740:   "EACCES",
		1920:  "EACCES",
		1227:  "EADDRINUSE",
		10048: "EADDRINUSE",
		10049: "EADDRNOTAVAIL",
		10047: "EAFNOSUPPORT",
		10035: "EAGAIN",
		232:   "EAGAIN",
		10037: "EALREADY",
		1004:  "EBADF",
		6:     "EBADF",
		33:    "EBUSY",
		231:   "EBUSY",
		32:    "EBUSY",
		995:   "ECANCELED",
		10004: "ECANCELED",
		1113:  "ECHARSET",
		1236:  "ECONNABORTED",
		10053: "ECONNABORTED",
		1225:  "ECONNREFUSED",
		10061: "ECONNREFUSED",
		64:    "ECONNRESET",
		10054: "ECONNRESET",
		183:   "EEXIST",
		80:    "EEXIST",
		998:   "EFAULT",
		10014: "EFAULT",
		1232:  "EHOSTUNREACH",
		10065: "EHOSTUNREACH",
		122:   "EINVAL",
		13:    "EINVAL",
		87:    "EINVAL",
		1464:  "EINVAL",
		10022: "EINVAL",
		10046: "EINVAL",
		1102:  "EIO",
		1111:  "EIO",
		23:    "EIO",
		1166:  "EIO",
		1165:  "EIO",
		1393:  "EIO",
		1129:  "EIO",
		1101:  "EIO",
		31:    "EIO",
		1106:  "EIO",
		1117:  "EIO",
		1104:  "EIO",
		205:   "EIO",
		110:   "EIO",
		1103:  "EIO",
		156:   "EIO",
		10056: "EISCONN",
		1921:  "ELOOP",
		4:     "EMFILE",
		10024: "EMFILE",
		10040: "EMSGSIZE",
		111:   "ENAMETOOLONG",
		206:   "ENAMETOOLONG",
		1231:  "ENETUNREACH",
		10051: "ENETUNREACH",
		10055: "ENOBUFS",
		161:   "ENOENT",
		267:   "ENOENT",
		203:   "ENOENT",
		2:     "ENOENT",
		123:   "ENOENT",
		15:    "ENOENT",
		4392:  "ENOENT",
		126:   "ENOENT",
		3:     "ENOENT",
		11001: "ENOENT",
		11004: "ENOENT",
		8:     "ENOMEM",
		14:    "ENOMEM",
		82:    "ENOSPC",
		112:   "ENOSPC",
		277:   "ENOSPC",
		1100:  "ENOSPC",
		39:    "ENOSPC",
		2250:  "ENOTCONN",
		10057: "ENOTCONN",
		145:   "ENOTEMPTY",
		10038: "ENOTSOCK",
		50:    "ENOTSUP",
		109:   "EOF",
		5:     "EPERM",
		1314:  "EPERM",
		230:   "EPIPE",
		233:   "EPIPE",
		10058: "EPIPE",
		10043: "EPROTONOSUPPORT",
		19:    "EROFS",
		121:   "ETIMEDOUT",
		10060: "ETIMEDOUT",
		17:    "EXDEV",
		1:     "EISDIR",
		208:   "E2BIG",
		10044: "ESOCKTNOSUPPORT",
		193:   "EFTYPE",
	}
	if len(uvWindowsErrorNames) != len(want) {
		t.Fatalf("table length: got %d, want %d", len(uvWindowsErrorNames), len(want))
	}
	for code, name := range want {
		got, ok := uvWindowsErrorName(code)
		if !ok || got != name {
			t.Errorf("uvWindowsErrorName(%d): got %q, %v; want %q", code, got, ok, name)
		}
	}
	for code := range uvWindowsErrorNames {
		if want[code] == "" {
			t.Errorf("table has unexpected code %d", code)
		}
	}
	if _, ok := uvWindowsErrorName(0); ok {
		t.Error("code 0 translated")
	}
	if _, ok := uvWindowsErrorName(999999); ok {
		t.Error("an unlisted code translated")
	}
}
