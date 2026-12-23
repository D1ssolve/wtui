package task

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

func TestReleaseOverridePostActions(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	f.writeReleasedManifest()
	rule := f.m.flow.BranchTypes[gitflow.BranchTypeFeature]
	rule.Close = []gitflow.Step{{Kind: gitflow.StepPipeline}}
	f.m.flow.BranchTypes[gitflow.BranchTypeFeature] = rule
	f.deliverFollowUp()
	p := f.planCleanup(DefaultReleaseCleanupSelection())
	if _, err := f.m.ExecuteReleaseCleanup(t.Context(), p, nil); err != nil {
		t.Fatal(err)
	}
	if !f.exists(f.worktree("api")) || !f.localBranch(f.api) || !f.exists(filepath.Join(f.taskDir(), taskMetadataFileName)) || f.exists(f.worktree("web")) {
		t.Fatalf("api retained=%t metadata retained=%t rows=%+v", f.exists(f.worktree("api")), f.exists(filepath.Join(f.taskDir(), taskMetadataFileName)), p.Preview().Overrides)
	}
	scoped, err := f.m.forTask(t.Context(), rtoTask)
	if err != nil {
		t.Fatal(err)
	}
	services, err := scoped.ListServices(t.Context(), rtoTask)
	if err != nil || len(services) != 1 || services[0].Name != "api" {
		t.Fatal(services, err)
	}
	if err := scoped.proveClosePostAction(t.Context(), rtoTask, services[0], closePostActionPipeline, f.apiHead); err != nil {
		t.Fatal(err)
	}
	done := f.planCleanup(DefaultReleaseCleanupSelection())
	if _, err := f.m.ExecuteReleaseCleanup(t.Context(), done, nil); err != nil || f.exists(f.taskDir()) || f.localBranch(f.api) {
		t.Fatal(done.Preview(), err)
	}
}

func TestReleaseOverrideDeletedIntermediate(t *testing.T) {
	for _, name := range []string{"ancestry", "squash", "missingSquash"} {
		t.Run(name, func(t *testing.T) {
			f := newReleaseOverrideFixture(t)
			f.writeReleasedManifest()
			anchor := f.apiHead
			if name != "ancestry" {
				anchor = f.run(f.api, "commit-tree", "HEAD^{tree}", "-p", f.apiHead+"^", "-m", "squash")
				f.run(f.api, "push", "origin", "+"+anchor+":refs/heads/"+rtoInto)
				client := &chainFixture{t: t}
				client.history = make(map[string][]forge.MRInfo)
				client.readinessByNumber = make(map[int]forge.MRReadiness)
				client.readiness = make(map[string]forge.MRReadiness)
				client.add(4, rtoBranch, rtoInto, f.apiHead, "merged", anchor)
				f.m.git = &chainGit{Client: f.m.git}
				f.m.forgeClients = map[forge.ForgeProvider]forge.ForgeClient{forge.ForgeProviderGitLab: client}
			}
			published := anchor
			if name == "missingSquash" {
				published = f.apiHead
			}
			f.run(f.api, "push", "origin", published+":refs/heads/"+rtoThen, ":refs/heads/"+rtoInto)
			p := f.planCleanup(DefaultReleaseCleanupSelection())
			rows := p.Preview().Overrides
			if len(rows) != 1 || rows[0].Pending != (name == "missingSquash") {
				t.Fatalf("rows=%+v", rows)
			}
			if rows[0].Pending {
				if countOverrideBranchSteps(p, f.api) != 0 || len(stepKinds(p, f.worktree("api"))) != 0 {
					t.Fatal(p.steps)
				}
				return
			}
			if countOverrideBranchSteps(p, f.api) != 1 {
				t.Fatal(p.steps)
			}
			for _, s := range p.steps {
				if s.kind == cleanupOverrideTaskBranch && (len(s.targets) != 1 || s.targets[0].ref != "refs/heads/"+rtoThen || s.targets[0].plannedSHA != anchor) {
					t.Fatal(s)
				}
			}
			if _, err := f.m.ExecuteReleaseCleanup(t.Context(), p, nil); err != nil || f.exists(f.taskDir()) || f.localBranch(f.api) {
				t.Fatal(p.Preview(), err)
			}
		})
	}
}

func TestOverrideStalePrimary(t *testing.T) {
	f := newChain(t, true)
	if err := f.m.SetServiceFlowOverride(t.Context(), chainID, "api", override{Into: chainSource}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	f.git("clone", f.git("remote", "get-url", "origin"), other)
	fixtureGit(t, other, "push", "origin", "--delete", chainSource)
	p, err := f.m.scanTaskPrunable(t.Context(), chainID)
	if err != nil || len(p.Services) != 1 || f.git("rev-parse", "origin/"+chainSource) != f.head {
		t.Fatal(p, err)
	}
	if row := f.row(); row.Status == "merged" || p.Prunable || p.Services[0].IsMerged || !errors.Is(p.Services[0].Err, ErrRemoteBranchNotFound) {
		t.Fatalf("status=%s prunable=%t service=%+v", row.Status, p.Prunable, p.Services[0])
	}
}
