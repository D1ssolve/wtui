package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

type partialDeliveryGit struct {
	git.Client
	webFetched atomic.Bool
	failed     atomic.Bool
}

func (g *partialDeliveryGit) Fetch(ctx context.Context, repo string) error {
	if filepath.Base(repo) == "web" {
		g.webFetched.Store(true)
	}
	return g.Client.Fetch(ctx, repo)
}

func (g *partialDeliveryGit) CommonDir(ctx context.Context, path string) (string, error) {
	if filepath.Base(path) == "web" && g.webFetched.Load() && g.failed.CompareAndSwap(false, true) {
		return "", os.ErrPermission
	}
	return g.Client.CommonDir(ctx, path)
}

func TestTrackerMixedDelivery(t *testing.T) {
	for _, scenario := range []string{"cleanup", "discovery"} {
		t.Run(scenario, func(t *testing.T) {
			f := newReleaseOverrideFixture(t)
			f.writeReleasedManifest()
			f.deliverFollowUp()
			c := f.deliveryForge()
			// Web uses the ordinary readiness lookup; API has no primary MR history.
			c.readiness[rtoBranch] = forge.MRReadiness{Number: 1, SourceBranch: rtoBranch, TargetBranch: "develop", HeadSHA: f.webHead, State: "merged", MergedSHA: f.webHead}
			f.m.tracker = &c.tracker
			f.m.cfg.Tracker = trackerManager(&c.tracker, true).cfg.Tracker
			f.m.cfg.Tracker.Transitions.MRMerged = "Delivered"
			if err := writeTaskIssue(f.taskDir(), &domain.Issue{Provider: domain.IssueJira, Key: rtoTask}); err != nil {
				t.Fatal(err)
			}
			rule := f.m.flow.BranchTypes[gitflow.BranchTypeFeature]
			rule.Close = []gitflow.Step{{Kind: gitflow.StepPipeline}}
			f.m.flow.BranchTypes[gitflow.BranchTypeFeature] = rule
			first := c.merge()
			before, err := readTaskMetadata(f.taskDir())
			if err != nil || before.TrackerDelivery != "api@"+f.apiHead+",web@"+f.webHead || len(c.tracker.calls) != 1 || len(first.Merged) != 2 {
				t.Fatal(first, before, err, c.tracker.calls)
			}
			if scenario == "discovery" {
				scoped, err := f.m.forTask(t.Context(), rtoTask)
				if err != nil {
					t.Fatal(err)
				}
				g := &partialDeliveryGit{Client: scoped.git}
				scoped.git = g
				ready, warning := scoped.reportTaskDelivery(t.Context(), rtoTask, nil, nil)
				if !g.failed.Load() || ready || warning == "" {
					t.Errorf("injected=%t ready=%t warning=%q", g.failed.Load(), ready, warning)
				}
			} else {
				p := f.planCleanup(DefaultReleaseCleanupSelection())
				if _, err := f.m.ExecuteReleaseCleanup(t.Context(), p, nil); err != nil || f.exists(f.worktree("web")) || !f.exists(f.worktree("api")) {
					t.Fatal(p.Preview(), err)
				}
			}
			after, err := readTaskMetadata(f.taskDir())
			if err != nil || after.TrackerDelivery != before.TrackerDelivery || len(c.tracker.calls) != 1 {
				t.Errorf("receipt=%q calls=%v err=%v", after.TrackerDelivery, c.tracker.calls, err)
			}
			if r := c.merge(); r.TrackerWarning != "" || len(r.Merged) == 0 || len(c.tracker.calls) != 1 {
				t.Errorf("merge=%+v calls=%v", r, c.tracker.calls)
			}
			if scenario == "cleanup" {
				if r := c.close(); !r.Success || len(c.tracker.calls) != 1 {
					t.Errorf("close=%+v calls=%v", r, c.tracker.calls)
				}
				f.run(c.dir, "commit", "--allow-empty", "-m", "new delivery")
				f.run(c.dir, "push", "origin", rtoBranch, "HEAD:refs/heads/"+rtoInto, "HEAD:refs/heads/"+rtoThen)
				if r := c.merge(); len(r.Merged) != 1 || len(c.tracker.calls) != 2 {
					t.Fatal(r, c.tracker.calls)
				}
			}
		})
	}
}

