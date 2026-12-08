package executable

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func fallbackDirectories() ([]string, error) {
	var dirs []string
	var failures []error
	for _, location := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
		{registry.CURRENT_USER, `Environment`},
	} {
		key, err := registry.OpenKey(location.root, location.path, registry.QUERY_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("open %s: %w", location.path, err))
			continue
		}
		value, kind, err := key.GetStringValue("Path")
		key.Close()
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("read %s Path: %w", location.path, err))
			continue
		}
		if kind == registry.EXPAND_SZ {
			value, err = registry.ExpandString(value)
			if err != nil {
				failures = append(failures, fmt.Errorf("expand %s Path: %w", location.path, err))
				continue
			}
		}
		dirs = append(dirs, filepath.SplitList(value)...)
	}
	for _, location := range []struct {
		root string
		path []string
	}{
		{os.Getenv("LOCALAPPDATA"), []string{"Microsoft", "WinGet", "Links"}},
		{os.Getenv("USERPROFILE"), []string{".local", "bin"}},
		{os.Getenv("APPDATA"), []string{"npm"}},
	} {
		if filepath.IsAbs(location.root) {
			dirs = append(dirs, filepath.Join(append([]string{location.root}, location.path...)...))
		}
	}
	seen := map[string]bool{}
	var result []string
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		key := strings.ToLower(dir)
		if !seen[key] {
			seen[key] = true
			result = append(result, dir)
		}
	}
	return result, errors.Join(failures...)
}
