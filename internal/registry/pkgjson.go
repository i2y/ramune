package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// package.json is edited as npm edits it (@npmcli/package-json over
// json-parse-even-better-errors): the document is JSON.parse's object, in
// its key order, and is written back with JSON.stringify, in the
// indentation and line ending the file had, only when that changes it.

// jsonObject is an object of JSON.parse: its keys in order, a duplicate
// key's last value at its first place.
type jsonObject struct {
	keys []string
	vals map[string]any
}

func newJSONObject() *jsonObject { return &jsonObject{vals: map[string]any{}} }

func (o *jsonObject) get(k string) (any, bool) {
	v, ok := o.vals[k]
	return v, ok
}

func (o *jsonObject) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *jsonObject) del(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, key := range o.keys {
		if key == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// ordered returns the keys in a JavaScript object's order: array indices
// ascending, then the others as they were added.
func (o *jsonObject) ordered() []string {
	var idx, rest []string
	for _, k := range o.keys {
		if isArrayIndex(k) {
			idx = append(idx, k)
		} else {
			rest = append(rest, k)
		}
	}
	sort.Slice(idx, func(i, j int) bool {
		a, _ := strconv.ParseUint(idx[i], 10, 64)
		b, _ := strconv.ParseUint(idx[j], 10, 64)
		return a < b
	})
	return append(idx, rest...)
}

func isArrayIndex(k string) bool {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return false
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < math.MaxUint32
}

// parseJSON is JSON.parse into jsonObject, []any, string, float64, bool
// and nil.
func parseJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseJSONValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON value")
	}
	return v, nil
}

func parseJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := newJSONObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := parseJSONValue(dec)
				if err != nil {
					return nil, err
				}
				o.set(kt.(string), v)
			}
			_, err := dec.Token()
			return o, err
		case '[':
			list := []any{}
			for dec.More() {
				v, err := parseJSONValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
	case json.Number:
		return strconv.ParseFloat(string(t), 64)
	}
	return tok, nil
}

// stringifyJSON is JSON.stringify(v, null, gap).
func stringifyJSON(v any, gap string) string {
	if utf16Len(gap) > 10 {
		gap = string(utf16.Decode(utf16.Encode([]rune(gap))[:10]))
	}
	var b strings.Builder
	writeJSON(&b, v, gap, "")
	return b.String()
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

func writeJSON(b *strings.Builder, v any, gap, indent string) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			b.WriteString("null")
		} else {
			b.WriteString(jsNumberToString(x))
		}
	case string:
		writeJSONString(b, x)
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		inner := indent + gap
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if gap != "" {
				b.WriteString("\n" + inner)
			}
			writeJSON(b, e, gap, inner)
		}
		if gap != "" {
			b.WriteString("\n" + indent)
		}
		b.WriteByte(']')
	case *jsonObject:
		keys := x.ordered()
		if len(keys) == 0 {
			b.WriteString("{}")
			return
		}
		inner := indent + gap
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if gap != "" {
				b.WriteString("\n" + inner)
			}
			writeJSONString(b, k)
			b.WriteByte(':')
			if gap != "" {
				b.WriteByte(' ')
			}
			writeJSON(b, x.vals[k], gap, inner)
		}
		if gap != "" {
			b.WriteString("\n" + indent)
		}
		b.WriteByte('}')
	}
}

// writeJSONString is JSON.stringify's QuoteJSONString.
func writeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// jsNumberToString is Number::toString for a finite number.
func jsNumberToString(f float64) string {
	if f == 0 {
		return "0"
	}
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	e := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde±xx
	mant, exp, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	x, _ := strconv.Atoi(exp)
	k, n := len(digits), x+1
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	}
	expSign := "+"
	if n-1 < 0 {
		expSign = "-"
	}
	ex := n - 1
	if ex < 0 {
		ex = -ex
	}
	if k == 1 {
		return sign + digits + "e" + expSign + strconv.Itoa(ex)
	}
	return sign + digits[:1] + "." + digits[1:] + "e" + expSign + strconv.Itoa(ex)
}

var (
	// json-parse-even-better-errors' patterns, with JavaScript's \s.
	jsonEmptyRe  = regexp.MustCompile(`^(?:\{\}|\[\])((?:\r?\n)+)?$`)
	jsonFormatRe = regexp.MustCompile(`^[` + jsSpace + `]*[{[]((?:\r?\n)+)([` + jsSpace + `\t]*)`)
)

// packageJSON is a project's package.json as @npmcli/package-json holds
// it.
type packageJSON struct {
	path    string
	exists  bool
	raw     string // the file as read
	content *jsonObject
	indent  string
	newline string
}

// loadPackageJSON reads path; a missing file is an empty document when
// create is set.
func loadPackageJSON(path string, create bool) (*packageJSON, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && create {
		return &packageJSON{path: path, content: newJSONObject(), indent: "  ", newline: "\n"}, nil
	}
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) {
		data = bytes.ToValidUTF8(data, []byte("\uFFFD"))
	}
	text := strings.TrimPrefix(string(data), "\uFEFF")
	v, err := parseJSON([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("invalid package.json %s: %w", path, err)
	}
	obj, ok := v.(*jsonObject)
	if !ok {
		return nil, fmt.Errorf("invalid package.json %s: not an object", path)
	}
	p := &packageJSON{path: path, exists: true, raw: string(data), content: obj}
	if m := jsonEmptyRe.FindStringSubmatch(text); m != nil {
		p.newline, p.indent = m[1], "  "
		if p.newline == "" {
			p.newline = "\n"
		}
	} else if m := jsonFormatRe.FindStringSubmatch(text); m != nil {
		p.newline, p.indent = m[1], m[2]
	}
	return p, nil
}

