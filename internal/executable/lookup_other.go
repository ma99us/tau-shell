//go:build !windows

package executable

func fallbackDirectories() ([]string, error) { return nil, nil }
