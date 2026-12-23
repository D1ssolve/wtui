package panels

import (
	"strings"
	"testing"
)

func TestOutputPanel_LenAndTextSince(t *testing.T) {
	p := NewOutputPanel(80, 10)
	p.AppendLine("first")
	mark := p.Len()
	p.AppendLine("second")
	p.AppendLine("third")
	if p.Len() != 3 {
		t.Fatalf("Len = %d, want 3", p.Len())
	}
	got := p.TextSince(mark, 40)
	if strings.Contains(got, "first") || !strings.Contains(got, "second") || !strings.Contains(got, "third") {
		t.Fatalf("TextSince(mark) = %q, want only the lines after the mark", got)
	}
	if got := p.TextSince(mark, 1); strings.Contains(got, "second") || !strings.Contains(got, "third") {
		t.Fatalf("TextSince(mark, 1) = %q, want only the last line", got)
	}
	if got := p.TextSince(p.Len(), 40); got != "" {
		t.Fatalf("TextSince(Len) = %q, want empty", got)
	}
}

func TestOutputPanel_RetainsAllLines(t *testing.T) {
	p := NewOutputPanel(80, 10)
	for range 2001 {
		p.AppendLine("line")
	}
	if p.Len() != 2001 || strings.Count(p.RecentText(2001), "\n")+1 != 2001 {
		t.Fatalf("Len = %d; the panel must keep its whole history", p.Len())
	}
}

func TestOutputPanel_TextSinceCountsPhysicalLines(t *testing.T) {
	p := NewOutputPanel(80, 10)
	p.AppendLine("before")
	mark := p.Len()
	p.AppendLine(strings.Repeat("x\n", 45) + "end")
	p.AppendLine("Push task A failed: new")
	got := p.TextSince(mark, 40)
	if n := strings.Count(got, "\n") + 1; n != 40 || !strings.HasSuffix(got, "Push task A failed: new") {
		t.Fatalf("TextSince = %d physical lines ending %q, want the last 40", n, got[max(0, len(got)-30):])
	}
}

func TestOutputPanel_TextSinceSkipsEntriesNoLongerRetained(t *testing.T) {
	p := NewOutputPanel(80, 10)
	p.AppendLine("first")
	mark := p.Len()
	p.AppendLine("second")
	p.AppendLine("third")
	p.lines = p.lines[2:]
	if p.Len() != 3 {
		t.Fatalf("Len = %d after trimming, want 3", p.Len())
	}
	if got := p.TextSince(mark, 40); strings.Contains(got, "second") || !strings.Contains(got, "third") {
		t.Fatalf("TextSince = %q, want only the retained entry after the mark", got)
	}
}
