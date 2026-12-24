package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/D1ssolve/wtui/internal/fsutil"
)

const stateVersion = 1

type State struct {
	Version   int               `json:"version"`
	GOOS      string            `json:"goos"`
	ScannedAt time.Time         `json:"scanned_at"`
	Launchers []Found           `json:"launchers"`
	Keys      map[string]string `json:"keys"`
}

type Store struct{ Dir string }

func (s Store) path() string { return filepath.Join(s.Dir, "launchers.json") }

// Load treats unreadable or incompatible state as a cache miss.
func (s Store) Load(goos string) (State, bool) {
	data, err := os.ReadFile(s.path())
	var state State
	if err != nil || json.Unmarshal(data, &state) != nil || state.Version != stateVersion || state.GOOS != goos ||
		state.ScannedAt.IsZero() || state.Launchers == nil || state.Keys == nil {
		return State{}, false
	}
	seen := make(map[string]bool)
	for _, f := range state.Launchers {
		if f.ID == "" || seen[f.ID] || f.Path == "" || !(f.Via == "path" || f.Via == "app" && goos == "darwin") {
			return State{}, false
		}
		seen[f.ID] = true
	}
	return state, true
}

func (s Store) Save(state State) error {
	data, err := json.Marshal(state)
	if err == nil {
		err = os.MkdirAll(s.Dir, 0700)
	}
	if err == nil {
		err = fsutil.WriteFileAtomic(s.path(), data, 0600)
	}
	if err != nil {
		return &os.PathError{Op: "save", Path: s.path(), Err: err}
	}
	return nil
}
