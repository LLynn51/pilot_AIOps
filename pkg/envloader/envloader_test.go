package envloader

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReadsCurrentEnvAndPreservesExistingValue(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("PILOT_ENV_TEST=from-file\nPILOT_ENV_KEEP=from-file\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Setenv("PILOT_ENV_TEST", "")
	if err := os.Unsetenv("PILOT_ENV_TEST"); err != nil {
		t.Fatalf("unset test environment: %v", err)
	}
	t.Setenv("PILOT_ENV_KEEP", "from-process")
	t.Chdir(root)

	if err := Load(); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := os.Getenv("PILOT_ENV_TEST"); got != "from-file" {
		t.Fatalf("loaded value = %q", got)
	}
	if got := os.Getenv("PILOT_ENV_KEEP"); got != "from-process" {
		t.Fatalf("existing value = %q", got)
	}
}

func TestLoadDoesNotSearchParentDirectory(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatalf("create nested directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("PILOT_PARENT_ENV=unexpected\n"), 0o600); err != nil {
		t.Fatalf("write parent .env: %v", err)
	}
	if err := os.Unsetenv("PILOT_PARENT_ENV"); err != nil {
		t.Fatalf("unset test environment: %v", err)
	}
	t.Cleanup(func() { _ = os.Unsetenv("PILOT_PARENT_ENV") })
	t.Chdir(nested)

	if err := Load(); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := os.Getenv("PILOT_PARENT_ENV"); got != "" {
		t.Fatalf("inherited parent value = %q", got)
	}
}
