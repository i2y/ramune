//go:build windows

package nodecolor

import (
	"strconv"

	"golang.org/x/sys/windows"
)

func windowsRelease() string {
	v := windows.RtlGetVersion()
	return strconv.Itoa(int(v.MajorVersion)) + "." + strconv.Itoa(int(v.MinorVersion)) + "." + strconv.Itoa(int(v.BuildNumber))
}
