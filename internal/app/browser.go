package app

import (
	"os/exec"
	"runtime"
)

// openBrowser asks the desktop to show url in the default browser.
func openBrowser(url string) error {
	name, args := browserCommand(runtime.GOOS, url)
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap the child; its exit status says nothing useful
	return nil
}

func browserCommand(goos, url string) (string, []string) {
	switch goos {
	case "windows":
		// Unlike "cmd /c start", this neither flashes a second console nor
		// treats characters in the URL specially.
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}
	case "darwin":
		return "open", []string{url}
	default:
		return "xdg-open", []string{url}
	}
}
