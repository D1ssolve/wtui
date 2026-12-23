package task

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

// Only forge identification is synthetic. Fetch and merge still use the local bare origin.
type taskFixtureGit struct{ git.Client }

func (taskFixtureGit) RemoteURL(_ context.Context, path, _ string) (string, error) {
	return "git@gitlab.com:group/" + filepath.Base(path) + ".git", nil
}

type taskFixtureForge struct{ mockForgeClient }

func (*taskFixtureForge) MRReadiness(_ context.Context, branch, _, path string) (forge.MRReadiness, error) {
	target := "develop"
	if filepath.Base(path) == "api" {
		target = "hotfix/x"
	}
	return forge.MRReadiness{Number: 1, SourceBranch: branch, TargetBranch: target, Ready: true, State: "open"}, nil
}

func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func layeredTask(t *testing.T) *manager {
	t.Helper()
	t.Setenv("GIT_MASTER", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_AUTHOR_NAME", "fixture")
	t.Setenv("GIT_AUTHOR_EMAIL", "fixture@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "fixture")
	t.Setenv("GIT_COMMITTER_EMAIL", "fixture@example.invalid")
	mgr, dir := realGitTask(t, "X", "hotfix/x")
	m := mgr.(*manager)
	// Git reports physical worktree paths (notably /private/var on macOS).
	physical, err := filepath.EvalSymlinks(m.cfg.TasksRoot)
	if err != nil {
		t.Fatal(err)
	}
	m.cfg.TasksRoot = physical
	root := filepath.Dir(m.cfg.TasksRoot)
	for _, name := range []string{"web", "worker"} {
		repo := filepath.Join(root, "repos", name)
		fixtureGit(t, root, "clone", filepath.Join(root, "origin.git"), repo)
		fixtureGit(t, repo, "worktree", "add", "-b", "feature/X", filepath.Join(dir, name), "origin/develop")
	}
	for _, name := range []string{"api", "web", "worker"} {
		fixtureGit(t, filepath.Join(dir, name), "commit", "--allow-empty", "-m", name)
	}
	seed := filepath.Join(root, "seed")
	for _, branch := range []string{"develop", "hotfix/x"} {
		fixtureGit(t, seed, "checkout", branch)
		fixtureGit(t, seed, "commit", "--allow-empty", "-m", branch)
		fixtureGit(t, seed, "push", filepath.Join(root, "origin.git"), branch)
	}
	services, err := m.ListServices(t.Context(), "X")
	if err != nil || len(services) != 3 {
		t.Fatalf("fixture services: %+v, %v", services, err)
	}
	for _, svc := range services {
		if svc.Branch != "feature/X" {
			t.Fatalf("%s branch = %q", svc.Name, svc.Branch)
		}
	}
	m.git = taskFixtureGit{m.git}
	m.forgeClients = map[forge.ForgeProvider]forge.ForgeClient{forge.ForgeProviderGitLab: &taskFixtureForge{}}
	return m
}

func TestTaskOverride_CorruptMetadata(t *testing.T) {
	m, g, f := reviewCloseEnv(t, "X", nil)
	if err := os.WriteFile(filepath.Join(m.taskDir("X"), taskMetadataFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	pipelines := 0
	f.triggerPipelineFn = func(context.Context, forge.TriggerPipelineParams) error { pipelines++; return nil }
	_, err := m.PlanCloseTask(t.Context(), "X")
	writes := len(g.fetchCalls) + len(g.mergeCalls) + len(g.pushCalls) + len(g.checkoutCalls) + g.createTagCalls + g.pushTagCalls
	if !errors.Is(err, ErrTaskMetadataCorrupt) || writes != 0 || *f.createdCount != 0 || pipelines != 0 {
		t.Fatalf("err=%v git=%d MRs=%d pipelines=%d", err, writes, *f.createdCount, pipelines)
	}
	t.Logf("%v; git=%d MRs=%d pipelines=%d", err, writes, *f.createdCount, pipelines)
}

func TestTaskOverride_Sync(t *testing.T) {
	for _, tc := range []struct {
		name           string
		single, global bool
	}{
		{"SyncTask", false, false}, {"SyncService", true, false},
		{"SyncTaskGlobal", false, true}, {"SyncServiceGlobal", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := layeredTask(t)
			ctx := t.Context()
			if tc.global {
				flow, err := gitflow.ParseWorkflowYAML(`workflow: {extends: git-flow, services: {api: {task_types: {feature: {close: [{review: {into: staging}}]}}}}}`)
				if err != nil {
					t.Fatal(err)
				}
				m.flow = flow
			}
			if err := m.SetServiceFlowOverride(ctx, "X", "api", override{Into: "hotfix/x"}); err != nil {
				t.Fatal(err)
			}
			output := make(chan string, 64)
			var err error
			if tc.single {
				err = m.SyncService(ctx, "X", "api", SyncStrategyMerge, output)
			} else {
				err = m.SyncTask(ctx, "X", SyncStrategyMerge, output)
			}
			close(output)
			for msg := range output {
				t.Log(msg)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"api", "web", "worker"} {
				if tc.single && name != "api" {
					continue
				}
				dir := filepath.Join(m.taskDir("X"), name)
				for _, branch := range []string{"hotfix/x", "develop"} {
					sha := fixtureGit(t, dir, "rev-parse", "origin/"+branch)
					got, err := m.git.IsAncestor(ctx, dir, sha, "HEAD")
					want := (name == "api") == (branch == "hotfix/x")
					t.Logf("%s origin/%s %s in HEAD=%t", name, branch, sha, got)
					if err != nil || got != want {
						t.Errorf("%s %s: ancestor=%t, %v, want %t", name, branch, got, err, want)
					}
				}
			}
		})
	}
}

func TestForTask_NoOverridesReusesManager(t *testing.T) {
	m, _, _ := overrideEnv(t)
	ctx := t.Context()
	if got, err := m.forTask(ctx, overrideTaskID); err != nil || got != m {
		t.Fatalf("manager = %p, want %p, err=%v", got, m, err)
	}
	if err := m.SetServiceFlowOverride(ctx, overrideTaskID, "svc-a", override{Into: "main"}); err != nil {
		t.Fatal(err)
	}
	flow, err := m.TaskFlow(ctx, overrideTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := flow.TaskOverride("svc-a"); !ok || got.Into != "main" {
		t.Fatalf("override = %+v, %t", got, ok)
	}
	if _, ok := m.flow.TaskOverride("svc-a"); ok {
		t.Fatal("task override leaked into shared flow")
	}
}

func TestTaskOverride_Routes(t *testing.T) {
	m := layeredTask(t)
	ctx := t.Context()
	plan := func() ClosePlan {
		t.Helper()
		p, err := m.PlanCloseTask(ctx, "X")
		if err != nil || p.HotfixReview || len(p.Services) != 3 {
			t.Fatalf("plan: %+v, %v", p, err)
		}
		return p
	}
	base := plan()
	legacy := base
	legacy.Fingerprint = ""
	golden := digest(struct {
		Plan                        ClosePlan
		PushSource, ContinueOnError bool
	}{legacy, m.cfg.Close.PushSourceBeforeReview, m.cfg.Close.ContinueOnError})
	if base.Fingerprint != golden {
		t.Fatalf("legacy digest %s, got %s", golden, base.Fingerprint)
	}
	if err := m.SetServiceFlowOverride(ctx, "X", "api", override{Into: "develop"}); err != nil {
		t.Fatal(err)
	}
	same := plan()
	if same.Fingerprint == base.Fingerprint {
		t.Error("explicit default reused the original fingerprint")
	}
	if _, err := m.CloseTask(ctx, CloseTaskParams{TaskID: "X", Fingerprint: base.Fingerprint, DryRun: true}); !errors.Is(err, errClosePlanChanged) {
		t.Errorf("stale confirmation: %v", err)
	}
	if err := m.ClearServiceFlowOverride(ctx, "X", "api"); err != nil {
		t.Fatal(err)
	}
	if got := plan().Fingerprint; got != golden || got == same.Fingerprint {
		t.Errorf("cleared digest %s, legacy %s, explicit %s", got, golden, same.Fingerprint)
	}
	if err := m.SetServiceFlowOverride(ctx, "X", "api", override{Into: "hotfix/x"}); err != nil {
		t.Fatal(err)
	}
	changed := plan()
	if changed.Fingerprint == same.Fingerprint {
		t.Error("redirect did not invalidate the plan")
	}
	workflow, err := m.TaskWorkflow(ctx, "X")
	if err != nil || len(workflow.Services) != 3 {
		t.Fatalf("workflow: %+v, %v", workflow, err)
	}
	inspection, err := m.InspectTaskMerge(ctx, "X")
	if err != nil || len(inspection.Services) != 3 {
		t.Fatalf("inspection: %+v, %v", inspection, err)
	}
	g := metadataGenerator{tasks: m, reader: metadataReader{}, flow: m.flow}
	request, err := g.collect(ctx, MetadataRequest{Purpose: ai.PurposeMR, TaskIDs: []string{"X"}})
	if err != nil || len(request.Services) != 3 {
		t.Fatalf("metadata: %+v, %v", request, err)
	}
	prune, err := m.ScanPrunableTasks(ctx)
	if err != nil || len(prune) != 1 || len(prune[0].Services) != 3 {
		t.Fatalf("prune: %+v, %v", prune, err)
	}
	for i, name := range []string{"api", "web", "worker"} {
		want := "develop"
		if name == "api" {
			want = "hotfix/x"
		}
		svc, row, mr := changed.Services[i], workflow.Services[i], inspection.Services[i]
		meta, candidate := request.Services[i], prune[0].Services[i]
		if svc.ServiceName != name || !slices.Equal(svc.ReviewTargets, []string{want}) || svc.ForgePlan == nil || svc.ForgePlan.TargetBranch != want ||
			row.ServiceName != name || row.Status != "ready" || mr.ServiceName != name || mr.Status != "ready" || mr.MR.TargetBranch != want ||
			meta.Name != name || meta.TargetBranch != want || candidate.ServiceName != name || candidate.MergeTarget != "refs/remotes/origin/"+want {
			t.Errorf("%s want %s: plan=%+v workflow=%+v inspection=%+v metadata=%+v prune=%+v", name, want, svc, row, mr, meta, candidate)
		}
		t.Logf("%s: plan=%v workflow=%s inspection=%s metadata=%s prune=%s", name, svc.ReviewTargets, row.Status, mr.Status, meta.TargetBranch, candidate.MergeTarget)
	}
}
