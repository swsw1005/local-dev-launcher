package guide

import (
	"os"
	"strings"
	"testing"
)

func TestWriteOfflineGuide(t *testing.T) {
	cache := t.TempDir()
	path, err := write(cache)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"ldr list", "ldr ui", "ldr help --web", "ldr doctor --json"} {
		if !strings.Contains(string(b), text) {
			t.Errorf("guide missing %q", text)
		}
	}
	if _, err := write(cache); err != nil {
		t.Fatalf("rewrite guide: %v", err)
	}
}
