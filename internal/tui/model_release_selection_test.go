package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
)

type releaseSelectionManager struct {
	*mockManager
	flow      *gitflow.ResolvedGitFlow
	services  map[string][]domain.Service
	overrides map[string]map[string]gitflow.TaskServiceOverride
}

func (r *releaseSelectionManager) TaskFlow(_ context.Context, taskID string) (*gitflow.ResolvedGitFlow, error) {
	types := make(map[string]gitflow.BranchType, len(r.overrides[taskID]))
	for service := range r.overrides[taskID] {
		types[service] = gitflow.BranchTypeFeature
	}
	return r.flow.WithTaskOverrides(r.overrides[taskID], types)
}

func (r *releaseSelectionManager) ListServices(_ context.Context, taskID string) ([]domain.Service, error) {
	return r.services[taskID], nil
}

var spaceKey = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}

func requestReleaseVersions(t *testing.T, m Model, keys ...tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	for _, key := range keys {
		m = feed(m, key)
	}
	updated, request := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if request == nil {
		t.Fatal("Enter did not request the versions of the selection")
	}
	updated, load := updated.(Model).Update(request())
	if load == nil {
		t.Fatal("the model did not start the version load")
	}
	return updated.(Model), load
}

// F1 B6 on both create paths: Enter before the versions of the widened selection arrive reaches
// neither the release confirmation nor the task-merge planning; afterwards the submit carries the
// route of the newly selected task's override.
func TestUpdate_CreateRelease_WidenedSelectionWaitsForItsVersions(t *testing.T) {
	flow, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	services := []domain.Service{{Name: "api"}, {Name: "web"}}
	route := task.ReleaseOverrideSkip{TaskID: "B", Service: "api", Into: "hotfix/x", ThenInto: "release/3.5.0"}
	selection := []string{"A", "B"}
	for _, tc := range []struct {
		name    string
		preview task.ReleasePreview
	}{
		{"release cut from merged tasks", task.ReleasePreview{Rows: []task.ReleasePreviewRow{{ServiceName: "api", Version: "1.2.3"}, {ServiceName: "web", Version: "2.0.0"}}}},
		{"task MRs merged during prepare", taskMergeTestPreview()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &releaseSelectionManager{
				mockManager: &mockManager{releasePreview: tc.preview, proposedVersions: map[string]string{"api": "1.2.3", "web": "2.0.0"}, planTaskMergeResult: taskMergeReadyPlan()},
				flow:        flow,
				services:    map[string][]domain.Service{"A": services, "B": services},
				overrides:   map[string]map[string]gitflow.TaskServiceOverride{"B": {"api": {Into: route.Into, ThenInto: route.ThenInto}}},
			}
			m := sendWindowSize(newTestModel(t, mgr), 120, 40)
			m.modal = modal.NewCreateReleaseDialog([]domain.Task{{ID: "A", Phase: "feature", Services: services}, {ID: "B", Phase: "feature", Services: services}}, 120, 40)

			m, load := requestReleaseVersions(t, m, spaceKey)
			m = feed(m, load())
			m = feed(m, tea.KeyPressMsg{Code: tea.KeyEsc})
			m, load = requestReleaseVersions(t, m, sendKey("j"), spaceKey)

			updated, early := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if early != nil {
				t.Fatalf("Enter before the versions of %v arrived submitted %#v", selection, early())
			}
			m = feed(updated.(Model), load())

			updated, submit := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if submit == nil {
				t.Fatal("Enter after the versions arrived did not submit")
			}
			updated, next := updated.(Model).Update(submit())
			m = updated.(Model)
			if m.pendingReleaseSubmit == nil || !slices.Equal(m.pendingReleaseSubmit.TaskIDs, selection) || !slices.Equal(m.pendingReleaseSubmit.Skipped, []task.ReleaseOverrideSkip{route}) {
				t.Fatalf("pending submit = %+v, want tasks %v with the override route %v", m.pendingReleaseSubmit, selection, route)
			}
			if tc.preview.TaskMergeDuringPrepare {
				findMsgInBatch(t, next)
				if mgr.planTaskMergeCalls != 1 || !slices.Equal(mgr.planTaskMergeParams.TaskIDs, selection) {
					t.Fatalf("task-merge planning ran %d times for %v, want once for %v", mgr.planTaskMergeCalls, mgr.planTaskMergeParams.TaskIDs, selection)
				}
				return
			}
			confirm, ok := m.modal.(*modal.ReleaseExecuteConfirmDialog)
			if !ok {
				t.Fatalf("modal = %T, want the release confirmation", m.modal)
			}
			if view := strings.Join(strings.Fields(stripANSIForModel(confirm.View())), ""); !strings.Contains(view, route.Into) || !strings.Contains(view, route.ThenInto) {
				t.Fatalf("confirmation lacks the override route %v:\n%s", route, stripANSIForModel(confirm.View()))
			}
		})
	}
}

// The submit now waits for the load of the selection, and an open dialog hides the output panel,
// so the dialog itself has to show that the load failed and let the user load again.
func TestUpdate_CreateRelease_FailedVersionLoadShowsInTheDialogAndCanBeRetried(t *testing.T) {
	failure := errors.New("list tags: repository unavailable")
	mgr := &mockManager{proposedVersionErr: failure, proposedVersions: map[string]string{"api": "1.2.3"}}
	m := sendWindowSize(newTestModel(t, mgr), 120, 40)
	m.modal = modal.NewCreateReleaseDialog([]domain.Task{{ID: "A", Phase: "feature", Services: []domain.Service{{Name: "api"}}}}, 120, 40)

	m, load := requestReleaseVersions(t, m, spaceKey)
	loading := m.modal.View()
	m = feed(m, load())
	if reported := m.outputPanel.RecentText(3); !strings.Contains(reported, failure.Error()) {
		t.Fatalf("the failed load must be reported with its diagnostic, output:\n%s", reported)
	}
	if m.modal.View() == loading {
		t.Fatalf("the dialog still looks like it is loading:\n%s", stripANSIForModel(loading))
	}
	updated, submit := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if submit != nil {
		t.Fatalf("Enter after a failed load submitted %#v", submit())
	}

	mgr.proposedVersionErr = nil
	m = feed(updated.(Model), tea.KeyPressMsg{Code: tea.KeyEsc})
	m, load = requestReleaseVersions(t, m)
	m = feed(m, load())
	_, submit = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if submit == nil {
		t.Fatal("Enter after the retried load did not submit")
	}
	if sub, ok := submit().(modal.SubmitCreateReleaseMsg); !ok || sub.Versions["api"] != "1.2.3" {
		t.Fatalf("submit = %#v, want the versions of the retried load", sub)
	}
}
