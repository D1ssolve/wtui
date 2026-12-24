package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestStore_RoundTripAndCacheMiss(t *testing.T) {
	valid := State{Version: 1, GOOS: "linux", ScannedAt: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		Launchers: []Found{{"zed", "/bin/zed", "path"}}, Keys: map[string]string{"zed": "z"}}
	for _, tc := range []struct {
		name   string
		change func(*State)
		want   bool
	}{
		{"roundTrip", nil, true},
		{"otherOS", func(s *State) { s.GOOS = "windows" }, false},
		{"otherVersion", func(s *State) { s.Version++ }, false},
		{"missingResults", func(s *State) { s.Launchers = nil }, false},
		{"emptyPath", func(s *State) { s.Launchers = []Found{{"zed", "", "path"}} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := Store{Dir: filepath.Join(t.TempDir(), "wtui")}
			in := valid
			if tc.change != nil {
				tc.change(&in)
			}
			if err := store.Save(in); err != nil {
				t.Fatal(err)
			}
			got, ok := store.Load("linux")
			if ok != tc.want || ok && !reflect.DeepEqual(got, valid) {
				t.Fatalf("got %+v, %t", got, ok)
			}
			if tc.want {
				data, err := os.ReadFile(filepath.Join(store.Dir, "launchers.json"))
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				if len(fields) != 5 || string(fields["scanned_at"]) != `"2026-12-24T10:00:00Z"` || string(fields["goos"]) != `"linux"` || string(fields["version"]) != "1" || fields["launchers"] == nil || fields["keys"] == nil {
					t.Fatalf("%s", data)
				}
			}
		})
	}
}
