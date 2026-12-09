package ramune_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"runtime/pprof"
	"testing"
)

func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 && leakedGoroutines(os.Stderr) {
		code = 1
	}
	os.Exit(code)
}

// leakedGoroutines reports the goroutines that can never run again: Go's
// goroutineleak profile finds those blocked on a channel, mutex or condition
// variable that no runnable goroutine can reach. Once the tests are over, each
// of them is a leak of the code under test, such as a goroutine of a closed
// Runtime still waiting for a message nothing can send.
func leakedGoroutines(w io.Writer) bool {
	p := pprof.Lookup("goroutineleak")
	var profile bytes.Buffer
	// Writing the profile runs the collection that detects the leaks; Count
	// then gives what that collection found.
	if err := p.WriteTo(&profile, 1); err != nil {
		fmt.Fprintln(w, "goroutineleak profile:", err)
		return false
	}
	if p.Count() == 0 {
		return false
	}
	fmt.Fprintf(w, "goroutines leaked by the tests:\n%s", profile.Bytes())
	return true
}
