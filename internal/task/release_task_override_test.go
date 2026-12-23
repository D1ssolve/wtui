package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

const (
	rtoTask    = "ITPR-804"
	rtoBranch  = "feature/" + rtoTask
	rtoInto    = "hotfix/x"
	rtoThen    = "release/3.5.0"
	rtoRelease = "rel-804"
)

// releaseOverrideFixture is an ITPR-804-shaped task on real Git: api is
// redirected into hotfix/x then release/3.5.0, web keeps the task type flow.
type releaseOverrideFixture struct {
	t        *testing.T
	m        *manager
	root     string
	api, web string
	apiHead  string
	webHead  string
}

func (f *releaseOverrideFixture) run(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *releaseOverrideFixture) taskDir() string { return f.m.taskDir(rtoTask) }
func (f *releaseOverrideFixture) worktree(service string) string {
	return filepath.Join(f.taskDir(), service)
}

func newReleaseOverrideFixture(t *testing.T) *releaseOverrideFixture {
	t.Helper()
	t.Setenv("GIT_MASTER", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	mgr, _ := realGitTask(t, rtoTask, rtoInto, rtoThen)
	m := mgr.(*manager)
	tasksRoot, err := filepath.EvalSymlinks(m.cfg.TasksRoot)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(tasksRoot)
	m.cfg.TasksRoot, m.cfg.RootDir = tasksRoot, filepath.Join(root, "repos")
	f := &releaseOverrideFixture{t: t, m: m, root: root, api: filepath.Join(root, "repos", "api"), web: filepath.Join(root, "repos", "web")}

	// web: a second service whose task branch is already merged into develop.
	origin, seed := filepath.Join(root, "web.git"), filepath.Join(root, "web-seed")
	f.run(root, "init", "--bare", origin)
	f.run(root, "init", "-b", "develop", seed)
	f.run(seed, "commit", "--allow-empty", "-m", "init")
	f.run(seed, "push", origin, "develop")
	f.run(origin, "symbolic-ref", "HEAD", "refs/heads/develop")
	f.run(root, "clone", origin, f.web)
	f.run(f.web, "worktree", "add", "-b", rtoBranch, f.worktree("web"), "origin/develop")
	f.run(f.worktree("web"), "commit", "--allow-empty", "-m", "web work")
	f.webHead = f.run(f.worktree("web"), "rev-parse", "HEAD")
	f.run(f.worktree("web"), "push", "origin", "HEAD:refs/heads/"+rtoBranch, "HEAD:refs/heads/develop", "HEAD:refs/heads/"+m.flow.ProductionBranch)
	f.run(f.web, "fetch", "origin")

	// api: delivered into hotfix/x by ancestry; release/3.5.0 still lacks it.
	f.run(f.worktree("api"), "commit", "--allow-empty", "-m", "api work")
	f.apiHead = f.run(f.worktree("api"), "rev-parse", "HEAD")
	f.run(f.worktree("api"), "push", "origin", "HEAD:refs/heads/"+rtoBranch, "HEAD:refs/heads/"+rtoInto)
	f.run(f.api, "fetch", "origin")
	if err := m.SetServiceFlowOverride(t.Context(), rtoTask, "api", override{Into: rtoInto, ThenInto: rtoThen}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *releaseOverrideFixture) deliverFollowUp() {
	f.t.Helper()
	f.run(f.worktree("api"), "push", "origin", f.apiHead+":refs/heads/"+rtoThen)
}

func (f *releaseOverrideFixture) writeReleasedManifest() {
	f.t.Helper()
	dir := filepath.Join(f.m.releasesRootDir(), rtoRelease)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	release := domain.Release{ManifestVersion: releaseManifestVersion, ID: rtoRelease, Dir: dir, Status: domain.ReleaseStatusReleased, TaskIDs: []string{rtoTask},
		Tasks: []domain.ReleaseTaskRef{{TaskID: rtoTask, TaskDir: f.taskDir(), Phase: string(gitflow.BranchTypeFeature), ServiceNames: []string{"web"}}},
		Services: []domain.ReleaseService{{Name: "web", RepoPath: f.web, IntegrationBranch: f.m.flow.IntegrationBranch, ReleaseBranch: releaseBranchName(f.m.flow, "1.0.0"), Version: "1.0.0", Tag: "v1.0.0", ReleaseSHA: f.webHead, AcceptedMergeSHA: f.webHead,
			FeatureBranches: []domain.ReleaseFeatureBranch{{TaskID: rtoTask, ServiceName: "web", Branch: rtoBranch, WorktreePath: f.worktree("web"), Merged: true, MergeRef: f.webHead}}}},
	}
	data, err := json.Marshal(release)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, releaseManifestFileName), data, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *releaseOverrideFixture) exists(path string) bool {
	f.t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal(err)
	}
	return err == nil
}