// save writes the document when it differs from the file.
func (p *packageJSON) save() error {
	text := strings.ReplaceAll(stringifyJSON(p.content, p.indent)+"\n", "\n", p.newline)
	if p.exists && jsTrim(text) == jsTrim(p.raw) {
		return nil
	}
	if err := writeFileAtomic(p.path, []byte(text)); err != nil {
		return err
	}
	p.raw, p.exists = text, true
	return nil
}

// The dependency types, in the order @npmcli/package-json writes them.
var depTypes = []string{"dependencies", "optionalDependencies", "devDependencies", "peerDependencies"}

// depMaps are package.json's dependency objects as Arborist edits them.
type depMaps map[string]*jsonObject

func (p *packageJSON) depMaps() depMaps {
	d := depMaps{}
	for _, t := range depTypes {
		if o, ok := p.content.vals[t].(*jsonObject); ok {
			c := newJSONObject()
			for _, k := range o.ordered() {
				c.set(k, o.vals[k])
			}
			d[t] = c
		}
	}
	return d
}

func (d depMaps) has(depType, name string) bool {
	o := d[depType]
	if o == nil {
		return false
	}
	_, ok := o.vals[name]
	return ok
}

// deleteSubKey is add-rm-pkg-deps.js's: an emptied type goes.
func (d depMaps) deleteSubKey(depType, name string) {
	if o := d[depType]; o != nil {
		o.del(name)
		if len(o.keys) == 0 {
			delete(d, depType)
		}
	}
}

var saveTypeDep = map[string]string{
	"dev":      "devDependencies",
	"optional": "optionalDependencies",
	"prod":     "dependencies",
}

// add is add-rm-pkg-deps.js's add for the prod, dev and optional types:
// the dependency moves to the type asked for (or the one it is in, else
// dependencies) with the spec given, but * keeps a spec already there.
func (d depMaps) add(name, rawSpec, saveType string) {
	if saveType == "" {
		saveType = "prod"
		for _, t := range []string{"dev", "optional", "prod"} {
			if d.has(saveTypeDep[t], name) {
				saveType = t
				break
			}
		}
	}
	switch saveType {
	case "prod":
		d.deleteSubKey("devDependencies", name)
		d.deleteSubKey("peerDependencies", name)
	case "dev":
		d.deleteSubKey("dependencies", name)
	case "optional":
		d.deleteSubKey("peerDependencies", name)
	}
	depType := saveTypeDep[saveType]
	if d[depType] == nil {
		d[depType] = newJSONObject()
	}
	if rawSpec != "*" || !d.has(depType, name) {
		d[depType].set(name, rawSpec)
	}
	if saveType == "optional" {
		if d["dependencies"] == nil {
			d["dependencies"] = newJSONObject()
		}
		d["dependencies"].set(name, d["optionalDependencies"].vals[name])
	}
}

// rm is add-rm-pkg-deps.js's rm.
func (d depMaps) rm(name string) {
	for _, t := range depTypes {
		d.deleteSubKey(t, name)
	}
}

// strings returns a dependency type's entries; a value that is not a
// string is an error, as npm cannot install it either.
func (d depMaps) strings(depType string) (map[string]string, error) {
	o := d[depType]
	if o == nil {
		return nil, nil
	}
	m := make(map[string]string, len(o.keys))
	for _, k := range o.keys {
		s, ok := o.vals[k].(string)
		if !ok {
			return nil, fmt.Errorf("package.json: %s.%s is not a string", depType, k)
		}
		m[k] = s
	}
	return m, nil
}

// update is @npmcli/package-json's updateDependencies: each dependency
// type sorted, an empty one removed, a new one added at the end, and the
// optional dependencies left out of dependencies; a dependency the file
// had in both peerDependencies and dependencies stays in both.
func (p *packageJSON) update(d depMaps) {
	orig := p.depMaps()
	sorted := map[string]*jsonObject{}
	for _, t := range depTypes {
		o := d[t]
		if o == nil {
			continue
		}
		keys := append([]string(nil), o.keys...)
		sort.SliceStable(keys, func(i, j int) bool { return localeCompare(keys[i], keys[j]) < 0 })
		s := newJSONObject()
		for _, k := range keys {
			s.set(k, o.vals[k])
		}
		sorted[t] = s
	}
	if deps, opt := sorted["dependencies"], sorted["optionalDependencies"]; deps != nil && opt != nil {
		for _, k := range opt.keys {
			deps.del(k)
		}
	}
	for _, t := range depTypes {
		if s := sorted[t]; s != nil && len(s.keys) > 0 {
			p.content.set(t, s)
		} else {
			p.content.del(t)
		}
	}
	origProd, origPeer := orig["dependencies"], orig["peerDependencies"]
	if newPeer, ok := p.content.vals["peerDependencies"].(*jsonObject); ok && origProd != nil && origPeer != nil {
		for _, k := range origPeer.ordered() {
			_, inProd := origProd.vals[k]
			v, inPeer := newPeer.vals[k]
			if inProd && inPeer {
				deps, ok := p.content.vals["dependencies"].(*jsonObject)
				if !ok {
					deps = newJSONObject()
					p.content.set("dependencies", deps)
				}
				deps.set(k, v)
			}
		}
	}
}
