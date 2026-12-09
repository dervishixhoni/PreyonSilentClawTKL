package state

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestUpdateIsAtomicAndPrivate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var wg sync.WaitGroup
	for i := 1; i <= 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := Update(func(s *State) { s.Screen.MaxFrames++ }); err != nil {
				t.Error(err)
			}
			if _, err := Load(); err != nil {
				t.Error("load during updates:", err)
			}
		}()
	}
	wg.Wait()
	s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Screen.MaxFrames != 20 {
		t.Fatalf("MaxFrames = %d after 20 updates, want 20", s.Screen.MaxFrames)
	}
	p, _ := path()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("state file mode %o, want 600", perm)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".state-*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}
