package launcher

import "testing"

func TestCatalog_DetectableUniqueEntries(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range Catalog() {
		t.Run(e.ID, func(t *testing.T) {
			if e.ID == "" || seen[e.ID] || e.Name == "" || len(e.Commands)+len(e.MacApps) == 0 {
				t.Fatalf("entry %+v, duplicate=%t", e, seen[e.ID])
			}
			seen[e.ID] = true
			if (e.Kind == KindRex) != (e.ID == "rex") {
				t.Fatalf("kind %q", e.Kind)
			}
		})
	}
	if len(seen) != 23 {
		t.Fatalf("got %d ids", len(seen))
	}
}
