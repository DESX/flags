package app

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultBind listens on this machine only, over IPv4 and, where present, IPv6.
const DefaultBind = "localhost"

// Config is the outcome of combining defaults, the config file and flags.
type Config struct {
	Bind        string
	Port        int
	Data        string
	OpenBrowser bool

	// DataIsDefault is true when nobody chose the data path explicitly.
	DataIsDefault bool
	// File is the config file that was read, or "" if there was none.
	File string
	// SearchedFile is where a config file was looked for when File is "".
	SearchedFile string
	// ShowVersion is set by --version.
	ShowVersion bool
}

// LoadConfig applies, in increasing priority, built-in defaults, the config
// file (--config, else <name>.conf in dir if it exists) and command-line flags.
func LoadConfig(tool Tool, args []string, dir string, usage io.Writer) (Config, error) {
	cfg := Config{Bind: DefaultBind, Port: tool.DefaultPort, OpenBrowser: true}

	fs := flag.NewFlagSet(tool.Name, flag.ContinueOnError)
	fs.SetOutput(usage)
	configPath := fs.String("config", "", "config file to read (default: "+tool.Name+".conf in the current folder, if present)")
	bind := fs.String("bind", cfg.Bind, "address to listen on")
	port := fs.Int("port", cfg.Port, "port to listen on; the next free one is used if it is busy")
	data := fs.String("data", "", "data file (default: "+tool.Name+".json in your user config folder)")
	noOpen := fs.Bool("no-open", false, "do not open the browser")
	fs.BoolVar(&cfg.ShowVersion, "version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected argument %q (try --help)", fs.Arg(0))
	}
	if cfg.ShowVersion {
		return cfg, nil
	}

	path := *configPath
	if path == "" {
		path = filepath.Join(dir, tool.Name+".conf")
		cfg.SearchedFile = path
	} else {
		path = resolvePath(path, dir)
	}
	content, err := os.ReadFile(path)
	switch {
	case err == nil:
		cfg.File, cfg.SearchedFile = path, ""
		if err := applyConfigFile(&cfg, content); err != nil {
			return cfg, fmt.Errorf("config file %s: %w", path, err)
		}
		if cfg.Data != "" {
			cfg.Data = resolvePath(cfg.Data, filepath.Dir(path))
		}
	case *configPath == "" && errors.Is(err, os.ErrNotExist):
		// The file is optional.
	default:
		return cfg, fmt.Errorf("cannot read config file: %w", err)
	}

	var flagErr error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "bind":
			cfg.Bind = *bind
		case "port":
			cfg.Port = *port
		case "data":
			if *data == "" {
				flagErr = errors.New("--data needs a file path")
			}
			cfg.Data = resolvePath(*data, dir)
		case "no-open":
			cfg.OpenBrowser = !*noOpen
		}
	})
	if flagErr != nil {
		return cfg, flagErr
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return cfg, fmt.Errorf("port %d is not between 1 and 65535", cfg.Port)
	}
	if cfg.Bind == "" {
		return cfg, errors.New("the bind address is empty")
	}
	if cfg.Data == "" {
		cfg.DataIsDefault = true
		if base, err := os.UserConfigDir(); err == nil {
			cfg.Data = filepath.Join(base, tool.Name, tool.Name+".json")
		} else {
			// No home folder, for example in a bare service environment.
			cfg.Data = filepath.Join(dir, tool.Name+".json")
		}
	}
	return cfg, nil
}

// applyConfigFile reads "key = value" lines. Blank lines and lines starting
// with # are ignored. Values are taken literally, so Windows paths need no
// escaping; one pair of surrounding double quotes is removed.
func applyConfigFile(cfg *Config, content []byte) error {
	content = bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for n := 1; scanner.Scan(); n++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("line %d: expected \"key = value\"", n)
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = value[1 : len(value)-1]
		}
		if value == "" {
			return fmt.Errorf("line %d: %s has no value", n, key)
		}
		switch key {
		case "bind":
			cfg.Bind = value
		case "port":
			port, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("line %d: port must be a number", n)
			}
			cfg.Port = port
		case "data":
			cfg.Data = value
		case "open_browser":
			switch strings.ToLower(value) {
			case "true", "yes", "on":
				cfg.OpenBrowser = true
			case "false", "no", "off":
				cfg.OpenBrowser = false
			default:
				return fmt.Errorf("line %d: open_browser must be true or false", n)
			}
		default:
			return fmt.Errorf("line %d: unknown setting %q (known: bind, port, data, open_browser)", n, key)
		}
	}
	return scanner.Err()
}

// resolvePath expands a leading ~/ and makes path absolute relative to dir.
func resolvePath(path, dir string) string {
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path)
}
