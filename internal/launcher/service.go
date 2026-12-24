package launcher

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

var ErrNotListed = errors.New("launcher not listed")

type Options struct {
	Env      Env
	StateDir string
	Editor   string
	Extra    []Entry // validated tools: Commands[0] is the configured executable
	Pins     map[string]string
}

type Row struct {
	ID, Name string
	Kind     Kind
	Key      string
}

type selection struct {
	entry Entry
	found Found
}

type Service struct {
	opts   Options
	mu     sync.Mutex
	listed map[string]selection
}

func NewService(opts Options) *Service {
	return &Service{opts: opts}
}

// Load rereads state on each open. Non-nil rows remain usable on a save error.
func (s *Service) Load() ([]Row, error) { return s.menu(false) }

// Rescan refreshes detection without discarding previously assigned letters.
func (s *Service) Rescan() ([]Row, error) { return s.menu(true) }

func (s *Service) menu(force bool) ([]Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	store := Store{Dir: s.opts.StateDir}
	env := s.opts.Env
	state, ok := store.Load(env.GOOS)
	catalog := Catalog()
	if force || !ok {
		state.Launchers = Detect(env, catalog, nil)
		state.Version = stateVersion
		state.GOOS = env.GOOS
		state.ScannedAt = time.Now().UTC()
	}
	entries, listed := s.opts.reconcile(catalog, state.Launchers)
	assigned, err := Assign(AssignInput{Launchers: entries, Pins: s.opts.Pins, Previous: state.Keys})
	if err != nil {
		return nil, err
	}
	rows := make([]Row, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, Row{e.ID, e.Name, e.Kind, assigned.Keys[e.ID]})
	}
	s.listed = listed
	if force || !ok || !maps.Equal(assigned.Keys, state.Keys) {
		state.Keys = assigned.Keys
		return rows, store.Save(state)
	}
	return rows, nil
}

// Rebuild from current definitions; never persist configured commands as
// detections, even when they temporarily replace an installed application.
func (o Options) reconcile(catalog []Entry, detected []Found) ([]Entry, map[string]selection) {
	defs := make(map[string]Entry)
	for _, e := range catalog {
		defs[e.ID] = e
	}
	found := slices.Clone(detected)
	first := ""
	if o.Editor != "" {
		editor := editorEntry(o.Editor, catalog)
		first = editor.ID
		defs[first] = editor
		i := slices.IndexFunc(found, func(f Found) bool { return f.ID == first })
		if i < 0 || filepath.Base(o.Editor) != o.Editor {
			found = withCommand(found, first, o.Editor)
		}
	}
	for _, e := range o.Extra {
		if defs[e.ID].Kind == KindRex {
			// The override supplies the executable, not the session protocol.
			e.Kind = KindRex
		}
		defs[e.ID] = e
		found = withCommand(found, e.ID, e.Commands[0])
	}
	listed := make(map[string]selection)
	var entries []Entry
	for _, f := range found {
		e, ok := defs[f.ID]
		if !ok {
			continue
		}
		listed[e.ID] = selection{e, f}
		if e.ID == first {
			entries = slices.Insert(entries, 0, e)
		} else {
			entries = append(entries, e)
		}
	}
	return entries, listed
}

func editorEntry(command string, catalog []Entry) Entry {
	name := filepath.Base(command)
	base := strings.TrimSuffix(strings.ToLower(name), ".exe")
	for _, e := range catalog {
		if slices.Contains(e.Commands, base) {
			return e
		}
	}
	return Entry{ID: "editor", Name: name, Kind: KindIDE, Commands: []string{command}, Open: func(t Target, f Found) Proc {
		return Proc{Name: f.Path, Args: []string{t.Dir}, Dir: t.Dir, Mode: Foreground}
	}}
}

// Proc resolves an id from the most recent menu. For Rex the session flow
// supplies the arguments separately for each CLI call.
func (s *Service) Proc(id string, target Target) (Proc, error) {
	s.mu.Lock()
	item, ok := s.listed[id]
	s.mu.Unlock()
	if !ok {
		return Proc{}, fmt.Errorf("%w: %s", ErrNotListed, id)
	}
	if item.entry.Kind == KindRex {
		return Proc{Name: item.found.Path}, nil
	}
	return BuildProc(s.opts.Env.GOOS, item.entry, item.found, target), nil
}
