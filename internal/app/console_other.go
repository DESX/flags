//go:build !windows

package app

func holdConsole() {}

const stopHint = "Press Ctrl+C to stop."
