package panels

import (
	"strings"
	"testing"
)

func TestOutputPanel_TextOfKeepsOnlyTheOperationsOwnLines(t *testing.T) {
	p := NewOutputPanel(80, 10)
	p.AppendLine("before")
	mark := p.Len()
	p.SetTag(1)
	p.AppendLine("first op")
	p.SetTag(2)
	p.AppendLine("other op")
	p.SetTag(0)
	p.AppendLine("unattributed")
	if p.Len() != 4 {
		t.Fatalf("Len = %d, want 4", p.Len())
	}
	got := p.TextOf(1, mark, 40)
	if strings.Contains(got, "before") || strings.Contains(got, "other op") || !strings.Contains(got, "first op") || !strings.Contains(got, "unattributed") {
		t.Fatalf("TextOf(1) = %q, want its own and unattributed lines after the mark", got)
	}
	if got := p.TextOf(2, p.Len(), 40); got != "" {
		t.Fatalf("TextOf(Len) = %q, want empty", got)
	}
}

func TestOutputPanel_RetagMovesLinesToTheOperation(t *testing.T) {
	p := NewOutputPanel(80, 10)
	p.SetTag(5)
	p.AppendLine("unrelated")
	mark := p.Len()
	p.AppendLine("Pushing task B...")
	p.Retag(mark, 7)
	if got := p.TextOf(7, 0, 40); strings.Contains(got, "unrelated") || !strings.Contains(got, "Pushing task B") {
		t.Fatalf("TextOf(7) = %q, want only the retagged line", got)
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

func TestOutputPanel_TextOfCountsPhysicalLines(t *testing.T) {
	p := NewOutputPanel(80, 10)
	p.AppendLine("before")
	mark := p.Len()
	p.AppendLine(strings.Repeat("x\n", 45) + "end")
	p.AppendLine("Push task A failed: new")
	got := p.TextOf(0, mark, 40)
	if n := strings.Count(got, "\n") + 1; n != 40 || !strings.HasSuffix(got, "Push task A failed: new") {
		t.Fatalf("TextOf = %d physical lines, want the last 40", n)
	}
}

func TestOutputPanel_TextOfSkipsEntriesNoLongerRetained(t *testing.T) {
	p := NewOutputPanel(80, 10)
	p.AppendLine("first")
	mark := p.Len()
	p.AppendLine("second")
	p.AppendLine("third")
	p.lines, p.tags = p.lines[2:], p.tags[2:]
	if p.Len() != 3 {
		t.Fatalf("Len = %d after trimming, want 3", p.Len())
	}
	if got := p.TextOf(0, mark, 40); strings.Contains(got, "second") || !strings.Contains(got, "third") {
		t.Fatalf("TextOf = %q, want only the retained entry after the mark", got)
	}
}
