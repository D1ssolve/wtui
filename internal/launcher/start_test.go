package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStartDetached_MissingBinary(t *testing.T) {
	dir := t.TempDir()
	p := Proc{Name: filepath.Join(dir, "missing"), Dir: dir, Mode: Detach}
	if err := StartDetached(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("start %q: %v", p.Name, err)
	}
}
