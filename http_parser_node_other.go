//go:build !darwin && !linux

package ramune

// The http_parser binding drives Node's http over Node's net, which runs
// where the Unix stream translation does (nodeNetPorted).
func (r *Runtime) installNodeHTTPParserLocked() error { return nil }
