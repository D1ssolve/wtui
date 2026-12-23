package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/D1ssolve/wtui/internal/discovery"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/fsutil"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/sln"
	"github.com/D1ssolve/wtui/internal/validation"
)

type override = gitflow.TaskServiceOverride

func readMetadataFile(t *testing.T, dir string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, taskMetadataFileName))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestTaskMetadata_IssueAndServicesPreserveEachOther(t *testing.T) {
	dir := t.TempDir()
	issue := &domain.Issue{Provider: domain.IssueGitHub, Key: "12", URL: "https://github.com/example/api/issues/12"}
	services := map[string]override{"api": {Into: "release/3.5.0", ThenInto: "develop"}}

	if err := writeTaskIssue(dir, issue); err != nil {
		t.Fatal(err)
	}
	if err := updateTaskMetadata(dir, func(md *taskMetadata) { md.Services = services }); err != nil {
		t.Fatal(err)
	}
	second := &domain.Issue{Provider: domain.IssueGitHub, Key: "13", URL: "https://github.com/example/api/issues/13"}
	if err := writeTaskIssue(dir, second); err != nil {
		t.Fatal(err)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(readMetadataFile(t, dir), &raw); err != nil {
		t.Fatal(err)
	}
	wantIssue, _ := json.Marshal(second)
	if !bytes.Equal(raw["issue"], wantIssue) {
		t.Fatalf("issue = %s, want unchanged shape %s", raw["issue"], wantIssue)
	}
	var gotServices map[string]override
	if err := json.Unmarshal(raw["services"], &gotServices); err != nil || !maps.Equal(gotServices, services) {
		t.Fatalf("services = %s (%v), want %+v", raw["services"], err, services)
	}
}

func TestTaskMetadata_CorruptFileIsNotRewritten(t *testing.T) {
	writers := map[string]func(dir string) error{
		"issue writer": func(dir string) error { return writeTaskIssue(dir, &domain.Issue{Key: "1"}) },
		"update":       func(dir string) error { return updateTaskMetadata(dir, func(*taskMetadata) {}) },
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			corrupt := []byte(`{"issue": {`)
			if err := os.WriteFile(filepath.Join(dir, taskMetadataFileName), corrupt, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := write(dir); !errors.Is(err, ErrTaskMetadataCorrupt) {
				t.Fatalf("err = %v, want ErrTaskMetadataCorrupt", err)
			}
			if got := readMetadataFile(t, dir); !bytes.Equal(got, corrupt) {
				t.Fatalf("file = %q, want untouched %q", got, corrupt)
			}
		})
	}
}

