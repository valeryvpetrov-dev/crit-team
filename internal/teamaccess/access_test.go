package teamaccess

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestKeyWriteFailureCanBeRetried(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires enforced POSIX write permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".team-access")
	if err := os.WriteFile(path, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if key, err := ensureKey(path); key != "" || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("want permission error without a key, got %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	key, err := ensureKey(path)
	if err != nil || key == "" {
		t.Fatalf("retry failed: %v", err)
	}
	if again, err := ensureKey(path); err != nil || again != key {
		t.Fatalf("retry did not preserve the complete key: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode is %o", info.Mode().Perm())
	}
}
