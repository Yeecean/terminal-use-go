package attach

import (
	"os"
	"testing"
)

func setupAttachRuntime(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "tu-attach-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove test runtime: %v", err)
		}
	})
	t.Setenv("XDG_RUNTIME_DIR", root)
	return root
}