func TestTaskMetadata_ReadTaskServiceOverrides(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content *string
		want    map[string]override
		wantErr error
	}{
		{name: "missing file", content: nil},
		{name: "legacy issue only", content: new(`{"issue":null}`)},
		{name: "services", content: new(`{"issue":null,"services":{"api":{"into":"develop"}}}`), want: map[string]override{"api": {Into: "develop"}}},
		{name: "corrupt", content: new(`not json`), wantErr: ErrTaskMetadataCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			m := &manager{cfg: newCloseTestConfig(root, root)}
			if err := os.MkdirAll(m.taskDir("T-1"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.content != nil {
				if err := os.WriteFile(filepath.Join(m.taskDir("T-1"), taskMetadataFileName), []byte(*tc.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := m.readTaskServiceOverrides("T-1")
			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if !maps.Equal(got, tc.want) {
				t.Fatalf("overrides = %+v, want %+v", got, tc.want)
			}
		})
	}
}

const overrideTaskID = "IN-OVR-1"

// overrideEnv is a task with one service svc-a on feature/IN-OVR-1 whose
// feature rule reviews into develop; every listed remote branch exists.
func overrideEnv(t *testing.T) (*manager, *mockForgeClient, map[string]bool) {
	t.Helper()
	remote := map[string]bool{"develop": true, "main": true, "release/3.5.0": true}
	mgr, _, client := reviewCloseEnv(t, overrideTaskID, func(g *mockGitClient) {
		g.remoteBranchExistsFn = func(_, branch string) (bool, error) { return remote[branch], nil }
	})
	client.mrHistoryFn = func(context.Context, string, string) ([]forge.MRInfo, error) { return nil, nil }
	return mgr, client, remote
}

func TestSetServiceFlowOverride_Rows(t *testing.T) {
	const branch = "feature/" + overrideTaskID
	mr := func(state, target string) []forge.MRInfo {
		return []forge.MRInfo{{Number: 4, State: state, SourceBranch: branch, TargetBranch: target}}
	}
	for _, tc := range []struct {
		name    string
		service string
		in      override
		setup   func(*manager, *mockForgeClient, map[string]bool)
		want    override
		wantErr error
	}{
		{name: "accepted", service: "svc-a", in: override{Into: "release/3.5.0", ThenInto: "develop"}, want: override{Into: "release/3.5.0", ThenInto: "develop"}},
		{name: "values are trimmed", service: "svc-a", in: override{Into: " release/3.5.0\t", ThenInto: " develop "}, want: override{Into: "release/3.5.0", ThenInto: "develop"}},
		{name: "unknown service", service: "nope", in: override{Into: "release/3.5.0"}, wantErr: ErrServiceNotFound},
		{name: "whitespace service", service: " ", in: override{Into: "release/3.5.0"}, wantErr: ErrServiceNotFound},
		{name: "blank into", service: "svc-a", in: override{Into: "  "}, wantErr: gitflow.ErrTaskOverrideEmptyInto},
		{name: "then_into equals into", service: "svc-a", in: override{Into: "release/3.5.0", ThenInto: " release/3.5.0"}, wantErr: gitflow.ErrTaskOverrideSameTarget},
		{name: "multi-target rule", service: "svc-a", in: override{Into: "release/3.5.0"}, wantErr: gitflow.ErrTaskOverrideMultiTarget,
			setup: func(m *manager, _ *mockForgeClient, _ map[string]bool) {
				rule := m.flow.BranchTypes[gitflow.BranchTypeFeature]
				rule.ReviewTargets = []string{"main", "develop"}
				m.flow.BranchTypes[gitflow.BranchTypeFeature] = rule
			}},
		{name: "source removed on merge with then_into", service: "svc-a", in: override{Into: "release/3.5.0", ThenInto: "develop"}, wantErr: gitflow.ErrTaskOverrideRemovesSource,
			setup: func(m *manager, _ *mockForgeClient, _ map[string]bool) {
				rule := m.flow.BranchTypes[gitflow.BranchTypeFeature]
				rule.MR.RemoveSourceBranch = true
				m.flow.BranchTypes[gitflow.BranchTypeFeature] = rule
			}},
		{name: "into is the service branch", service: "svc-a", in: override{Into: branch}, wantErr: ErrServiceFlowOverrideTaskBranch,
			setup: func(_ *manager, _ *mockForgeClient, r map[string]bool) { r[branch] = true }},
		{name: "then_into is another task-owned branch", service: "svc-a", in: override{Into: "release/3.5.0", ThenInto: "hotfix/" + overrideTaskID}, wantErr: ErrServiceFlowOverrideTaskBranch,
			setup: func(_ *manager, _ *mockForgeClient, r map[string]bool) { r["hotfix/"+overrideTaskID] = true }},
		{name: "into missing on remote", service: "svc-a", in: override{Into: "release/9.9.9"}, wantErr: ErrRemoteBranchNotFound},
		{name: "then_into missing on remote", service: "svc-a", in: override{Into: "release/3.5.0", ThenInto: "develop"}, wantErr: ErrRemoteBranchNotFound,
			setup: func(_ *manager, _ *mockForgeClient, r map[string]bool) { delete(r, "develop") }},
		{name: "open MR into another target", service: "svc-a", in: override{Into: "release/3.5.0"}, wantErr: ErrServiceFlowOverrideMRConflict,
			setup: func(_ *manager, c *mockForgeClient, _ map[string]bool) {
				c.mrHistoryFn = func(context.Context, string, string) ([]forge.MRInfo, error) { return mr("opened", "develop"), nil }
			}},
		{name: "merged MR into another target", service: "svc-a", in: override{Into: "release/3.5.0"}, wantErr: ErrServiceFlowOverrideMRConflict,
			setup: func(_ *manager, c *mockForgeClient, _ map[string]bool) {
				c.mrHistoryFn = func(context.Context, string, string) ([]forge.MRInfo, error) { return mr("merged", "develop"), nil }
			}},
		{name: "closed MR into another target is ignored", service: "svc-a", in: override{Into: "release/3.5.0"}, want: override{Into: "release/3.5.0"},
			setup: func(_ *manager, c *mockForgeClient, _ map[string]bool) {
				c.mrHistoryFn = func(context.Context, string, string) ([]forge.MRInfo, error) { return mr("closed", "develop"), nil }
			}},
		{name: "open MR into the override target", service: "svc-a", in: override{Into: "release/3.5.0"}, want: override{Into: "release/3.5.0"},
			setup: func(_ *manager, c *mockForgeClient, _ map[string]bool) {
				c.mrHistoryFn = func(context.Context, string, string) ([]forge.MRInfo, error) {
					return mr("opened", "release/3.5.0"), nil
				}
			}},
		{name: "corrupt metadata", service: "svc-a", in: override{Into: "release/3.5.0"}, wantErr: ErrTaskMetadataCorrupt,
			setup: func(m *manager, _ *mockForgeClient, _ map[string]bool) {
				if err := os.WriteFile(filepath.Join(m.taskDir(overrideTaskID), taskMetadataFileName), []byte("{"), 0o644); err != nil {
					panic(err)
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, client, remote := overrideEnv(t)
			if tc.setup != nil {
				tc.setup(mgr, client, remote)
			}
			before, _ := os.ReadFile(filepath.Join(mgr.taskDir(overrideTaskID), taskMetadataFileName))

			err := mgr.SetServiceFlowOverride(t.Context(), overrideTaskID, tc.service, tc.in)

			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				after, _ := os.ReadFile(filepath.Join(mgr.taskDir(overrideTaskID), taskMetadataFileName))
				if !bytes.Equal(before, after) {
					t.Fatalf("rejected Set changed metadata: %q -> %q", before, after)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetServiceFlowOverride: %v", err)
			}
			got, err := mgr.ServiceFlowOverrides(t.Context(), overrideTaskID)
			if err != nil || !maps.Equal(got, map[string]override{"svc-a": tc.want}) {
				t.Fatalf("ServiceFlowOverrides = %+v, %v; want svc-a %+v", got, err, tc.want)
			}
		})
	}
}

func TestServiceFlowOverride_SetPreservesIssueAndClearRemovesKey(t *testing.T) {
	mgr, _, _ := overrideEnv(t)
	dir := mgr.taskDir(overrideTaskID)
	issue := &domain.Issue{Provider: domain.IssueGitLab, Key: "7"}
	if err := writeTaskIssue(dir, issue); err != nil {
		t.Fatal(err)
	}

	if err := mgr.SetServiceFlowOverride(t.Context(), overrideTaskID, "svc-a", override{Into: "release/3.5.0"}); err != nil {
		t.Fatal(err)
	}
	if got := mgr.taskIssue(t.Context(), dir); got == nil || *got != *issue {
		t.Fatalf("issue after Set = %+v, want %+v", got, issue)
	}
	if err := mgr.ClearServiceFlowOverride(t.Context(), overrideTaskID, "svc-a"); err != nil {
		t.Fatal(err)
	}
	got, err := mgr.ServiceFlowOverrides(t.Context(), overrideTaskID)
	if err != nil || got != nil {
		t.Fatalf("overrides after Clear = %+v, %v; want none", got, err)
	}
	if got := mgr.taskIssue(t.Context(), dir); got == nil || *got != *issue {
		t.Fatalf("issue after Clear = %+v, want %+v", got, issue)
	}
	cleared := readMetadataFile(t, dir)
	if err := mgr.ClearServiceFlowOverride(t.Context(), overrideTaskID, "svc-a"); err != nil {
		t.Fatalf("Clear of a missing key: %v", err)
	}
	if again := readMetadataFile(t, dir); !bytes.Equal(again, cleared) {
		t.Fatalf("Clear of a missing key rewrote metadata: %q -> %q", cleared, again)
	}
}

func TestServiceFlowOverride_ClearWithoutMetadataCreatesNoFile(t *testing.T) {
	mgr, _, _ := overrideEnv(t)
	if err := mgr.ClearServiceFlowOverride(t.Context(), overrideTaskID, "svc-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mgr.taskDir(overrideTaskID), taskMetadataFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("metadata stat = %v, want not exist", err)
	}
}

func TestServiceFlowOverride_ReadsMetadataOnEveryCall(t *testing.T) {
	mgr, _, _ := overrideEnv(t)
	if err := mgr.SetServiceFlowOverride(t.Context(), overrideTaskID, "svc-a", override{Into: "release/3.5.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ServiceFlowOverrides(t.Context(), overrideTaskID); err != nil {
		t.Fatal(err)
	}
	external := map[string]override{"svc-a": {Into: "main"}}
	if err := updateTaskMetadata(mgr.taskDir(overrideTaskID), func(md *taskMetadata) { md.Services = external }); err != nil {
		t.Fatal(err)
	}
	got, err := mgr.ServiceFlowOverrides(t.Context(), overrideTaskID)
	if err != nil || !maps.Equal(got, external) {
		t.Fatalf("ServiceFlowOverrides = %+v, %v; want the external write %+v", got, err, external)
	}
}

func TestServiceFlowOverride_ConcurrentSetsLoseNoAcceptedWrite(t *testing.T) {
	mgr, _, _ := overrideEnv(t)
	targets := []string{"release/3.5.0", "main", "develop", "release/3.5.0", "main", "develop", "release/3.5.0", "main"}
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Go(func() {
			errs[i] = mgr.SetServiceFlowOverride(context.Background(), overrideTaskID, "svc-a", override{Into: target})
		})
	}
	wg.Wait()
	accepted := 0
	for _, err := range errs {
		var busy *fsutil.LockedError
		switch {
		case err == nil:
			accepted++
		case !errors.As(err, &busy):
			t.Fatalf("Set error = %v, want success or lock busy", err)
		}
	}
	if accepted == 0 {
		t.Fatal("no concurrent Set was accepted")
	}
	var md taskMetadata
	if err := json.Unmarshal(readMetadataFile(t, mgr.taskDir(overrideTaskID)), &md); err != nil {
		t.Fatalf("metadata is not valid JSON after concurrent Sets: %v", err)
	}
	if !slices.Contains(targets, md.Services["svc-a"].Into) {
		t.Fatalf("services = %+v, want one accepted target", md.Services)
	}
}

func TestServiceFlowOverride_ServiceRemoteBranches(t *testing.T) {
	mgr, _, _ := overrideEnv(t)
	gitMock := mgr.git.(*mockGitClient)
	gitMock.remoteBranchesRes = []string{"develop", "release/3.5.0"}

	got, err := mgr.ServiceRemoteBranches(t.Context(), overrideTaskID, "svc-a")
	if err != nil || !slices.Equal(got, gitMock.remoteBranchesRes) {
		t.Fatalf("ServiceRemoteBranches = %q, %v; want %q", got, err, gitMock.remoteBranchesRes)
	}
	if _, err := mgr.ServiceRemoteBranches(t.Context(), overrideTaskID, "nope"); !errors.Is(err, ErrServiceNotFound) {
		t.Fatalf("unknown service err = %v, want ErrServiceNotFound", err)
	}
}

func TestServiceFlowOverride_RemoveServiceDropsKey(t *testing.T) {
	tasksRoot := t.TempDir()
	const taskID = "TASK-OVR"
	taskDir := filepath.Join(tasksRoot, taskID)
	for _, svc := range []string{"api", "worker"} {
		if err := os.MkdirAll(filepath.Join(taskDir, svc), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	issue := &domain.Issue{Key: "5"}
	if err := writeTaskIssue(taskDir, issue); err != nil {
		t.Fatal(err)
	}
	if err := updateTaskMetadata(taskDir, func(md *taskMetadata) {
		md.Services = map[string]override{"api": {Into: "main"}, "worker": {Into: "develop"}}
	}); err != nil {
		t.Fatal(err)
	}
	gitMock := &mockGitClient{
		commonDirResult:  "/tmp/common",
		removeWorktreeFn: func(_ string, worktreePath string, _ bool) error { return os.RemoveAll(worktreePath) },
	}
	mgr := newRemoveServiceManager(tasksRoot, gitMock, &recordingSlnGenerator{})

	if err := mgr.RemoveService(t.Context(), taskID, "api", false); err != nil {
		t.Fatalf("RemoveService: %v", err)
	}

	var md taskMetadata
	if err := json.Unmarshal(readMetadataFile(t, taskDir), &md); err != nil {
		t.Fatal(err)
	}
	if want := map[string]override{"worker": {Into: "develop"}}; !maps.Equal(md.Services, want) || md.Issue == nil || *md.Issue != *issue {
		t.Fatalf("metadata = %+v issue %+v, want services %+v and the issue kept", md.Services, md.Issue, want)
	}
}

// realGitTask builds task taskID whose service api is a real worktree (on
// feature/<taskID>) of a clone of a real bare origin holding develop and branches.
func realGitTask(t *testing.T, taskID string, branches ...string) (Manager, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	origin, seed := filepath.Join(root, "origin.git"), filepath.Join(root, "seed")
	repo, tasksRoot := filepath.Join(root, "repos", "api"), filepath.Join(root, ".tasks")
	run(root, "init", "--bare", origin)
	run(root, "init", "-b", "develop", seed)
	run(seed, "commit", "--allow-empty", "-m", "init")
	for _, branch := range branches {
		run(seed, "branch", branch)
	}
	run(seed, append([]string{"push", origin, "develop"}, branches...)...)
	run(origin, "symbolic-ref", "HEAD", "refs/heads/develop")
	run(root, "clone", origin, repo)
	if err := os.MkdirAll(filepath.Join(tasksRoot, taskID), 0o755); err != nil {
		t.Fatal(err)
	}
	run(repo, "worktree", "add", "-b", "feature/"+taskID, filepath.Join(tasksRoot, taskID, "api"), "origin/develop")

	cfg := newCloseTestConfig(filepath.Join(root, "repos"), tasksRoot)
	logger := newTestLogger()
	client := git.NewCommandClient(logger)
	flow, err := gitflow.Resolve(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mgr := New(cfg, client, discovery.New(cfg, client, logger), sln.NewManager(&mockDotnetClient{}, logger), validation.NewTaskValidator(client), flow, nil, logger)
	return mgr, filepath.Join(tasksRoot, taskID)
}

func TestServiceFlowOverride_RealGitRejectsBranchMatchingOnlyBySuffix(t *testing.T) {
	const taskID = "QA-8"
	mgr, _ := realGitTask(t, taskID, "archive/release/9.9.9", "release/9.9.8")

	if err := mgr.SetServiceFlowOverride(t.Context(), taskID, "api", override{Into: "release/9.9.9"}); !errors.Is(err, ErrRemoteBranchNotFound) {
		t.Fatalf("Set release/9.9.9 err = %v, want ErrRemoteBranchNotFound", err)
	}
	if err := mgr.SetServiceFlowOverride(t.Context(), taskID, "api", override{Into: "release/9.9.8"}); err != nil {
		t.Fatalf("Set release/9.9.8: %v", err)
	}
}

func TestServiceFlowOverride_RealGitTaskDir(t *testing.T) {
	const taskID = "QA-7"
	mgr, dir := realGitTask(t, taskID, "hotfix/x", "release/3.5.0")
	if err := writeTaskIssue(dir, &domain.Issue{Provider: domain.IssueGitHub, Key: "7", URL: "https://github.com/example/api/issues/7"}); err != nil {
		t.Fatal(err)
	}

	branches, err := mgr.ServiceRemoteBranches(t.Context(), taskID, "api")
	if want := []string{"develop", "hotfix/x", "release/3.5.0"}; err != nil || !slices.Equal(branches, want) {
		t.Fatalf("ServiceRemoteBranches = %q, %v; want %q", branches, err, want)
	}
	if err := mgr.SetServiceFlowOverride(t.Context(), taskID, "api", override{Into: "release/3.5.0", ThenInto: "develop"}); err != nil {
		t.Fatalf("SetServiceFlowOverride: %v", err)
	}
	data := readMetadataFile(t, dir)
	t.Logf("%s bytes after Set: %s", taskMetadataFileName, data)
	var md taskMetadata
	if err := json.Unmarshal(data, &md); err != nil || md.Issue == nil || md.Issue.Key != "7" ||
		!reflect.DeepEqual(md.Services, map[string]override{"api": {Into: "release/3.5.0", ThenInto: "develop"}}) {
		t.Fatalf("metadata = %+v, %v; want the issue and the api override", md, err)
	}
	if err := mgr.SetServiceFlowOverride(t.Context(), taskID, "api", override{Into: "release/9.9.9"}); !errors.Is(err, ErrRemoteBranchNotFound) {
		t.Fatalf("missing branch err = %v, want ErrRemoteBranchNotFound", err)
	}

	corrupt := []byte(`{"issue":`)
	if err := os.WriteFile(filepath.Join(dir, taskMetadataFileName), corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetServiceFlowOverride(t.Context(), taskID, "api", override{Into: "release/3.5.0"}); !errors.Is(err, ErrTaskMetadataCorrupt) {
		t.Fatalf("corrupt err = %v, want ErrTaskMetadataCorrupt", err)
	}
	if got := readMetadataFile(t, dir); !bytes.Equal(got, corrupt) {
		t.Fatalf("corrupt file = %q, want byte-identical %q", got, corrupt)
	}
	t.Logf("corrupt %s left byte-identical: %q", taskMetadataFileName, corrupt)
}
