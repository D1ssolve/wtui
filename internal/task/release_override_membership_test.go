package task

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

const rtoOtherTask = "ITPR-900"

// writeMembershipManifest records release rtoRelease with the given status that
// takes services (each with one feature branch of taskID) and is prepared.
func (f *releaseOverrideFixture) writeMembershipManifest(status domain.ReleaseStatus, taskID string, services ...string) domain.Release {
	f.t.Helper()
	dir := filepath.Join(f.m.releasesRootDir(), rtoRelease)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	prepared := time.Now().UTC()
	release := domain.Release{ManifestVersion: releaseManifestVersion, ID: rtoRelease, Dir: dir, Status: status, PreparedAt: &prepared, FlowFingerprint: f.m.releaseFingerprint(), TaskIDs: []string{taskID},
		Tasks: []domain.ReleaseTaskRef{{TaskID: taskID, TaskDir: f.m.taskDir(taskID), Phase: string(gitflow.BranchTypeFeature), ServiceNames: services}}}
	repos := map[string]string{"api": f.api, "web": f.web}
	for _, name := range services {
		release.Services = append(release.Services, domain.ReleaseService{Name: name, RepoPath: repos[name], IntegrationBranch: f.m.flow.IntegrationBranch, ReleaseBranch: releaseBranchName(f.m.flow, "1.0.0"), Version: "1.0.0", Tag: "v1.0.0", Status: status,
			FeatureBranches: []domain.ReleaseFeatureBranch{{TaskID: taskID, ServiceName: name, Branch: "feature/" + taskID, WorktreePath: filepath.Join(f.m.taskDir(taskID), name)}}})
	}
	data, err := json.Marshal(release)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, releaseManifestFileName), data, 0o600); err != nil {
		f.t.Fatal(err)
	}
	return release
}

func (f *releaseOverrideFixture) apiOverride() override {
	f.t.Helper()
	overrides, err := f.m.ServiceFlowOverrides(f.t.Context(), rtoTask)
	if err != nil {
		f.t.Fatal(err)
	}
	return overrides["api"]
}

func TestSetServiceFlowOverride_ActiveReleaseMembership(t *testing.T) {
	retarget := override{Into: rtoInto}
	tests := []struct {
		name     string
		setup    func(f *releaseOverrideFixture)
		wantErr  error
		wantKept bool
	}{
		{name: "prepared release takes the service", setup: func(f *releaseOverrideFixture) {
			f.writeMembershipManifest(domain.ReleaseStatusPrepared, rtoTask, "api", "web")
		}, wantErr: ErrServiceFlowOverrideActiveRelease, wantKept: true},
		{name: "draft release takes the service", setup: func(f *releaseOverrideFixture) {
			f.writeMembershipManifest(domain.ReleaseStatusDraft, rtoTask, "api")
		}, wantErr: ErrServiceFlowOverrideActiveRelease, wantKept: true},
		{name: "released release", setup: func(f *releaseOverrideFixture) {
			f.writeMembershipManifest(domain.ReleaseStatusReleased, rtoTask, "api", "web")
		}},
		{name: "rejected release", setup: func(f *releaseOverrideFixture) {
			f.writeMembershipManifest(domain.ReleaseStatusRejected, rtoTask, "api")
		}},
		{name: "release removed", setup: func(f *releaseOverrideFixture) {
			r := f.writeMembershipManifest(domain.ReleaseStatusPrepared, rtoTask, "api")
			if err := os.RemoveAll(r.Dir); err != nil {
				f.t.Fatal(err)
			}
		}},
		{name: "active release takes only another service", setup: func(f *releaseOverrideFixture) {
			f.writeMembershipManifest(domain.ReleaseStatusPrepared, rtoTask, "web")
		}},
		{name: "active release takes the service of another task", setup: func(f *releaseOverrideFixture) {
			f.writeMembershipManifest(domain.ReleaseStatusPrepared, rtoOtherTask, "api")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newReleaseOverrideFixture(t)
			before := f.apiOverride()
			tt.setup(f)
			err := f.m.SetServiceFlowOverride(t.Context(), rtoTask, "api", retarget)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			want := retarget
			if tt.wantKept {
				want = before
			}
			if got := f.apiOverride(); got != want {
				t.Fatalf("api override = %+v, want %+v", got, want)
			}
		})
	}
}

func TestReleaseTaskMergePlan_OverrideAfterMembershipReportsOverride(t *testing.T) {
	f := newReleaseOverrideFixture(t)
	// The release took api before the override existed.
	release := f.writeMembershipManifest(domain.ReleaseStatusAwaitingTaskMerge, rtoTask, "api")
	_, err := f.m.planReleaseTaskMerges(t.Context(), releasePlanFromRelease(release))
	if !errors.Is(err, ErrReleaseTaskOverridden) {
		t.Fatalf("err = %v, want ErrReleaseTaskOverridden", err)
	}
}

func TestPlanReleaseTaskAdd_TaskOverrides(t *testing.T) {
	webSkip := ReleaseOverrideSkip{TaskID: rtoTask, Service: "web", Into: rtoInto}
	tests := []struct {
		name         string
		overrideWeb  bool
		wantErr      error
		wantServices []string
		wantSkipped  []ReleaseOverrideSkip
	}{
		{name: "mixed task adds the rest", wantServices: []string{"web"}, wantSkipped: []ReleaseOverrideSkip{apiSkip}},
		{name: "all services overridden", overrideWeb: true, wantErr: ErrReleaseTasksAllOverridden, wantSkipped: []ReleaseOverrideSkip{apiSkip, webSkip}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newReleaseOverrideFixture(t)
			f.run(f.worktree("web"), "push", "origin", "HEAD:refs/heads/"+rtoInto, "HEAD:refs/heads/"+releaseBranchName(f.m.flow, "1.0.0"))
			f.run(f.web, "fetch", "origin")
			if tt.overrideWeb {
				if err := f.m.SetServiceFlowOverride(t.Context(), rtoTask, "web", override{Into: rtoInto}); err != nil {
					t.Fatal(err)
				}
			}
			f.writeMembershipManifest(domain.ReleaseStatusPrepared, rtoOtherTask, "web")
			plan, err := f.m.PlanReleaseTaskAdd(t.Context(), rtoRelease, []string{rtoTask})
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			var services []string
			for _, s := range plan.Services {
				services = append(services, s.ServiceName)
			}
			if !slices.Equal(services, tt.wantServices) {
				t.Fatalf("services = %v, want %v", services, tt.wantServices)
			}
			if !slices.Equal(plan.Skipped, tt.wantSkipped) {
				t.Fatalf("skipped = %+v, want %+v", plan.Skipped, tt.wantSkipped)
			}
		})
	}
}
