package prompts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCatalogStrictValidation(t *testing.T) {
	if _, err := Load(""); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"agent_system: hi\n", "agent_system: hi\nunknown: bad\n", string(defaults) + "\n---\n{}\n"} {
		p := filepath.Join(t.TempDir(), "prompts.yaml")
		os.WriteFile(p, []byte(body), 0600)
		if _, err := Load(p); err == nil {
			t.Fatal("invalid catalog accepted")
		}
	}
}