func (f *releaseOverrideFixture) localBranch(repo string) bool {
	f.t.Helper()
	ok, err := f.m.git.BranchExists(f.t.Context(), repo, rtoBranch)
	if err != nil {
		f.t.Fatal(err)
	}
	return ok
}

// assertRemoteBranches proves release cleanup never deletes remote branches.
func (f *releaseOverrideFixture) assertRemoteBranches() {
	f.t.Helper()
	for repo, branches := range map[string][]string{f.api: {rtoInto, rtoThen, rtoBranch}, f.web: {rtoBranch}} {
		for _, branch := range branches {
			if ok, err := f.m.git.RemoteBranchExists(f.t.Context(), repo, branch); err != nil || !ok {
				f.t.Fatalf("remote %s in %s exists=%t err=%v", branch, repo, ok, err)
			}
		}
	}
}

func (f *releaseOverrideFixture) planCleanup(selection ReleaseCleanupSelection) ReleaseCleanupPlan {
	f.t.Helper()
	plan, err := f.m.PlanReleaseCleanup(f.t.Context(), rtoRelease, selection)
	if err != nil || len(plan.Preview().Blockers) != 0 {
		f.t.Fatalf("plan=%+v err=%v", plan.Preview(), err)
	}
	return plan
}

func stepKinds(plan ReleaseCleanupPlan, path string) []releaseCleanupStepKind {
	var kinds []releaseCleanupStepKind
	for _, step := range plan.steps {
		if step.path == path {
			kinds = append(kinds, step.kind)
		}
	}
	return kinds
}

func countOverrideBranchSteps(plan ReleaseCleanupPlan, repo string) int {
	n := 0
	for _, step := range plan.steps {
		if step.kind == cleanupOverrideTaskBranch && step.repoPath == repo && step.branch == rtoBranch {
			n++
		}
	}
	return n
}

var apiSkip = ReleaseOverrideSkip{TaskID: rtoTask, Service: "api", Into: rtoInto, ThenInto: rtoThen}

