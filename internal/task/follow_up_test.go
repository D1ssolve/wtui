package task

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

const (
	chainID     = "ITPR-804"
	chainBranch = "feature/" + chainID
	chainSource = "hotfix/x"
	chainTarget = "release/3.5.0"
	chainURL    = "git@gitlab.com:group/api.git"
)

// Only forge identification is synthetic. Translate the captured URL back
// to the disposable bare repository, including for the actual lease push.
type chainGit struct {
	git.Client
	pushes []pushRefWithLeaseCall
}

func (*chainGit) RemoteURL(context.Context, string, string) (string, error) { return chainURL, nil }
func (*chainGit) PushURL(context.Context, string, string) (string, error)   { return chainURL, nil }
func (g *chainGit) RemoteRefSHAAt(ctx context.Context, repo, url, ref string) (string, error) {
	if url != chainURL {
		return "", errors.New("unexpected origin")
	}
	return g.Client.RemoteRefSHA(ctx, repo, ref)
}
func (g *chainGit) PushRefWithLease(ctx context.Context, repo, url, ref, oid, leaseRef, lease string) error {
	if url != chainURL {
		return errors.New("unexpected push URL")
	}
	g.pushes = append(g.pushes, pushRefWithLeaseCall{TargetRef: ref, ExactOID: oid, LeaseRef: leaseRef, LeaseOID: lease})
	local, err := g.Client.RemoteURL(ctx, repo, "origin")
	if err != nil {
		return err
	}
	return g.Client.PushRefWithLease(ctx, repo, local, ref, oid, leaseRef, lease)
}

type chainFixture struct {
	mergeForgeClient
	t               *testing.T
	m               *manager
	g               *chainGit
	dir, head, base string
	created         []forge.CreateMRParams
	tracker         fakeTracker
	omitPublish     bool
}

