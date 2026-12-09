package ramune

import (
	"os"
	"os/exec"
	"time"
)

// A process of the test binary whose RAMUNE_TEST_CHILD_HELPER variable names
// a mode is a small child for the child_process tests, so they need no
// platform shell utilities. The sleep parent leaves its own child asleep
// when it dies, as the shell of the command these tests replace did.
func init() {
	switch os.Getenv("RAMUNE_TEST_CHILD_HELPER") {
	case "":
		return
	case "print-binary":
		_, _ = os.Stdout.Write([]byte{'a', 0xff, 'b'})
		os.Exit(0)
	case "echo-hello":
		_, _ = os.Stdout.WriteString("hello\n")
		os.Exit(0)
	case "sleep-parent":
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), "RAMUNE_TEST_CHILD_HELPER=sleep-child")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		_ = cmd.Start()
		time.Sleep(5 * time.Second)
		os.Exit(0)
	case "sleep-child":
		time.Sleep(5 * time.Second)
		os.Exit(0)
	default:
		os.Exit(2)
	}
}
