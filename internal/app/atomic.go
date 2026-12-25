package app

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// tempFile is the part of *os.File that WriteFileAtomic uses.
type tempFile interface {
	io.Writer
	Sync() error
	Close() error
	Name() string
	Chmod(os.FileMode) error
}

// createTemp is a variable so that tests can make a write, sync or close
// fail, as on a full disk.
var createTemp = func(dir, pattern string) (tempFile, error) { return os.CreateTemp(dir, pattern) }

// WriteFileAtomic replaces path so that a crash or power cut leaves either the
// old or the new content, never a mixture.
func WriteFileAtomic(path string, content []byte) error {
	// Write through a symlink instead of replacing it with a regular file.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := createTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if info, err := os.Stat(path); err == nil {
		tmp.Chmod(info.Mode().Perm()) // best effort; unsupported on Windows
	}
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	err = os.Rename(tmp.Name(), path)
	// On Windows a virus scanner or indexer can hold the target for a moment.
	for i := 0; err != nil && runtime.GOOS == "windows" && i < 10; i++ {
		time.Sleep(50 * time.Millisecond)
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync() // make the rename durable where directories can be synced
		d.Close()
	}
	return nil
}