func (f *chainFixture) git(args ...string) string {
	f.t.Helper()
	return fixtureGit(f.t, f.dir, args...)
}
func newChain(t *testing.T, ancestry bool) *chainFixture {
	t.Helper()
	t.Setenv("GIT_MASTER", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+role+"_NAME", "fixture")
		t.Setenv("GIT_"+role+"_EMAIL", "fixture@example.invalid")
	}
	mgr, _ := realGitTask(t, chainID, chainSource, chainTarget)
	m := mgr.(*manager)
	root, err := filepath.EvalSymlinks(m.cfg.TasksRoot)
	if err != nil {
		t.Fatal(err)
	}
	m.cfg.TasksRoot, m.cfg.RootDir = root, filepath.Join(filepath.Dir(root), "repos")
	f := &chainFixture{t: t, m: m, g: &chainGit{Client: m.git}, dir: filepath.Join(root, chainID, "api")}
	f.history = make(map[string][]forge.MRInfo)
	f.readinessByNumber = make(map[int]forge.MRReadiness)
	f.readiness = make(map[string]forge.MRReadiness)
	m.git = f.g
	m.forgeClients = map[forge.ForgeProvider]forge.ForgeClient{forge.ForgeProviderGitLab: f}
	m.tracker = &f.tracker
	m.cfg.Tracker = trackerManager(&f.tracker, true).cfg.Tracker
	m.cfg.Tracker.Transitions.MRMerged = "Delivered"
	m.cfg.Tracker.Transitions.MROpened = ""
	r := m.flow.BranchTypes[gitflow.BranchTypeFeature]
	r.MergeStrategy = gitflow.MergeStrategySquash
	r.MR.Labels = []string{"test"}
	m.flow.BranchTypes[gitflow.BranchTypeFeature] = r
	f.base = f.git("rev-parse", "HEAD")
	f.git("commit", "--allow-empty", "-m", "work")
	f.head = f.git("rev-parse", "HEAD")
	f.git("push", "-u", "origin", chainBranch)
	if ancestry {
		f.git("push", "origin", "HEAD:refs/heads/"+chainSource)
	}
	if err := writeTaskIssue(m.taskDir(chainID), &domain.Issue{Provider: domain.IssueJira, Key: chainID, URL: "https://example.invalid/" + chainID}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetServiceFlowOverride(t.Context(), chainID, "api", override{Into: chainSource, ThenInto: chainTarget}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *chainFixture) add(n int, source, target, head, state, merged string) forge.MRInfo {
	row := forge.MRInfo{Number: n, SourceBranch: source, TargetBranch: target, State: state, URL: "https://example.invalid/mr"}
	f.history[source] = append(f.history[source], row)
	mr := forge.MRReadiness{Number: n, SourceBranch: source, TargetBranch: target, HeadSHA: head, State: state, MergedSHA: merged, Ready: state == "open", SupportsTargetBinding: true, SupportsSHAPin: true, URL: row.URL}
	f.readinessByNumber[n], f.readiness[source] = mr, mr
	return row
}
func (f *chainFixture) CreateMR(_ context.Context, p forge.CreateMRParams) (forge.MRInfo, error) {
	f.t.Logf("CreateMR %+v", p)
	f.created = append(f.created, p)
	return f.add(10+len(f.created), p.SourceBranch, p.TargetBranch, f.git("rev-parse", "origin/"+p.SourceBranch), "open", ""), nil
}
func (f *chainFixture) MergeMR(ctx context.Context, p forge.MergeMRParams) (forge.MRMergeResult, error) {
	f.t.Logf("MergeMR %+v", p)
	if _, err := f.mergeForgeClient.MergeMR(ctx, p); err != nil {
		return forge.MRMergeResult{}, err
	}
	mr := f.readinessByNumber[p.Number]
	sha, err := f.g.BuildMergeCommit(ctx, f.dir, p.ExpectedTargetSHA, p.ExpectedHeadSHA, p.Method)
	if err != nil {
		return forge.MRMergeResult{}, err
	}
	if !f.omitPublish {
		f.t.Logf("fixture git push origin %s:refs/heads/%s", sha, p.ExpectedTargetBranch)
		f.git("push", "origin", sha+":refs/heads/"+p.ExpectedTargetBranch)
	}
	mr.State, mr.MergedSHA, mr.Ready = "merged", sha, false
	f.history[mr.SourceBranch][0].State = "merged"
	f.readinessByNumber[p.Number], f.readiness[mr.SourceBranch] = mr, mr
	return forge.MRMergeResult{Merged: true, MergeCommitSHA: sha}, nil
}
func (f *chainFixture) row() domain.ServiceWorkflow {
	f.t.Helper()
	s, err := f.m.TaskWorkflow(f.t.Context(), chainID)
	if err != nil || len(s.Services) != 1 {
		f.t.Fatalf("summary=%+v err=%v", s, err)
	}
	f.t.Logf("workflow %+v", s.Services[0])
	return s.Services[0]
}
func (f *chainFixture) close() CloseTaskResult {
	f.t.Helper()
	r, err := f.m.CloseTask(f.t.Context(), CloseTaskParams{TaskID: chainID})
	if err != nil {
		f.t.Fatalf("close=%+v err=%v", r, err)
	}
	return r
}
func (f *chainFixture) merge() TaskMergeResult {
	f.t.Helper()
	r, err := f.m.MergeTaskMRs(f.t.Context(), chainID)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func TestFollowUpChain(t *testing.T) {
	f := newChain(t, true)
	plan, err := f.m.PlanCloseTask(t.Context(), chainID)
	if err != nil || len(plan.Services) != 1 || plan.Services[0].FollowUp == nil || *plan.Services[0].FollowUp != (FollowUpPlan{chainSource, chainTarget}) {
		t.Fatal(plan, err)
	}
	digestWithLeg := digest(plan)
	plan.Services[0].FollowUp = nil
	if digest(plan) == digestWithLeg {
		t.Fatal("follow-up omitted from plan digest")
	}
	t.Logf("git task=%s hotfix=%s release=%s", f.head, f.git("rev-parse", "origin/"+chainSource), f.base)
	if row := f.row(); row.Current != domain.TaskWorkflowMR || !strings.Contains(row.NextAction, " C ") || !strings.Contains(row.Detail, chainTarget) {
		t.Fatal(row)
	}
	for range 2 {
		r := f.close()
		if !r.Waiting || r.Success || !slices.Equal(r.MRURLs, []string{"https://example.invalid/mr"}) || len(f.created) != 1 {
			t.Fatal(r, f.created)
		}
	}
	p := f.created[0]
	if p.SourceBranch != chainSource || p.TargetBranch != chainTarget || p.RemoveSource || !slices.Equal(p.Labels, []string{"test"}) || !strings.Contains(p.Description, "https://example.invalid/"+chainID) {
		t.Fatal(p)
	}
	if row := f.row(); row.Current != domain.TaskWorkflowMerge || !strings.Contains(row.Status, "!11") {
		t.Fatal(row)
	}
	if len(f.tracker.calls) != 1 || !strings.Contains(f.tracker.calls[0], f.history[chainSource][0].URL) {
		t.Fatal(f.tracker.calls)
	}
	r := f.merge()
	if !slices.Equal(r.Merged, []string{"api"}) || len(f.merges) != 1 {
		t.Fatal(r)
	}
	m := f.merges[0]
	if m.Method != "merge" || m.ExpectedSourceBranch != chainSource || m.ExpectedTargetBranch != chainTarget || m.ExpectedHeadSHA != f.head || m.ExpectedTargetSHA != f.base {
		t.Fatal(m)
	}
	f.git("merge-base", "--is-ancestor", f.head, "origin/"+chainTarget)
	if row := f.row(); row.Status != "merged" {
		t.Fatal(row)
	}
	next := f.git("commit-tree", "HEAD^{tree}", "-p", f.head, "-m", "unrelated hotfix")
	f.git("push", "origin", next+":refs/heads/"+chainSource)
	if row := f.row(); row.Status != "merged" {
		t.Fatal(row)
	}
	t.Logf("tracker=%q", f.tracker.calls)
	if len(f.tracker.calls) != 2 || f.tracker.calls[1] != "transition "+chainID+" Delivered" {
		t.Fatal(f.tracker.calls)
	}
}

func TestFollowUpPrimaryMergeDoesNotComplete(t *testing.T) {
	f := newChain(t, false)
	rule := f.m.flow.BranchTypes[gitflow.BranchTypeFeature]
	rule.MergeStrategy = gitflow.MergeStrategyMerge
	f.m.flow.BranchTypes[gitflow.BranchTypeFeature] = rule
	f.add(1, chainBranch, chainSource, f.head, "open", "")
	if r := f.merge(); len(r.Merged) != 1 || len(f.tracker.calls) != 0 {
		t.Fatal(r, f.tracker.calls)
	}
	if row := f.row(); row.Current != domain.TaskWorkflowMR || !strings.Contains(row.NextAction, " C ") {
		t.Fatal(row)
	}
	f.add(2, chainSource, chainTarget, f.base, "merged", f.base)
	if r := f.close(); !r.Waiting || len(f.created) != 1 || f.created[0].SourceBranch != chainSource {
		t.Fatal(r)
	}
}

func TestFollowUpMRAnchor(t *testing.T) {
	f := newChain(t, true)
	anchor := f.git("commit-tree", "HEAD^{tree}", "-p", f.head, "-m", "primary merge")
	f.git("push", "origin", anchor+":refs/heads/"+chainSource, "HEAD:refs/heads/"+chainTarget)
	f.add(1, chainBranch, chainSource, f.head, "merged", anchor)
	m, err := f.m.forTask(t.Context(), chainID)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := m.findService(t.Context(), chainID, "api")
	if err != nil {
		t.Fatal(err)
	}
	done, got, b, err := m.serviceDelivered(t.Context(), svc, m.branchRule("api", chainBranch))
	if err != nil || done || got != anchor || b != "" {
		t.Fatal(done, got, b, err)
	}
	if r := f.close(); !r.Waiting || len(f.created) != 1 {
		t.Fatal(r)
	}
	if r := f.merge(); len(r.Merged) != 1 {
		t.Fatal(r)
	}
	p, err := m.PlanTaskCleanup(t.Context(), TaskCleanupRequest{TaskID: chainID})
	if err != nil || p.Blocked() || p.proofs[0].IntegratedSHA != anchor {
		t.Fatal(p.Preview(), err)
	}
}

func TestFollowUpTrain(t *testing.T) {
	f := newChain(t, true)
	f.add(1, chainSource, chainTarget, f.head, "open", "")
	q := &queueForgeClient{mergeForgeClient: f.mergeForgeClient}
	f.m.forgeClients[forge.ForgeProviderGitLab] = q
	f.m.cfg.Forge.MergeQueue = true
	if r := f.merge(); len(r.Queued) != 1 || len(q.queued) != 1 || q.queued[0].ExpectedSourceBranch != chainSource || q.queued[0].Method != "merge" {
		t.Fatal(r, q.queued)
	}
	if r := f.merge(); len(r.Skipped) != 1 || len(q.queued) != 1 {
		t.Fatal(r, q.queued)
	}
	f.git("push", "origin", "HEAD:refs/heads/"+chainTarget)
	if r := f.merge(); len(r.Merged) != 0 || len(f.tracker.calls) != 0 {
		t.Fatal(r, f.tracker.calls)
	}
	mr := q.readinessByNumber[1]
	mr.State, mr.MergedSHA = "merged", f.head
	q.readinessByNumber[1] = mr
	if r := f.merge(); len(r.Merged) != 1 || len(f.tracker.calls) != 1 {
		t.Fatal(r, f.tracker.calls)
	}
	p, err := f.m.PlanTaskCleanup(t.Context(), TaskCleanupRequest{TaskID: chainID})
	if err != nil || p.Blocked() {
		t.Fatal(p.Preview(), err)
	}
	if _, err := f.m.ExecuteTaskCleanup(t.Context(), p, nil); err != nil {
		t.Fatal(err)
	}
}

func TestFollowUpPrimary(t *testing.T) {
	for _, state := range []string{"closed", "open", "merged"} {
		t.Run(state, func(t *testing.T) {
			f := newChain(t, false)
			f.add(3, chainBranch, "develop", f.head, state, "")
			if state != "closed" {
				r, err := f.m.CloseTask(t.Context(), CloseTaskParams{TaskID: chainID})
				if !errors.Is(err, ErrServiceFlowOverrideMRConflict) || r.Success || len(f.created) != 0 {
					t.Fatal(r, err)
				}
				return
			}
			r := f.close()
			if len(f.created) != 1 || f.created[0].SourceBranch != chainBranch || f.created[0].TargetBranch != chainSource || !r.Waiting || len(f.tracker.calls) != 1 {
				t.Fatal(r, f.created, f.tracker.calls)
			}
			if row := f.row(); row.Current != domain.TaskWorkflowMerge || strings.Contains(row.Detail, chainTarget) {
				t.Fatal(row)
			}
		})
	}
}

func TestFollowUpBlockers(t *testing.T) {
	for _, kind := range []string{"missing", "ambiguous", "not-contained", "stale-head"} {
		t.Run(kind, func(t *testing.T) {
			f := newChain(t, true)
			want := chainSource
			switch kind {
			case "missing":
				f.git("push", "origin", "--delete", chainSource)
			case "ambiguous":
				for _, n := range []int{1, 2} {
					f.add(n, chainSource, chainTarget, f.head, "open", "")
				}
			case "not-contained":
				f.add(1, chainSource, chainTarget, f.head, "merged", f.base)
				want = f.head[:7]
			case "stale-head":
				f.add(1, chainSource, chainTarget, f.base, "open", "")
			}
			if row := f.row(); row.Blocker == "" || !strings.Contains(row.Blocker, want) || row.NextAction == "" {
				t.Fatal(row)
			}
			r, err := f.m.CloseTask(t.Context(), CloseTaskParams{TaskID: chainID})
			if err == nil || r.Success || len(f.created) != 0 || len(f.tracker.calls) != 0 {
				t.Fatal(r, err)
			}
		})
	}
}

func TestFollowUpMerge(t *testing.T) {
	for _, kind := range []string{"interrupt", "not-contained", "lease"} {
		t.Run(kind, func(t *testing.T) {
			f := newChain(t, true)
			f.add(1, chainSource, chainTarget, f.head, "open", "")
			switch kind {
			case "interrupt":
				f.mergeErrs = map[int]error{1: context.Canceled}
				if r := f.merge(); !errors.Is(r.Errs["api"], context.Canceled) || len(f.tracker.calls) != 0 {
					t.Fatal(r)
				}
				f.mergeErrs = nil
			case "not-contained":
				f.omitPublish = true
				if r := f.merge(); len(f.merges) != 1 || r.Errs["api"] == nil || len(r.Merged) != 0 || len(f.tracker.calls) != 0 {
					t.Fatal(r)
				}
				return
			case "lease":
				advanced := f.git("commit-tree", "HEAD^{tree}", "-p", f.head, "-m", "new hotfix")
				f.git("push", "origin", advanced+":refs/heads/"+chainSource)
				mr := f.readinessByNumber[1]
				mr.HeadSHA = advanced
				mr.SupportsTargetBinding = false
				f.readinessByNumber[1] = mr
			}
			if r := f.merge(); !slices.Equal(r.Merged, []string{"api"}) || len(f.tracker.calls) != 1 {
				t.Fatal(r, f.tracker.calls)
			}
			if kind == "lease" {
				if len(f.g.pushes) != 1 || len(f.merges) != 0 {
					t.Fatal(f.g.pushes, f.merges)
				}
				p := f.g.pushes[0]
				t.Logf("PushRefWithLease %+v", p)
				if p.TargetRef != "refs/heads/"+chainTarget || p.LeaseRef != p.TargetRef || p.LeaseOID != f.base || f.git("rev-parse", p.ExactOID+"^2") != f.readinessByNumber[1].HeadSHA {
					t.Fatal(p)
				}
			}
		})
	}
}

func TestFollowUpSquashPruneCleanup(t *testing.T) {
	f := newChain(t, false)
	ctx := t.Context()
	anchor := f.git("commit-tree", "HEAD^{tree}", "-p", f.base, "-m", "squash")
	f.git("push", "origin", anchor+":refs/heads/"+chainSource)
	f.add(4, chainBranch, chainSource, f.head, "merged", anchor)
	if row := f.row(); row.Current != domain.TaskWorkflowMR || !strings.Contains(row.NextAction, " C ") || !strings.Contains(row.Detail, chainTarget) {
		t.Fatal(row)
	}
	for _, done := range []bool{false, true} {
		if done {
			f.git("push", "origin", anchor+":refs/heads/"+chainTarget)
		}
		c, err := f.m.ScanPrunableTasks(ctx)
		if err != nil || len(c) != 1 || c[0].Prunable != done || c[0].Services[0].IsMerged != done || c[0].Services[0].Err != nil || c[0].Services[0].MergeTarget != "refs/remotes/origin/"+chainTarget {
			t.Fatal(c, err)
		}
		p, err := f.m.PlanTaskCleanup(ctx, TaskCleanupRequest{TaskID: chainID, DeleteRemoteTaskBranches: true})
		if err != nil || p.Blocked() == done || p.Preview().Services[0].Complete != done || (len(p.steps) > 0) != done {
			t.Fatal(p.Preview(), err)
		}
		for _, s := range p.steps {
			if s.branch != "" && s.branch != chainBranch {
				t.Fatal(s)
			}
		}
		if done && (len(p.proofs) != 1 || len(p.proofs[0].Targets) != 2 || p.proofs[0].IntegratedSHA != anchor) {
			t.Fatal(p.proofs)
		}
	}
}

func TestFollowUpSourceDeleted(t *testing.T) {
	for _, tc := range []struct {
		name         string
		squash, done bool
	}{
		{"squash", true, true},
		{"ancestry", false, true},
		{"task-head-only", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChain(t, !tc.squash)
			anchor := f.head
			if tc.squash {
				anchor = f.git("commit-tree", "HEAD^{tree}", "-p", f.base, "-m", "squash")
				f.git("push", "origin", anchor+":refs/heads/"+chainSource)
				f.add(4, chainBranch, chainSource, f.head, "merged", anchor)
			}
			published := anchor
			if !tc.done {
				published = f.head
			}
			f.git("push", "origin", published+":refs/heads/"+chainTarget)
			for _, deleted := range []bool{false, true} {
				if deleted {
					f.git("push", "origin", "--delete", chainSource)
				}
				row := f.row()
				if (row.Status == "merged") != tc.done || (row.Blocker != "") != (deleted && !tc.done) {
					t.Errorf("deleted=%t anchor=%s row=%+v", deleted, anchor, row)
				}
				c, err := f.m.ScanPrunableTasks(t.Context())
				if err != nil || len(c) != 1 || len(c[0].Services) != 1 || c[0].Prunable != tc.done || c[0].Services[0].IsMerged != tc.done || c[0].Services[0].Err != nil {
					t.Errorf("deleted=%t prune=%+v err=%v", deleted, c, err)
				}
			}
			if tc.done {
				if r := f.close(); !r.Success || r.Waiting || len(f.created) != 0 {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestFollowUpTrackerDryRun(t *testing.T) {
	f := newChain(t, true)
	for _, scoped := range []bool{true, false} {
		if !scoped {
			if err := f.m.ClearServiceFlowOverride(t.Context(), chainID, "api"); err != nil {
				t.Fatal(err)
			}
		}
		r, err := f.m.CloseTask(t.Context(), CloseTaskParams{TaskID: chainID, DryRun: true})
		if err != nil || !r.Success || (scoped && len(f.tracker.calls) != 0) || (!scoped && !slices.Equal(f.tracker.calls, []string{"transition " + chainID + " Delivered"})) {
			t.Fatal(scoped, r, err, f.tracker.calls)
		}
	}
}

// Fail the next fetch only after the operation has proved final containment.
type trackerRefreshGit struct {
	git.Client
	remaining int
	err       error
}

func (g *trackerRefreshGit) IsAncestor(ctx context.Context, repo, ancestor, descendant string) (bool, error) {
	ok, err := g.Client.IsAncestor(ctx, repo, ancestor, descendant)
	if ok && descendant == "refs/remotes/origin/"+chainTarget {
		g.remaining--
	}
	return ok, err
}

func (g *trackerRefreshGit) Fetch(ctx context.Context, repo string) error {
	if g.remaining == 0 {
		return g.err
	}
	return g.Client.Fetch(ctx, repo)
}

func TestFollowUpTrackerRefreshFailure(t *testing.T) {
	for _, op := range []string{"close", "merge"} {
		t.Run(op, func(t *testing.T) {
			f := newChain(t, true)
			failure := errors.New("fixture-refresh-E42")
			g := &trackerRefreshGit{Client: f.g, remaining: 1, err: failure}
			f.m.git = g
			if op == "close" {
				f.git("push", "origin", "HEAD:refs/heads/"+chainTarget)
				g.remaining = 2 // preflight and execution
				r := f.close()
				status, msg := closeStepStatus(r, "tracker")
				if !r.Success || status != StepStatusSkipped || !strings.Contains(msg, failure.Error()) {
					t.Fatal(r)
				}
			} else {
				f.add(1, chainSource, chainTarget, f.head, "open", "")
				r := f.merge()
				if !slices.Equal(r.Merged, []string{"api"}) || len(r.Errs) != 0 || !strings.Contains(strings.Join(r.Steps, "\n"), failure.Error()) {
					t.Fatal(r)
				}
			}
			if len(f.tracker.calls) != 0 {
				t.Fatal(f.tracker.calls)
			}
		})
	}
}

func TestFollowUpReleasedManifest(t *testing.T) {
	f := newChain(t, true)
	m := f.m
	f.git("push", "origin", "HEAD:refs/heads/"+chainTarget, f.base+":refs/heads/master")
	repo := filepath.Join(m.cfg.RootDir, "worker")
	wt := filepath.Join(m.taskDir(chainID), "worker")
	f.git("clone", filepath.Join(filepath.Dir(m.cfg.RootDir), "origin.git"), repo)
	fixtureGit(t, repo, "worktree", "add", "-b", chainBranch, wt, "origin/develop")
	release := domain.Release{
		ManifestVersion: releaseManifestVersion, ID: "rel-1", Dir: filepath.Join(m.releasesRootDir(), "rel-1"), Status: domain.ReleaseStatusReleased,
		TaskIDs: []string{chainID}, Tasks: []domain.ReleaseTaskRef{{TaskID: chainID, TaskDir: m.taskDir(chainID), ServiceNames: []string{"worker"}}},
		Services: []domain.ReleaseService{{Name: "worker", RepoPath: repo, IntegrationBranch: "develop", ReleaseBranch: chainTarget, Tag: "v3.5.0", ReleaseSHA: f.base, AcceptedMergeSHA: f.base,
			FeatureBranches: []domain.ReleaseFeatureBranch{{TaskID: chainID, ServiceName: "worker", Branch: chainBranch, WorktreePath: wt, Merged: true, MergeRef: f.base}}}},
	}
	if _, err := m.writeReleaseManifest(release); err != nil {
		t.Fatal(err)
	}
	p, err := m.PlanTaskCleanup(t.Context(), TaskCleanupRequest{TaskID: chainID})
	if err != nil || p.Blocked() || len(p.proofs) != 2 || p.proofs[0].ReleaseID != "" || p.proofs[1].ReleaseID != "rel-1" {
		t.Fatal(p.Preview(), err)
	}
}
