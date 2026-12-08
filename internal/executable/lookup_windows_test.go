package executable

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsLookupFindsGenericShimsWithoutChangingPath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "local"))
	t.Setenv("USERPROFILE", filepath.Join(root, "profile"))
	t.Setenv("APPDATA", filepath.Join(root, "roaming"))
	t.Setenv("PATH", root)
	t.Setenv("PATHEXT", ".EXE;.CMD")
	for _, dir := range []string{
		filepath.Join(root, "local", "Microsoft", "WinGet", "Links"),
		filepath.Join(root, "profile", ".local", "bin"),
		filepath.Join(root, "roaming", "npm"),
	} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "taushell-lookup-fixture.cmd")
			if err := os.WriteFile(path, []byte("@exit /b 0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := LookPath("taushell-lookup-fixture")
			if err != nil || got != path {
				t.Fatalf("lookup = %q, %v; want %q", got, err, path)
			}
			if os.Getenv("PATH") != root {
				t.Fatal("lookup changed PATH")
			}
			preferred := filepath.Join(root, "taushell-lookup-fixture.cmd")
			if err := os.WriteFile(preferred, []byte("@exit /b 0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := LookPath("taushell-lookup-fixture"); err != nil || got != preferred {
				t.Fatalf("PATH precedence = %q, %v; want %q", got, err, preferred)
			}
			if err := os.Remove(preferred); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWindowsLookupDoesNotRunBackupShims(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("APPDATA", root)
	t.Setenv("PATH", root)
	t.Setenv("PATHEXT", ".EXE;.CMD")
	dir := filepath.Join(root, "npm")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".taushell-backup-fixture.cmd-backup"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LookPath("taushell-backup-fixture"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing executable error = %v", err)
	}
}
