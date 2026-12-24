//go:build !windows

package e2e

import (
	"os"
	"os/exec"
)

// passPipes hands the browser its DevTools pipes, which it expects as file
// descriptors 3 and 4.
func passPipes(cmd *exec.Cmd, in, out *os.File) {
	cmd.ExtraFiles = []*os.File{in, out}
}
