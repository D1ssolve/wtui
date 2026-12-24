package launcher

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestAssign_StableLetters(t *testing.T) {
	type keys = map[string]string
	cursor := Entry{ID: "cursor", Name: "Cursor"}
	claude := Entry{ID: "claude", Name: "Claude"}
	code := Entry{ID: "code", Name: "Code"}
	trio := []Entry{cursor, claude, code}
	var many []Entry
	full := keys{}
	for _, k := range "1234567890abcdefghijklmnopqrstuvwxyz" {
		many = append(many, Entry{ID: string(k), Name: string(k)})
		full[string(k)] = string(k)
	}
	many = append(many, code)
	for _, tc := range []struct {
		name     string
		in       AssignInput
		want     keys
		overflow []string
	}{
		{"first", AssignInput{Launchers: []Entry{{ID: "zed", Name: "Zed"}}}, keys{"zed": "z"}, nil},
		{"collision", AssignInput{Launchers: trio}, keys{"cursor": "c", "claude": "l", "code": "o"}, nil},
		{"new", AssignInput{Launchers: []Entry{{ID: "opera", Name: "Opera"}, code}, Previous: keys{"code": "o"}}, keys{"opera": "p", "code": "o"}, nil},
		{"removed", AssignInput{Launchers: []Entry{code}, Previous: keys{"cursor": "c", "code": "o"}}, keys{"code": "o"}, nil},
		{"displace", AssignInput{Launchers: trio[:2], Pins: keys{"claude": "c"}, Previous: keys{"cursor": "c"}}, keys{"claude": "c", "cursor": "u"}, nil},
		{"absent", AssignInput{Launchers: []Entry{code}, Pins: keys{"claude": "c"}}, keys{"claude": "c", "code": "o"}, nil},
		{"overflow", AssignInput{Launchers: many}, full, []string{"code"}},
		{"digit", AssignInput{Launchers: []Entry{{ID: "zip", Name: "7-Zip"}}}, keys{"zip": "7"}, nil},
		{"prefix", AssignInput{Launchers: []Entry{{ID: "xyz", Name: "工具"}}}, keys{"xyz": "x"}, nil},
		{"passes", AssignInput{Launchers: []Entry{cursor, code, {ID: "opera", Name: "Opera"}}}, keys{"cursor": "c", "code": "d", "opera": "o"}, nil},
		{"fallback", AssignInput{Launchers: []Entry{{ID: "c", Name: "C"}}, Reserved: []string{"c"}}, keys{"c": "1"}, nil},
		{"stale", AssignInput{Launchers: trio, Previous: keys{"cursor": "x", "claude": "x", "code": "Z"}}, keys{"cursor": "x", "claude": "c", "code": "o"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Assign(tc.in)
			if err != nil || !maps.Equal(got.Keys, tc.want) || !slices.Equal(got.Overflow, tc.overflow) {
				t.Fatalf("got %+v, %v; want %v overflow %v", got, err, tc.want, tc.overflow)
			}
		})
	}
}

func TestAssign_Errors(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   AssignInput
		want error
	}{
		{"duplicateID", AssignInput{Launchers: []Entry{{ID: "a", Name: "A"}, {ID: "a", Name: "B"}}}, ErrDuplicateID},
		{"duplicatePin", AssignInput{Pins: map[string]string{"cursor": "c", "claude": "c"}}, ErrDuplicatePin},
		{"uppercase", AssignInput{Pins: map[string]string{"zed": "Z"}}, ErrInvalidKey},
		{"multi", AssignInput{Pins: map[string]string{"zed": "zz"}}, ErrInvalidKey},
		{"empty", AssignInput{Pins: map[string]string{"zed": ""}}, ErrInvalidKey},
		{"reserved", AssignInput{Pins: map[string]string{"zed": "z"}, Reserved: []string{"z"}}, ErrReservedKey},
		{"menu", AssignInput{Pins: map[string]string{"zed": "ctrl+r"}}, ErrReservedKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Assign(tc.in)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if errors.Is(err, ErrDuplicatePin) {
				for id := range tc.in.Pins {
					if !strings.Contains(err.Error(), id) {
						t.Fatalf("missing id %q: %v", id, err)
					}
				}
			}
		})
	}
}

func TestAssign_Label(t *testing.T) {
	for _, tc := range []struct{ name, key, want string }{
		{"工具", "x", "[x] 工具"}, {"WezTerm", "e", "W[e]zTerm"}, {"Zed", "z", "[Z]ed"}, {"工具", "", "工具"},
	} {
		if got := Label(tc.name, tc.key); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
