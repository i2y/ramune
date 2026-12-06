// Package nodeconst holds the constants of Node.js v26.14.0 that depend on
// the platform: those of os.constants and fs.constants, which Node's
// internalBinding('constants') holds, and the errors of libuv that its
// internalBinding('uv') holds.
//
// scripts/nodeconstants generates the tables (zconst_*.go) from Node's and
// libuv's sources and each platform's system headers. A platform without
// tables has none of these constants.
package nodeconst

import (
	"encoding/json"
	"sync"
)

// A Constant is a property of one of Node's constants objects.
type Constant struct {
	Name  string
	Value int64
}

// A UVError is an error of libuv's UV_ERRNO_MAP: its code, which is the
// negated errno value on a system that defines the errno and a number of
// libuv's own otherwise, its name and its message.
type UVError struct {
	Value   int64
	Name    string
	Message string
}

// Tables are the constants of a platform, each list in Node's order.
type Tables struct {
	OS       []Constant // os.constants' own (UV_UDP_REUSEADDR)
	Dlopen   []Constant // os.constants.dlopen
	Errno    []Constant // os.constants.errno
	Signals  []Constant // os.constants.signals
	Priority []Constant // os.constants.priority
	Fs       []Constant // fs.constants
	UV       []UVError  // libuv's errors, in UV_ERRNO_MAP's order, each with a code of its own
}

// Current returns the tables of the platform the program is built for, or
// nil if there are none.
func Current() *Tables {
	return tables
}

var (
	jsonOnce  sync.Once
	jsonParts map[string]string
)

// JSON returns a part of the current platform's tables as the runtime's
// JavaScript reads them, and whether there is such a part:
//   - "fs", fs.constants: a list of [name, value];
//   - "os", os.constants: an object whose "os" (its own constants), "dlopen",
//     "errno", "signals" and "priority" are lists of [name, value];
//   - "uv", libuv's errors: a list of [code, name, message].
//
// Without tables every list is empty.
func JSON(part string) (string, bool) {
	jsonOnce.Do(func() {
		t := tables
		if t == nil {
			t = &Tables{}
		}
		pairs := func(cs []Constant) [][2]any {
			out := make([][2]any, len(cs))
			for i, c := range cs {
				out[i] = [2]any{c.Name, c.Value}
			}
			return out
		}
		uv := make([][3]any, len(t.UV))
		for i, e := range t.UV {
			uv[i] = [3]any{e.Value, e.Name, e.Message}
		}
		parts := map[string]any{
			"fs": pairs(t.Fs),
			"os": struct {
				OS       [][2]any `json:"os"`
				Dlopen   [][2]any `json:"dlopen"`
				Errno    [][2]any `json:"errno"`
				Signals  [][2]any `json:"signals"`
				Priority [][2]any `json:"priority"`
			}{pairs(t.OS), pairs(t.Dlopen), pairs(t.Errno), pairs(t.Signals), pairs(t.Priority)},
			"uv": uv,
		}
		jsonParts = make(map[string]string, len(parts))
		for name, v := range parts {
			b, err := json.Marshal(v)
			if err != nil {
				panic(err)
			}
			jsonParts[name] = string(b)
		}
	})
	text, ok := jsonParts[part]
	return text, ok
}
