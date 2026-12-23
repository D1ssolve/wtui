package task

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

func newOverrideCleanupTask(t *testing.T) (*manager, string) {
	t.Helper()
	t.Setenv("GIT_MASTER", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	mgr, _ := realGitTask(t, "X", "master", "hotfix/x")
	m := mgr.(*manager)
	root, err := filepath.EvalSymlinks(m.cfg.TasksRoot)
	if err != nil {
		t.Fatal(err)
	}
	m.cfg.TasksRoot, m.cfg.RootDir = root, filepath.Join(filepath.Dir(root), "repos")
	if err := m.SetServiceFlowOverride(t.Context(), "X", "api", override{Into: "hotfix/x"}); err != nil {
		t.Fatal(err)
	}
	return m, m.taskDir("X")
}

// A forced retry that finds the approval no longer matches live task state
// names the entry that changed, so the user knows what to inspect.
func TestTaskOverride_ForcedRetryBlockerNamesEntry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, m *manager, dir string, plan TaskCleanupPlan)
		entry   string
	}{
		{"overrideCleared", func(t *testing.T, m *manager, dir string, plan TaskCleanupPlan) {
			client := m.git
			m.git = stopBeforeBranchDelete{client, errors.New("interrupted")}
			if _, err := m.ExecuteTaskCleanup(t.Context(), plan, nil); err == nil {
				t.Fatal("interruption not reported")
			}
			m.git = client
			if err := m.ClearServiceFlowOverride(t.Context(), "X", "api"); err != nil {
				t.Fatal(err)
			}
		}, taskMetadataFileName},
		{"metadataRecreated", func(t *testing.T, m *manager, dir string, plan TaskCleanupPlan) {
			if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := m.ExecuteTaskCleanup(t.Context(), plan, nil); err == nil {
				t.Fatal("interruption not reported")
			}
			if err := os.WriteFile(filepath.Join(dir, taskMetadataFileName), []byte(`{"issue":null}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, taskMetadataFileName},
		{"metadataRemovedWorktreeLive", func(t *testing.T, m *manager, dir string, plan TaskCleanupPlan) {
			if err := os.Remove(filepath.Join(dir, taskMetadataFileName)); err != nil {
				t.Fatal(err)
			}
		}, "api"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, dir := newOverrideCleanupTask(t)
			plan, err := m.PlanTaskCleanup(t.Context(), TaskCleanupRequest{TaskID: "X"})
			if err != nil || plan.Blocked() {
				t.Fatalf("plan=%+v err=%v", plan.Preview(), err)
			}
			tc.prepare(t, m, dir, plan)
			before, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.ExecuteTaskCleanup(t.Context(), plan, nil, TaskCleanupExecutionSelection{Force: true})
			entry := filepath.Join(dir, tc.entry)
			if !errors.Is(err, ErrTaskCleanupBlocked) || !strings.Contains(err.Error(), entry) {
				t.Fatalf("want blocker naming %s, got %v", entry, err)
			}
			after, err := os.ReadDir(dir)
			if err != nil || len(after) != len(before) {
				t.Fatalf("entries before=%d after=%d err=%v", len(before), len(after), err)
			}
		})
	}
}

// A plain directory where an overridden worktree was is an orphan the user
// must resolve, not a workflow resolution failure.
func TestTaskOverride_PlainDirectoryOrphanBlocker(t *testing.T) {
	m, dir := newOverrideCleanupTask(t)
	wt := filepath.Join(dir, "api")
	fixtureGit(t, filepath.Join(m.cfg.RootDir, "api"), "worktree", "remove", "--force", wt)
	if err := os.Mkdir(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(wt, "data.txt")
	if err := os.WriteFile(data, []byte("user data"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := m.PlanTaskCleanup(t.Context(), TaskCleanupRequest{TaskID: "X"})
	if err != nil || !plan.Blocked() || !slices.ContainsFunc(plan.Preview().Blockers, func(b string) bool { return strings.Contains(b, wt) }) {
		t.Fatalf("want orphan blocker naming %s: blockers=%q err=%v", wt, plan.Preview().Blockers, err)
	}
	if summary, err := m.TaskWorkflow(t.Context(), "X"); err != nil || len(summary.Services) != 0 {
		t.Fatalf("workflow=%+v err=%v", summary, err)
	}
	if _, err := m.ExecuteTaskCleanup(t.Context(), plan, nil, TaskCleanupExecutionSelection{Force: true}); !errors.Is(err, ErrTaskCleanupBlocked) {
		t.Fatalf("blocked plan executed: %v", err)
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatalf("user data lost: %v", err)
	}
}

// Once the follow-up delivered into then_into, a deleted into is no longer a
// cleanup proof; only the task branch and worktree go away.
func TestFollowUpCleanupAfterSourceDeleted(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		squash, done, dirty, interrupt bool
	}{
		{"squash", true, true, false, false},
		{"ancestry", false, true, false, false},
		{"notDelivered", true, false, false, false},
		{"dirty", true, true, true, false},
		{"interruptedRetry", true, true, false, true},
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
			f.git("push", "origin", "--delete", chainSource)
			if tc.dirty {
				if err := os.WriteFile(filepath.Join(f.dir, "dirty.txt"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			p, err := f.m.PlanTaskCleanup(t.Context(), TaskCleanupRequest{TaskID: chainID})
			if err != nil {
				t.Fatal(err)
			}
			if want := tc.done && !tc.dirty; p.Blocked() == want {
				t.Fatalf("blocked=%t blockers=%q", p.Blocked(), p.Preview().Blockers)
			}
			if p.Blocked() {
				return
			}
			if len(p.proofs) != 1 || len(p.proofs[0].Targets) != 1 || p.proofs[0].Targets[0].ref != "refs/heads/"+chainTarget || (tc.squash && p.proofs[0].IntegratedSHA != anchor) {
				t.Fatalf("proofs=%+v", p.proofs)
			}
			for _, s := range p.steps {
				if s.branch != "" && s.branch != chainBranch {
					t.Fatalf("step outside task branch: %+v", s)
				}
			}
			repo := p.proofs[0].RepoPath
			release := fixtureGit(t, repo, "ls-remote", "origin", "refs/heads/"+chainTarget)
			var force []TaskCleanupExecutionSelection
			if tc.interrupt {
				if err := os.WriteFile(filepath.Join(f.m.taskDir(chainID), "notes.md"), []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := f.m.ExecuteTaskCleanup(t.Context(), p, nil); err == nil {
					t.Fatal("interruption not reported")
				}
				force = append(force, TaskCleanupExecutionSelection{Force: true})
			}
			if _, err := f.m.ExecuteTaskCleanup(t.Context(), p, nil, force...); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(f.m.taskDir(chainID)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("task directory remains: %v", err)
			}
			if exists, err := f.g.Client.BranchExists(t.Context(), repo, chainBranch); err != nil || exists {
				t.Fatalf("task branch kept=%t err=%v", exists, err)
			}
			if got := fixtureGit(t, repo, "ls-remote", "origin", "refs/heads/"+chainTarget); got != release || got == "" {
				t.Fatalf("release moved: %q -> %q", release, got)
			}
			if got := fixtureGit(t, repo, "ls-remote", "origin", "refs/heads/"+chainSource); got != "" {
				t.Fatalf("into reappeared: %q", got)
			}
		})
	}
}

// Re-running M after delivery must not repeat the tracker delivery event;
// a delivery first observed as already merged (forge UI, merge queue) fires once.
func TestTrackerDeliveryOncePerMerge(t *testing.T) {
	for _, tc := range []string{"override", "plain", "forgeMerged"} {
		t.Run(tc, func(t *testing.T) {
			f := newChain(t, true)
			if tc == "override" {
				f.add(1, chainSource, chainTarget, f.head, "open", "")
			} else {
				if err := f.m.ClearServiceFlowOverride(t.Context(), chainID, "api"); err != nil {
					t.Fatal(err)
				}
				rule := f.m.flow.BranchTypes[gitflow.BranchTypeFeature]
				rule.MergeStrategy = gitflow.MergeStrategyMerge
				f.m.flow.BranchTypes[gitflow.BranchTypeFeature] = rule
				target := f.m.reviewTarget("api", chainBranch)
				if tc == "forgeMerged" {
					f.git("push", "origin", "HEAD:refs/heads/"+target)
					f.add(1, chainBranch, target, f.head, "merged", f.head)
				} else {
					f.add(1, chainBranch, target, f.head, "open", "")
				}
			}
			delivered := "transition " + chainID + " Delivered"
			want := []string{delivered}
			for run := range 2 {
				if r := f.merge(); !slices.Equal(r.Merged, []string{"api"}) || !slices.Equal(f.tracker.calls, want) {
					t.Fatalf("run %d: merged=%v errs=%v steps=%q tracker=%q", run, r.Merged, r.Errs, r.Steps, f.tracker.calls)
				}
			}
			if tc != "plain" {
				return
			}
			f.git("commit", "--allow-empty", "-m", "more work")
			f.git("push", "origin", chainBranch)
			f.add(2, chainBranch, f.m.reviewTarget("api", chainBranch), f.git("rev-parse", "HEAD"), "open", "")
			if r := f.merge(); !slices.Equal(r.Merged, []string{"api"}) || !slices.Equal(f.tracker.calls, []string{delivered, delivered}) {
				t.Fatalf("new delivery: merged=%v errs=%v tracker=%q", r.Merged, r.Errs, f.tracker.calls)
			}
		})
	}
}

// A failed tracker call is not a delivery: it is not recorded, M reports it
// as a structured warning, and the next M tries again until one call succeeds.
func TestTrackerDeliveryRetriedAfterFailure(t *testing.T) {
	f := newChain(t, true)
	f.add(1, chainSource, chainTarget, f.head, "open", "")
	delivered := "transition " + chainID + " Delivered"
	recorded := func() string {
		metadata, err := readTaskMetadata(f.m.taskDir(chainID))
		if err != nil {
			t.Fatal(err)
		}
		return metadata.TrackerDelivery
	}

	f.tracker.err = errors.New("jira unavailable")
	f.tracker.status = "In Review"
	for run := range 2 {
		r := f.merge()
		if !slices.Equal(r.Merged, []string{"api"}) || r.TrackerWarning == "" || recorded() != "" || len(f.tracker.calls) != run+1 {
			t.Fatalf("failing run %d: merged=%v warning=%q recorded=%q tracker=%q", run, r.Merged, r.TrackerWarning, recorded(), f.tracker.calls)
		}
	}

	f.tracker.err = nil
	if r := f.merge(); r.TrackerWarning != "" || recorded() == "" || !slices.Equal(f.tracker.calls, []string{delivered, delivered, delivered}) {
		t.Fatalf("healthy run: warning=%q recorded=%q tracker=%q", r.TrackerWarning, recorded(), f.tracker.calls)
	}
	if r := f.merge(); r.TrackerWarning != "" || len(f.tracker.calls) != 3 {
		t.Fatalf("after delivery: warning=%q tracker=%q", r.TrackerWarning, f.tracker.calls)
	}
}

// A failed transition on an issue that already sits in the target status
// (the call landed before a timeout, or the user moved it) is a delivery: the
// tracker offers no transition to the status it is already in, so retrying
// could never succeed. When the status cannot be read, the failure still warns.
func TestTrackerDeliveryAlreadyAtTarget(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    string
		getErr    error
		warn      bool
		wantCalls int
	}{
		{"landed", "delivered", nil, false, 1},
		{"statusUnreadable", "Delivered", errors.New("jira unavailable"), true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChain(t, true)
			f.add(1, chainSource, chainTarget, f.head, "open", "")
			f.tracker.err = errors.New("no transition to Delivered")
			f.tracker.status, f.tracker.getErr = tc.status, tc.getErr
			for run := range 2 {
				r := f.merge()
				if !slices.Equal(r.Merged, []string{"api"}) || (r.TrackerWarning != "") != tc.warn {
					t.Fatalf("run %d: merged=%v warning=%q", run, r.Merged, r.TrackerWarning)
				}
			}
			metadata, err := readTaskMetadata(f.m.taskDir(chainID))
			if err != nil || (metadata.TrackerDelivery != "") == tc.warn || len(f.tracker.calls) != tc.wantCalls {
				t.Fatalf("recorded=%q err=%v tracker=%q", metadata.TrackerDelivery, err, f.tracker.calls)
			}
		})
	}
}

// Pins 8878cf5 behaviour: a successful dry-run C of a task without overrides
// moves the Jira issue exactly as before overrides existed.
func TestCloseDryRunTrackerWithoutOverride(t *testing.T) {
	for _, tc := range []struct {
		name          string
		issue, commit bool
	}{
		{"issue", true, false},
		{"issueWithCommit", true, true},
		{"noIssue", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_MASTER", "1")
			mgr, dir := realGitTask(t, "P-5")
			m := mgr.(*manager)
			if tc.commit {
				fixtureGit(t, filepath.Join(dir, "api"), "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--allow-empty", "-m", "work")
			}
			ft := &fakeTracker{}
			m.tracker = ft
			m.cfg.Tracker = trackerManager(ft, true).cfg.Tracker
			m.cfg.Tracker.Transitions.MRMerged = "Delivered"
			if tc.issue {
				if err := writeTaskIssue(dir, &domain.Issue{Provider: domain.IssueJira, Key: "P-5", URL: "https://example.invalid/P-5"}); err != nil {
					t.Fatal(err)
				}
			}
			r, err := m.CloseTask(t.Context(), CloseTaskParams{TaskID: "P-5", DryRun: true})
			var want []string
			if tc.issue {
				want = []string{"transition P-5 Delivered"}
			}
			if err != nil || !r.Success || !slices.Equal(ft.calls, want) {
				t.Fatalf("result=%+v err=%v tracker=%q", r, err, ft.calls)
			}
		})
	}
}
