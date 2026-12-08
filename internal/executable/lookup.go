// Package executable resolves installed commands without modifying the process
// environment or invoking a shell.
package executable

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// LookPath preserves PATH precedence, then checks additional installation
// directories on Windows. Explicit paths and unsafe current-directory matches
// are never replaced with a different installation.
func LookPath(name string) (string, error) {
	return lookPath(name, exec.LookPath, fallbackDirectories)
}

func lookPath(name string, lookup func(string) (string, error), directories func() ([]string, error)) (string, error) {
	path, err := lookup(name)
	if err == nil {
		return path, nil
	}
	if !errors.Is(err, exec.ErrNotFound) || name == "" || filepath.Base(name) != name || filepath.VolumeName(name) != "" {
		return "", err
	}
	dirs, directoryErr := directories()
	var failures []error
	if directoryErr != nil {
		failures = append(failures, fmt.Errorf("read executable search directories: %w", directoryErr))
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		path, lookupErr := lookup(filepath.Join(dir, name))
		if lookupErr == nil {
			return path, nil
		}
		if !errors.Is(lookupErr, exec.ErrNotFound) && !errors.Is(lookupErr, os.ErrNotExist) {
			failures = append(failures, lookupErr)
		}
	}
	if len(failures) > 0 {
		return "", errors.Join(append([]error{err}, failures...)...)
	}
	return "", err
}
