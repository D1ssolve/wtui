package panels

import (
	"fmt"
	"strings"
	"testing"
)

func TestOutputPanel_LenAndTextSinceAcrossTrimming(t *testing.T) {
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

	for i := range maxOutputLines {
		p.AppendLine(fmt.Sprintf("bulk %d", i))
	}
	if p.Len() != maxOutputLines+3 {
		t.Fatalf("Len = %d, want %d: trimming must not reduce it", p.Len(), maxOutputLines+3)
	}
	got = p.TextSince(mark, maxOutputLines+3)
	if strings.Contains(got, "second") || strings.Contains(got, "third") || !strings.Contains(got, "bulk 0\n") {
		t.Fatal("TextSince must skip trimmed lines and keep the retained ones")
	}
	if n := strings.Count(p.RecentText(maxOutputLines+3), "\n") + 1; n != maxOutputLines {
		t.Fatalf("retained lines = %d, want %d", n, maxOutputLines)
	}
}
