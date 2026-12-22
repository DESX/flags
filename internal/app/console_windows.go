package app

import (
	"bufio"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// ownsConsole reports whether this process is alone in its console window,
// which is the case after a double-click in Explorer but not in a terminal.
func ownsConsole() bool {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	if proc.Find() != nil {
		return false
	}
	var pids [2]uint32
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n == 1
}

// holdConsole keeps a double-clicked window open so an error can be read.
func holdConsole() {
	if ownsConsole() {
		fmt.Print("\nPress Enter to close this window.")
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
}

const stopHint = "Keep this window open while you use it. Close it to stop."
