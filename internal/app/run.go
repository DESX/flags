// Package app is the part of the program that has nothing to do with flags on
// a globe: configuration, startup, serving an embedded web UI on localhost and
// opening the browser. A tool describes itself with a Tool value and calls Run.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// Tool is everything Run needs to know about a specific program.
type Tool struct {
	Name        string // used for the default data and config file names
	Version     string
	DefaultPort int
	Web         fs.FS  // must contain index.html
	Notices     []byte // licence texts, shown at /licenses

	// Open loads the data file and returns the handler for /api/. If
	// mayReplace is false the user chose the path, so an unreadable file must
	// be an error; otherwise Open may set it aside and start afresh, saying so
	// in notice.
	Open func(dataPath string, mayReplace bool) (api http.Handler, notice string, err error)
}

// Run starts the tool, blocks until it is stopped, and returns an exit code.
func Run(tool Tool, args []string) int {
	err := run(tool, args, os.Stdout, os.Stderr)
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	default:
		fmt.Fprintf(os.Stderr, "%s: %v\n", tool.Name, err)
		holdConsole()
		return 1
	}
}

func run(tool Tool, args []string, stdout, stderr io.Writer) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(tool, args, dir, stderr)
	if err != nil {
		return err
	}
	if cfg.ShowVersion {
		fmt.Fprintf(stdout, "%s %s\n", tool.Name, tool.Version)
		return nil
	}

	show := func(label, format string, a ...any) {
		fmt.Fprintf(stdout, "%-9s %s\n", label+":", fmt.Sprintf(format, a...))
	}
	show("Version", "%s %s", tool.Name, tool.Version)
	if cfg.File != "" {
		show("Config", "%s", cfg.File)
	} else {
		show("Config", "none found, using defaults (looked for %s)", cfg.SearchedFile)
	}
	show("Data", "%s", cfg.Data)

	if url := findRunning(cfg.Data); url != "" {
		fmt.Fprintf(stdout, "Already running with this data file.\nOpen %s\n", url)
		launchBrowser(cfg, url, show)
		return nil
	}

	api, notice, err := tool.Open(cfg.Data, cfg.DataIsDefault)
	if err != nil {
		return err
	}
	static, err := staticHandler(tool.Web)
	if err != nil {
		return err
	}
	listeners, port, err := Listen(cfg.Bind, cfg.Port)
	if err != nil {
		return err
	}
	url := browseURL(cfg.Bind, port)
	self := instance{URL: url, ID: newInstanceID()}
	if err := recordInstance(cfg.Data, self); err != nil {
		return fmt.Errorf("cannot write next to the data file: %w", err)
	}
	defer os.Remove(instanceFile(cfg.Data))

	mux := http.NewServeMux()
	mux.Handle("/", static)
	mux.Handle("/api/", api)
	mux.HandleFunc("GET /licenses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(tool.Notices)
	})
	mux.HandleFunc("GET "+instancePath, func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, instance{URL: url, ID: self.ID})
	})
	server := &http.Server{
		Handler:           guard(isLoopback(cfg.Bind), mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	serveErr := make(chan error, len(listeners))
	var addrs []string
	for _, l := range listeners {
		addrs = append(addrs, l.Addr().String())
		go func(l net.Listener) { serveErr <- server.Serve(l) }(l)
	}

	show("Lock", "%s (removed on exit)", instanceFile(cfg.Data))
	show("Address", "%s", strings.Join(addrs, " and "))
	if port != cfg.Port {
		show("Note", "port %d is busy, using %d instead", cfg.Port, port)
	}
	if !isLoopback(cfg.Bind) {
		show("Warning", "other computers can reach this address, and there is no login")
	}
	if notice != "" {
		show("Warning", "%s", notice)
	}
	fmt.Fprintf(stdout, "Open %s\n", url)
	fmt.Fprintln(stdout, stopHint)

	launchBrowser(cfg, url, show)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-serveErr:
		return err
	case <-stop:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	server.Shutdown(ctx)
	return nil
}

func launchBrowser(cfg Config, url string, show func(label, format string, a ...any)) {
	if !cfg.OpenBrowser {
		return
	}
	if err := openBrowser(url); err != nil {
		show("Note", "could not open a browser; open the address above yourself")
	}
}
