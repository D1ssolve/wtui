package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/D1ssolve/wtui/internal/git"
)

type unreadableDeliveryHead struct{ git.Client }

func (g unreadableDeliveryHead) ResolveRef(ctx context.Context, repo, ref string) (string, error) {
	if ref == "refs/heads/"+chainBranch {
		return "", os.ErrPermission
	}
	return g.Client.ResolveRef(ctx, repo, ref)
}

func TestTrackerReceiptReadFailure(t *testing.T) {
	for _, name := range []string{"head", "metadata"} {
		t.Run(name, func(t *testing.T) {
			f := newChain(t, true)
			if err := f.m.ClearServiceFlowOverride(t.Context(), chainID, "api"); err != nil {
				t.Fatal(err)
			}
			target := f.m.reviewTarget("api", chainBranch)
			f.git("push", "origin", "HEAD:refs/heads/"+target)
			f.add(1, chainBranch, target, f.head, "merged", f.head)
			if r := f.merge(); r.TrackerWarning != "" || len(f.tracker.calls) != 1 {
				t.Fatal(r, f.tracker.calls)
			}
			dir := f.m.taskDir(chainID)
			meta, err := readTaskMetadata(dir)
			if err != nil || meta.TrackerDelivery != "api@"+f.head {
				t.Fatal(meta, err)
			}
			var warning string
			if name == "head" {
				f.m.git = unreadableDeliveryHead{f.g}
				r := f.merge()
				f.m.git = f.g
				if !slices.Equal(r.Merged, []string{"api"}) || len(r.Errs) != 0 {
					t.Fatal(r)
				}
				warning = r.TrackerWarning
			} else {
				// Simulate corruption after the issue was read, before deduplication.
				path := filepath.Join(dir, taskMetadataFileName)
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := readTaskMetadata(dir); !errors.Is(err, ErrTaskMetadataCorrupt) {
					t.Fatal(err)
				}
				warning = f.m.syncTrackerDelivery(t.Context(), chainID, meta.Issue, []string{"api@" + f.head}, nil)
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if warning == "" || len(f.tracker.calls) != 1 {
				t.Fatalf("warning=%q calls=%q", warning, f.tracker.calls)
			}
			if r := f.merge(); r.TrackerWarning != "" || len(f.tracker.calls) != 1 || !slices.Equal(r.Merged, []string{"api"}) {
				t.Fatal(r, f.tracker.calls)
			}
		})
	}
}

func TestTrackerDeliveryAcrossCloseAndMerge(t *testing.T) {
	for _, name := range []string{"mergeFirst", "closeFirst", "retryClose"} {
		t.Run(name, func(t *testing.T) {
			f := newChain(t, true)
			var want []string
			if name == "mergeFirst" {
				for range 2 {
					if r := f.close(); !r.Waiting || len(f.tracker.calls) != 1 {
						t.Fatal(r, f.tracker.calls)
					}
				}
				want = slices.Clone(f.tracker.calls)
				if r := f.merge(); !slices.Equal(r.Merged, []string{"api"}) {
					t.Fatal(r)
				}
			} else {
				f.git("push", "origin", "HEAD:refs/heads/"+chainTarget)
			}
			const delivered = "transition " + chainID + " Delivered"
			if name == "retryClose" {
				f.tracker.err = os.ErrPermission
				r := f.close()
				meta, err := readTaskMetadata(f.m.taskDir(chainID))
				if err != nil || !r.Success || meta.TrackerDelivery != "" || !slices.ContainsFunc(r.Steps, func(s CloseTaskStep) bool {
					return s.Name == "tracker" && s.Status == StepStatusSkipped && s.Message != ""
				}) {
					t.Fatal(r, meta, err)
				}
				f.tracker.err = nil
				want = append(want, delivered)
			}
			want = append(want, delivered)
			if r := f.close(); !r.Success || !slices.Equal(f.tracker.calls, want) {
				t.Fatalf("success=%t calls=%q", r.Success, f.tracker.calls)
			}
			if meta, err := readTaskMetadata(f.m.taskDir(chainID)); err != nil || meta.TrackerDelivery != "api@"+f.head {
				t.Fatalf("receipt=%q err=%v", meta.TrackerDelivery, err)
			}
			if r := f.merge(); r.TrackerWarning != "" || !slices.Equal(r.Merged, []string{"api"}) || !slices.Equal(f.tracker.calls, want) {
				t.Fatal(r, f.tracker.calls)
			}
		})
	}
}
