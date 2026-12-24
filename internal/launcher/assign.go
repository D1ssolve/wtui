package launcher

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const KeyAlphabet = "1234567890abcdefghijklmnopqrstuvwxyz"

var (
	ReservedMenuKeys = []string{"esc", "enter", "up", "down", "ctrl+r"}
	ErrDuplicateID   = errors.New("duplicate launcher id")
	ErrDuplicatePin  = errors.New("duplicate launcher pin")
	ErrInvalidKey    = errors.New("invalid launcher key")
	ErrReservedKey   = errors.New("reserved launcher key")
)

type AssignInput struct {
	Launchers      []Entry
	Pins, Previous map[string]string
	Reserved       []string
}

type AssignResult struct {
	Keys     map[string]string // id to key, including pins for absent launchers
	Overflow []string          // unassigned ids in menu order
}

func validKey(key string) bool {
	return len(key) == 1 && strings.Contains(KeyAlphabet, key)
}

// Assign reserves pins first, then restores only still-listed, usable assignments.
func Assign(in AssignInput) (AssignResult, error) {
	result := AssignResult{Keys: make(map[string]string)}
	used := make(map[string]string)
	reserved := func(key string) bool {
		return slices.Contains(ReservedMenuKeys, key) || slices.Contains(in.Reserved, key)
	}
	claim := func(id, key string) {
		result.Keys[id] = key
		used[key] = id
	}
	for _, id := range slices.Sorted(maps.Keys(in.Pins)) {
		key := in.Pins[id]
		if reserved(key) {
			return AssignResult{}, fmt.Errorf("%w: %s=%q", ErrReservedKey, id, key)
		}
		if !validKey(key) {
			return AssignResult{}, fmt.Errorf("%w: %s=%q", ErrInvalidKey, id, key)
		}
		if other, ok := used[key]; ok {
			return AssignResult{}, fmt.Errorf("%w: %q (%s, %s)", ErrDuplicatePin, key, other, id)
		}
		claim(id, key)
	}

	seen := make(map[string]bool)
	free := func(key string) bool {
		_, taken := used[key]
		return !taken && !reserved(key)
	}
	for _, e := range in.Launchers {
		if seen[e.ID] {
			return AssignResult{}, fmt.Errorf("%w: %s", ErrDuplicateID, e.ID)
		}
		seen[e.ID] = true
		if key := in.Previous[e.ID]; result.Keys[e.ID] == "" && validKey(key) && free(key) {
			claim(e.ID, key)
		}
	}

	// Finish a pass for everyone before taking another launcher's initial.
	for pass := range 4 {
		for _, e := range in.Launchers {
			if result.Keys[e.ID] != "" {
				continue
			}
			source := e.Name
			switch pass {
			case 2:
				source = e.ID
			case 3:
				source = KeyAlphabet
			}
			for _, r := range source {
				key := asciiKey(r)
				if key == "" {
					continue
				}
				if free(key) {
					claim(e.ID, key)
					break
				}
				if pass == 0 {
					break
				}
			}
		}
	}
	for _, e := range in.Launchers {
		if result.Keys[e.ID] == "" {
			result.Overflow = append(result.Overflow, e.ID)
		}
	}
	return result, nil
}

func asciiKey(r rune) string {
	if r >= 'A' && r <= 'Z' {
		r += 'a' - 'A'
	}
	if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
		return string(r)
	}
	return ""
}

// Label preserves the displayed name and marks a fallback key outside it.
func Label(name, key string) string {
	if key == "" {
		return name
	}
	for i, r := range name {
		if asciiKey(r) == key {
			return name[:i] + "[" + string(r) + "]" + name[i+1:]
		}
	}
	return "[" + key + "] " + name
}
