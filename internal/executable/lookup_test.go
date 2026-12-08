package executable

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLookupPreservesPathAndExplicitFailures(t *testing.T) {
	missing := &exec.Error{Name: "agent", Err: exec.ErrNotFound}
	for _, tt := range []struct {
		name string
		path string
		err  error
	}{
		{"agent", "preferred", nil},
		{"agent", "", exec.ErrDot},
		{filepath.Join(t.TempDir(), "agent"), "", missing},
	} {
		got, err := lookPath(tt.name, func(string) (string, error) {
			return tt.path, tt.err
		}, func() ([]string, error) {
			t.Fatal("fallback must not run")
			return nil, nil
		})
		if got != tt.path || !errors.Is(err, tt.err) {
			t.Fatalf("lookup %q = %q, %v; want %q, %v", tt.name, got, err, tt.path, tt.err)
		}
	}
}

func TestLookupFallbackUsesOnlyAbsoluteDirectories(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "agent")
	calls := 0
	got, err := lookPath("agent", func(name string) (string, error) {
		calls++
		if name == want {
			return name, nil
		}
		if name != "agent" {
			t.Fatalf("unexpected lookup %q", name)
		}
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}, func() ([]string, error) {
		return []string{"", ".", "relative", dir}, nil
	})
	if err != nil || got != want || calls != 2 {
		t.Fatalf("lookup = %q, %v (%d calls)", got, err, calls)
	}
}

func TestLookupRetainsDirectoryReadErrors(t *testing.T) {
	readErr := errors.New("registry unavailable")
	_, err := lookPath("agent", func(name string) (string, error) {
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}, func() ([]string, error) {
		return nil, readErr
	})
	if !errors.Is(err, exec.ErrNotFound) || !errors.Is(err, readErr) {
		t.Fatalf("lost lookup error: %v", err)
	}

}

func TestLookupRetainsCandidateAccessErrors(t *testing.T) {
	dir := t.TempDir()
	_, err := lookPath("agent", func(name string) (string, error) {
		if name == "agent" {
			return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
		}
		return "", &os.PathError{Op: "stat", Path: name, Err: os.ErrPermission}
	}, func() ([]string, error) {
		return []string{dir}, nil
	})
	if !errors.Is(err, os.ErrPermission) || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("lost candidate access error: %v", err)
	}
}