func TestReleaseTaskOverride_PlanSkipsOverriddenServiceKeepsOthers(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	// No version for api: the plan must not ask for one.
	plan, err := f.m.buildReleasePlan(t.Context(), CreateReleaseParams{TaskIDs: []string{rtoTask}, ServiceVersions: map[string]string{"web": "1.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("services=%+v skipped=%+v", plan.Services, plan.Skipped)
	if len(plan.Services) != 1 || plan.Services[0].Name != "web" || len(plan.Services[0].FeatureBranches) != 1 || plan.Services[0].FeatureBranches[0].Branch != rtoBranch {
		t.Fatalf("services = %+v, want only web", plan.Services)
	}
	if !slices.Equal(plan.Skipped, []ReleaseOverrideSkip{apiSkip}) {
		t.Fatalf("skipped = %+v, want %+v", plan.Skipped, apiSkip)
	}
	if len(plan.Tasks) != 1 || !slices.Equal(plan.Tasks[0].ServiceNames, []string{"web"}) {
		t.Fatalf("tasks = %+v, want web only", plan.Tasks)
	}
	if row := plan.Skipped[0].String(); !strings.Contains(row, "api") || !strings.Contains(row, rtoInto) || !strings.Contains(row, rtoThen) {
		t.Fatalf("row %q lacks the service or its targets", row)
	}
}

func TestReleaseTaskOverride_VersionsAndSkipsForDialog(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	versions, err := f.m.ProposeReleaseVersions(t.Context(), []string{rtoTask})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := versions["api"]; ok || versions["web"] == "" {
		t.Fatalf("versions = %v, want web only", versions)
	}
	skips, err := ReleaseOverrideSkips(t.Context(), f.m, []string{rtoTask})
	if err != nil || !slices.Equal(skips, []ReleaseOverrideSkip{apiSkip}) {
		t.Fatalf("skips = %+v, %v", skips, err)
	}
}

func TestReleaseTaskOverride_CheckReleaseTaskRuleSkipsInsteadOfBlocking(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	scoped, err := f.m.forTask(t.Context(), rtoTask)
	if err != nil {
		t.Fatal(err)
	}
	// The scoped rule reviews into hotfix/x, which integrate_tasks would reject.
	if rule := scoped.flow.RuleFor("api", gitflow.BranchTypeFeature); slices.Equal(rule.ReviewTargets, []string{f.m.flow.IntegrationBranch}) {
		t.Fatalf("fixture rule %+v does not redirect api", rule.ReviewTargets)
	}
	if err := f.m.checkReleaseTaskRule(t.Context(), rtoTask, "api", rtoBranch, f.m.flow.IntegrationBranch); err != nil {
		t.Fatalf("api blocker = %v, want none", err)
	}
	if err := f.m.checkReleaseTaskRule(t.Context(), rtoTask, "web", rtoBranch, f.m.flow.IntegrationBranch); err != nil {
		t.Fatalf("web blocker = %v, want none", err)
	}
}

func TestReleaseTaskOverride_CorruptMetadataFailsWithoutReleaseState(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	if err := os.WriteFile(filepath.Join(f.taskDir(), taskMetadataFileName), []byte(`{"services":`), 0o644); err != nil {
		t.Fatal(err)
	}
	releases := f.m.releasesRootDir()
	params := CreateReleaseParams{TaskIDs: []string{rtoTask}, ServiceVersions: map[string]string{"web": "1.0.0", "api": "1.0.0"}}
	_, err := f.m.CreateRelease(t.Context(), params)
	if !errors.Is(err, ErrTaskMetadataCorrupt) || !strings.Contains(err.Error(), rtoTask) {
		t.Fatalf("CreateRelease err = %v, want ErrTaskMetadataCorrupt naming %s", err, rtoTask)
	}
	entries, err := os.ReadDir(releases)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, entry := range entries {
		// Membership reservations are lock files, not release state.
		if !strings.HasSuffix(entry.Name(), ".lock") {
			t.Fatalf("release state written: %s", entry.Name())
		}
	}
	if _, err := f.m.ProposeReleaseVersions(t.Context(), []string{rtoTask}); !errors.Is(err, ErrTaskMetadataCorrupt) {
		t.Fatalf("versions err = %v, want ErrTaskMetadataCorrupt", err)
	}
	if err := f.m.checkReleaseTaskRule(t.Context(), rtoTask, "api", rtoBranch, f.m.flow.IntegrationBranch); !errors.Is(err, ErrTaskMetadataCorrupt) {
		t.Fatalf("rule err = %v, want ErrTaskMetadataCorrupt", err)
	}
	f.writeReleasedManifest()
	if _, err := f.m.PlanReleaseCleanup(t.Context(), rtoRelease, DefaultReleaseCleanupSelection()); !errors.Is(err, ErrTaskMetadataCorrupt) {
		t.Fatalf("cleanup err = %v, want ErrTaskMetadataCorrupt", err)
	}
}

func TestReleaseCleanup_TaskOverridePendingKeepsTaskThenDoneRemoves(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	f.writeReleasedManifest()
	metadata, err := os.ReadFile(filepath.Join(f.taskDir(), taskMetadataFileName))
	if err != nil {
		t.Fatal(err)
	}

	// Remote deletion selected: still no remote step for the overridden service.
	remote := DefaultReleaseCleanupSelection()
	remote.DeleteRemoteTaskBranches = true
	remotePlan, err := f.m.PlanReleaseCleanup(t.Context(), rtoRelease, remote)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range remotePlan.steps {
		if step.repoPath == f.api && (step.kind == cleanupRemoteTaskBranch || step.kind == cleanupRemoteReleaseBranch) {
			t.Fatalf("remote step for overridden api: %+v", step)
		}
	}

	pending := f.planCleanup(DefaultReleaseCleanupSelection())
	want := ReleaseCleanupOverride{TaskID: rtoTask, Service: "api", Into: rtoInto, ThenInto: rtoThen, Pending: true}
	if got := pending.Preview().Overrides; !slices.Equal(got, []ReleaseCleanupOverride{want}) {
		t.Fatalf("overrides = %+v, want %+v", got, want)
	}
	if kinds := stepKinds(pending, f.taskDir()); len(kinds) != 0 {
		t.Fatalf("task directory scheduled while follow-up pending: %v", kinds)
	}
	if kinds := stepKinds(pending, f.worktree("api")); len(kinds) != 0 {
		t.Fatalf("api worktree scheduled while follow-up pending: %v", kinds)
	}
	if kinds := stepKinds(pending, filepath.Join(f.m.releasesRootDir(), rtoRelease)); len(kinds) != 0 {
		t.Fatalf("release directory scheduled while a task is kept: %v", kinds)
	}
	result, err := f.m.ExecuteReleaseCleanup(t.Context(), pending, nil)
	t.Logf("pending run: %q err=%v", result.Completed, err)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(f.taskDir(), taskMetadataFileName)); err != nil || !bytes.Equal(got, metadata) {
		t.Fatalf("metadata = %q, %v; want unchanged %q", got, err, metadata)
	}
	if !f.exists(f.worktree("api")) || !f.localBranch(f.api) {
		t.Fatal("overridden api worktree or branch removed while follow-up pending")
	}
	if f.exists(f.worktree("web")) || f.localBranch(f.web) {
		t.Fatal("web worktree or local branch kept")
	}
	f.assertRemoteBranches()

	f.deliverFollowUp()
	done := f.planCleanup(DefaultReleaseCleanupSelection())
	want.Pending = false
	if got := done.Preview().Overrides; !slices.Equal(got, []ReleaseCleanupOverride{want}) {
		t.Fatalf("overrides = %+v, want %+v", got, want)
	}
	if kinds := stepKinds(done, f.worktree("api")); !slices.Equal(kinds, []releaseCleanupStepKind{cleanupTaskWorktree}) {
		t.Fatalf("api worktree steps = %v", kinds)
	}
	if n := countOverrideBranchSteps(done, f.api); n != 1 {
		t.Fatalf("api branch steps = %d, want 1", n)
	}
	branchAt := slices.IndexFunc(done.steps, func(s releaseCleanupStep) bool { return s.kind == cleanupOverrideTaskBranch })
	dirAt := slices.IndexFunc(done.steps, func(s releaseCleanupStep) bool { return s.kind == cleanupTaskDirectory && s.path == f.taskDir() })
	if branchAt < 0 || dirAt < 0 || branchAt > dirAt {
		t.Fatalf("branch step %d must precede task directory step %d", branchAt, dirAt)
	}
	result, err = f.m.ExecuteReleaseCleanup(t.Context(), done, nil)
	t.Logf("done run: %q err=%v", result.Completed, err)
	if err != nil {
		t.Fatal(err)
	}
	if f.exists(f.worktree("api")) || f.localBranch(f.api) || f.exists(f.taskDir()) {
		t.Fatal("api worktree, branch or task directory left after follow-up DONE")
	}
	f.assertRemoteBranches()
}

func TestReleaseCleanup_TaskOverrideStalePlanAfterFollowUpDone(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	f.writeReleasedManifest()
	pending := f.planCleanup(DefaultReleaseCleanupSelection())
	f.deliverFollowUp()
	if _, err := f.m.ExecuteReleaseCleanup(t.Context(), pending, nil); !errors.Is(err, ErrReleaseCleanupBlocked) {
		t.Fatalf("stale execute err = %v, want ErrReleaseCleanupBlocked", err)
	}
	if !f.exists(f.worktree("api")) || !f.exists(f.worktree("web")) {
		t.Fatal("stale plan mutated worktrees")
	}
}

func TestReleaseCleanup_TaskOverrideInterruptedRetry(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	f.writeReleasedManifest()
	f.deliverFollowUp()
	plan := f.planCleanup(DefaultReleaseCleanupSelection())
	client := f.m.git
	stop := errors.New("interrupted branch deletion")
	f.m.git = stopBeforeBranchDelete{client, stop}
	_, err := f.m.ExecuteReleaseCleanup(t.Context(), plan, nil)
	f.m.git = client
	if !errors.Is(err, stop) {
		t.Fatalf("interrupted err = %v, want %v", err, stop)
	}
	if f.exists(f.worktree("api")) || !f.localBranch(f.api) || !f.exists(filepath.Join(f.taskDir(), taskMetadataFileName)) {
		t.Fatal("interruption must leave the api branch and task metadata")
	}

	retry := f.planCleanup(DefaultReleaseCleanupSelection())
	branch := slices.IndexFunc(retry.steps, func(s releaseCleanupStep) bool { return s.kind == cleanupOverrideTaskBranch })
	if branch < 0 || retry.steps[branch].noop || retry.steps[branch].repoPath != f.api {
		t.Fatalf("retry plan steps = %+v; want the api branch deletion", retry.steps)
	}
	if _, err := f.m.ExecuteReleaseCleanup(t.Context(), retry, nil); err != nil {
		t.Fatal(err)
	}
	if f.localBranch(f.api) || f.localBranch(f.web) || f.exists(f.taskDir()) {
		t.Fatal("retry left local branches or the task directory")
	}
	f.assertRemoteBranches()
}