func (f *releaseOverrideFixture) deliveryForge() *chainFixture {
	g := &chainGit{Client: f.m.git}
	c := &chainFixture{t: f.t, m: f.m, g: g, dir: f.worktree("api")}
	c.history = make(map[string][]forge.MRInfo)
	c.readiness = make(map[string]forge.MRReadiness)
	c.readinessByNumber = make(map[int]forge.MRReadiness)
	f.m.git = g
	f.m.forgeClients = map[forge.ForgeProvider]forge.ForgeClient{forge.ForgeProviderGitLab: c}
	return c
}

func TestOverrideDeletedPinnedTarget(t *testing.T) {
	for _, mode := range []string{"pinned", "ordinary"} {
		t.Run(mode, func(t *testing.T) {
			f := newChain(t, true)
			if err := f.m.SetServiceFlowOverride(t.Context(), chainID, "api", override{Into: chainSource}); err != nil {
				t.Fatal(err)
			}
			f.add(3, chainBranch, chainSource, f.head, "merged", f.head)
			if mode == "pinned" {
				pin := taskTrainPin{taskTrainKey: taskTrainKey{"api", chainSource}, Repo: forge.ExtractRepoPath(chainURL), Number: 3, Source: chainBranch, Head: f.head}
				if err := f.m.recordTaskTrainPin(chainID, pin); err != nil {
					t.Fatal(err)
				}
			}
			if row := f.row(); row.Status != "merged" {
				t.Fatal(row)
			}
			other := t.TempDir()
			f.git("clone", f.git("remote", "get-url", "origin"), other)
			fixtureGit(t, other, "push", "origin", "--delete", chainSource)
			p, err := f.m.scanTaskPrunable(t.Context(), chainID)
			if err != nil || len(p.Services) != 1 || p.Prunable || !errors.Is(p.Services[0].Err, ErrRemoteBranchNotFound) || f.git("rev-parse", "origin/"+chainSource) != f.head {
				t.Fatal(p, err)
			}
			row, result := f.row(), f.merge()
			if row.Status != "failed" || len(result.Merged) != 0 || result.Errs["api"] == nil || len(f.tracker.calls) != 0 {
				t.Fatal(row, result, f.tracker.calls)
			}
		})
	}
}

func TestReleaseCleanupRecordedTrain(t *testing.T) {
	for _, state := range []string{"open", "merged", "replaced", "unknown"} {
		t.Run(state, func(t *testing.T) {
			f := newReleaseOverrideFixture(t)
			f.writeReleasedManifest()
			f.deliverFollowUp()
			c := f.deliveryForge()
			c.add(7, rtoInto, rtoThen, f.apiHead, "merged", f.apiHead)
			pin := taskTrainPin{taskTrainKey: taskTrainKey{"api", rtoThen}, Repo: forge.ExtractRepoPath(chainURL), Number: 7, Source: rtoInto, Head: f.apiHead}
			if err := f.m.recordTaskTrainPin(rtoTask, pin); err != nil {
				t.Fatal(err)
			}
			p := f.planCleanup(DefaultReleaseCleanupSelection())
			switch state {
			case "unknown":
				if err := os.WriteFile(filepath.Join(f.taskDir(), "notes"), []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "open":
				c.add(7, rtoInto, rtoThen, f.apiHead, "open", "")
			case "replaced":
				c.add(8, rtoBranch, rtoInto, f.apiHead, "merged", f.apiHead)
				pin.Target, pin.Source, pin.Number = rtoInto, rtoBranch, 8
				if err := f.m.recordTaskTrainPin(rtoTask, pin); err != nil {
					t.Fatal(err)
				}
			}
			result, err := f.m.ExecuteReleaseCleanup(t.Context(), p, nil)
			if state == "unknown" && !f.exists(filepath.Join(f.taskDir(), "notes")) {
				t.Fatal("notes removed")
			}
			if state == "merged" {
				if err != nil || f.exists(f.taskDir()) || f.localBranch(f.api) || f.exists(taskTrainRecoveryPath(f.taskDir())) {
					t.Fatal(result, err)
				}
				f.assertRemoteBranches()
				return
			}
			if !errors.Is(err, ErrReleaseCleanupBlocked) || len(result.Completed) != 0 || !f.exists(f.worktree("api")) || !f.exists(f.worktree("web")) ||
				!f.localBranch(f.api) || !f.exists(filepath.Join(f.taskDir(), taskMetadataFileName)) || !f.exists(filepath.Join(f.taskDir(), taskTrainFile)) {
				t.Fatal(result, err)
			}
		})
	}
}
