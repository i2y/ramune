package ramune_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/i2y/ramune/internal/nodeconst"
)

// nodeConstantPairs is a list of internal/nodeconst's constants as the
// probe below prints an object's: [name, value] for each own property.
func nodeConstantPairs(cs ...[]nodeconst.Constant) [][2]any {
	// Object.assign over the lists: a name keeps its first place and takes
	// the last value.
	var names []string
	values := map[string]int64{}
	for _, list := range cs {
		for _, c := range list {
			if _, ok := values[c.Name]; !ok {
				names = append(names, c.Name)
			}
			values[c.Name] = c.Value
		}
	}
	out := make([][2]any, len(names))
	for i, name := range names {
		out[i] = [2]any{name, values[name]}
	}
	return out
}

func jsonText(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestNodeConstants checks os.constants, fs.constants and the constants
// module against internal/nodeconst's tables of the platform, whose own tests
// compare them with Node's, and the attributes, prototypes and freezing of
// Node's objects.
func TestNodeConstants(t *testing.T) {
	tables := nodeconst.Current()
	if tables == nil {
		t.Skip("no Node constants for this platform")
	}
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	v, err := r.Eval(`JSON.stringify((function() {
		var fs = require('fs');
		// Before anything reads it.
		var fsConstantsFirst = Object.getOwnPropertyDescriptor(fs, 'constants');
		var os = require('os');
		var c = require('constants');
		function pairs(o) {
			return Object.keys(o).filter(function(k) { return typeof o[k] === 'number'; }).map(function(k) { return [k, o[k]]; });
		}
		function attrs(o, k) {
			var d = Object.getOwnPropertyDescriptor(o, k);
			return d === undefined ? null : [d.writable, d.enumerable, d.configurable, 'value' in d];
		}
		var oc = os.constants;
		return {
			os: pairs(oc),
			osKeys: Object.keys(oc),
			dlopen: pairs(oc.dlopen),
			errno: pairs(oc.errno),
			signals: pairs(oc.signals),
			priority: pairs(oc.priority),
			fs: pairs(fs.constants),
			constants: pairs(c),
			attrs: [
				attrs(os, 'constants'), [fsConstantsFirst.writable, fsConstantsFirst.enumerable, fsConstantsFirst.configurable, 'value' in fsConstantsFirst],
				attrs(oc, 'UV_UDP_REUSEADDR'),
				attrs(oc, 'errno'), attrs(oc.errno, Object.keys(oc.errno)[0]), attrs(oc.signals, 'SIGINT'),
				attrs(fs.constants, 'O_RDONLY'), attrs(os, 'EOL'), attrs(os, 'devNull'),
			],
			nullPrototypes: [oc, oc.dlopen, oc.errno, oc.signals, oc.priority, fs.constants].every(function(o) {
				return Object.getPrototypeOf(o) === null;
			}),
			frozen: [Object.isFrozen(oc.signals), Object.isFrozen(oc.errno), Object.isExtensible(fs.constants), Object.isFrozen(c)],
			same: [fs.promises.constants === fs.constants, require('node:os').constants === oc, require('node:constants') === c,
				Object.getPrototypeOf(c) === Object.prototype],
		};
	})())`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	var got struct {
		OS, Dlopen, Errno, Signals, Priority, Fs, Constants [][2]any
		OSKeys                                              []string
		Attrs                                               [][4]bool
		NullPrototypes                                      bool
		Frozen, Same                                        []bool
	}
	if err := json.Unmarshal([]byte(v.String()), &got); err != nil {
		t.Fatalf("%v: %s", err, v.String())
	}
	for _, c := range []struct {
		name      string
		got, want [][2]any
	}{
		{"os.constants", got.OS, nodeConstantPairs(tables.OS)},
		{"os.constants.dlopen", got.Dlopen, nodeConstantPairs(tables.Dlopen)},
		{"os.constants.errno", got.Errno, nodeConstantPairs(tables.Errno)},
		{"os.constants.signals", got.Signals, nodeConstantPairs(tables.Signals)},
		{"os.constants.priority", got.Priority, nodeConstantPairs(tables.Priority)},
		{"fs.constants", got.Fs, nodeConstantPairs(tables.Fs)},
		// lib/constants.js; Node also copies crypto.constants, OpenSSL's,
		// which the runtime does not have.
		{"require('constants')", got.Constants, nodeConstantPairs(tables.Dlopen, tables.Errno, tables.Priority, tables.Signals, tables.Fs)},
	} {
		if g, w := jsonText(t, c.got), jsonText(t, c.want); g != w {
			t.Errorf("%s:\n got %s\nwant %s", c.name, g, w)
		}
	}
	var osKeys []string
	for _, c := range tables.OS {
		osKeys = append(osKeys, c.Name)
	}
	osKeys = append(osKeys, "dlopen", "errno", "signals", "priority")
	if !slices.Equal(got.OSKeys, osKeys) {
		t.Errorf("os.constants' keys: got %v, want %v", got.OSKeys, osKeys)
	}
	// What Node v26.14.0 gives: NODE_DEFINE_CONSTANT's read-only constants,
	// os.constants' plain objects, and lib/os.js's and lib/fs.js's
	// properties.
	constant := [4]bool{false, true, false, true}
	wantAttrs := [][4]bool{constant, constant, constant, {true, true, true, true}, constant, constant, constant,
		{false, true, true, true}, {false, true, true, true}}
	if g, w := jsonText(t, got.Attrs), jsonText(t, wantAttrs); g != w {
		t.Errorf("attributes:\n got %s\nwant %s", g, w)
	}
	if !got.NullPrototypes {
		t.Error("a constants object has a prototype")
	}
	if !slices.Equal(got.Frozen, []bool{true, false, true, true}) {
		t.Errorf("frozen (signals, errno, fs.constants extensible, constants module): got %v", got.Frozen)
	}
	if !slices.Equal(got.Same, []bool{true, true, true, true}) {
		t.Errorf("identities: got %v", got.Same)
	}
}

// TestNodeSystemErrors checks util.getSystemErrorName, getSystemErrorMessage
// and getSystemErrorMap, which lib/util.js gets from internalBinding('uv'),
// against libuv's errors of the platform, and the errors of their checks
// against what Node v26.14.0 throws.
func TestNodeSystemErrors(t *testing.T) {
	tables := nodeconst.Current()
	if tables == nil {
		t.Skip("no Node constants for this platform")
	}
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	// A code that libuv does not have.
	unknown := int64(-99999)
	for slices.ContainsFunc(tables.UV, func(e nodeconst.UVError) bool { return e.Value == unknown }) {
		unknown--
	}
	codes := []int64{unknown}
	for _, e := range tables.UV {
		codes = append(codes, e.Value)
	}
	v, err := r.Eval(fmt.Sprintf(`JSON.stringify((function() {
		var util = require('util');
		function call(f, arg) {
			try { return f(arg); } catch (e) { return e.code + ': ' + e.message; }
		}
		var codes = %s;
		var bad = [0, 1, -0.5, '-2', NaN, Math.pow(2, 53), -Math.pow(2, 53), undefined];
		var map = util.getSystemErrorMap();
		return {
			names: codes.map(function(c) { return util.getSystemErrorName(c); }),
			messages: codes.map(function(c) { return util.getSystemErrorMessage(c); }),
			badNames: bad.map(function(c) { return call(util.getSystemErrorName, c); }),
			badMessages: bad.map(function(c) { return call(util.getSystemErrorMessage, c); }),
			isMap: map instanceof Map,
			fresh: util.getSystemErrorMap() !== map,
			map: Array.from(map),
		};
	})())`, jsonText(t, codes)))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	var got struct {
		Names, Messages, BadNames, BadMessages []string
		IsMap, Fresh                           bool
		Map                                    [][2]any
	}
	if err := json.Unmarshal([]byte(v.String()), &got); err != nil {
		t.Fatalf("%v: %s", err, v.String())
	}

	// libuv's errors, each with a code of its own (internal/nodeconst's
	// TestUVCodes), in getErrorMap's order.
	unknownText := fmt.Sprintf("Unknown system error %d", unknown)
	wantNames := []string{unknownText}
	wantMessages := []string{unknownText}
	var wantMap [][2]any
	for _, e := range tables.UV {
		wantNames = append(wantNames, e.Name)
		wantMessages = append(wantMessages, e.Message)
		wantMap = append(wantMap, [2]any{e.Value, []string{e.Name, e.Message}})
	}
	if !slices.Equal(got.Names, wantNames) {
		t.Errorf("getSystemErrorName:\n got %q\nwant %q", got.Names, wantNames)
	}
	if !slices.Equal(got.Messages, wantMessages) {
		t.Errorf("getSystemErrorMessage:\n got %q\nwant %q", got.Messages, wantMessages)
	}
	if g, w := jsonText(t, got.Map), jsonText(t, wantMap); g != w {
		t.Errorf("getSystemErrorMap:\n got %s\nwant %s", g, w)
	}
	if !got.IsMap || !got.Fresh {
		t.Errorf("getSystemErrorMap: Map %v, a new one each call %v", got.IsMap, got.Fresh)
	}

	// Node v26.14.0's errors.
	outOfRange := func(received string) string {
		return `ERR_OUT_OF_RANGE: The value of "err" is out of range. It must be a negative integer. Received ` + received
	}
	wantBad := []string{
		outOfRange("0"),
		outOfRange("1"),
		outOfRange("-0.5"),
		`ERR_INVALID_ARG_TYPE: The "err" argument must be of type number. Received type string ('-2')`,
		outOfRange("NaN"),
		outOfRange("9_007_199_254_740_992"),
		outOfRange("-9_007_199_254_740_992"),
		`ERR_INVALID_ARG_TYPE: The "err" argument must be of type number. Received undefined`,
	}
	if !slices.Equal(got.BadNames, wantBad) {
		t.Errorf("getSystemErrorName's errors:\n got %q\nwant %q", got.BadNames, wantBad)
	}
	if !slices.Equal(got.BadMessages, wantBad) {
		t.Errorf("getSystemErrorMessage's errors:\n got %q\nwant %q", got.BadMessages, wantBad)
	}
}
