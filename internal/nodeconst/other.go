//go:build !darwin && !linux && !windows

package nodeconst

// tables are nil on the systems scripts/nodeconstants has no headers for.
var tables *Tables
