package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

// Gate probe TestGateCloneRetry: a successful retry of the clone-source read recovers its failure.
func TestFailureRequest_CloneSourceRetryRecovers(t *testing.T) {
	mgr := &mockManager{listServicesErr: errors.New("source lookup failed")}
	assistant := &stepsAssistant{}
	m := taskFailureModelWith(t, mgr, assistant, "A")
	m = runOp(t, m, sendKey("c"))
	if _, r := m.failureRequest(); r.Error != "source lookup failed" || r.Recovered {
		t.Fatalf("first read: %+v", r)
	}
	mgr.listServicesErr, mgr.listServicesResult = nil, []domain.Service{{Name: "api", Branch: "feature/A"}}
	m = runOp(t, m, sendKey("c"))
	if _, ok := m.modal.(*modal.InitDialog); !ok {
		t.Fatalf("retry modal = %T, want the clone dialog", m.modal)
	}
	m = runOp(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.modal != nil {
		t.Fatalf("Esc left %T open", m.modal)
	}
	m, msg := explainSelected(t, m)
	m = feed(m, msg)
	if view := ansi.Strip(m.modal.View()); !assistant.got.Recovered || strings.Contains(view, "remote add") {
		t.Fatalf("request = %+v, view:\n%s", assistant.got, view)
	}
}

type orderedReads struct {
	*mockManager
	started, release chan struct{}
	olderFails       bool
	calls            int
}

func (g *orderedReads) ListServices(ctx context.Context, _ string) ([]domain.Service, error) {
	g.calls++
	older := g.calls == 1
	if older {
		close(g.started)
		select {
		case <-g.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if older == g.olderFails {
		return nil, errors.New(map[bool]string{true: "obsolete failure", false: "current failure"}[older])
	}
	return []domain.Service{{Name: "api", Branch: "feature/A"}}, nil
}

// Gate probe TestGateSelectionEnter: Enter during the initial service read issues a newer read;
// the late answer of the initial read must neither replace nor recover the newer result.
func TestFailureRequest_LateInitialServiceReadAfterEnterIsIgnored(t *testing.T) {
	for _, tt := range []struct {
		name       string
		olderFails bool
		wantError  string
	}{
		{"older read fails late", true, ""},
		{"newer read fails, older succeeds late", false, "current failure"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mgr := &orderedReads{mockManager: &mockManager{}, started: make(chan struct{}), release: make(chan struct{}), olderFails: tt.olderFails}
			assistant := &stepsAssistant{}
			m := taskFailureModelWith(t, mgr, assistant, "A")
			updated, cmd := m.Update(TasksLoadedMsg{Tasks: []domain.Task{{ID: "A"}}})
			m = updated.(Model)
			selection := cmd().(tea.BatchMsg)
			m = feed(m, selection[1]())
			late := make(chan tea.Msg, 1)
			go func() { late <- selection[0]() }()
			<-mgr.started
			updated, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			m = updated.(Model)
			updated, newer := m.Update(cmd().(panels.FocusServicesMsg))
			m = updated.(Model)
			m = feed(m, newer())
			close(mgr.release)
			m = feed(m, <-late)
			explainSelected(t, m)
			if got := assistant.got; got.Error != tt.wantError || got.Recovered {
				t.Fatalf("request = %+v, want error %q and no recovery", got, tt.wantError)
			}
			if tt.olderFails && len(m.servicesPanel.Services()) != 1 {
				t.Fatal("the late failed read must not replace the newer services")
			}
		})
	}
}

type partialAdds struct {
	*mockManager
	added map[string]bool
	calls int
}

func (g *partialAdds) Add(_ context.Context, p task.AddParams) (task.PartialFailureResult, error) {
	g.calls++
	r := task.PartialFailureResult{TaskID: p.TaskID, Operation: "add", RequestedCount: len(p.Services)}
	for _, s := range p.Services {
		if s == "api" && g.calls == 1 {
			r.FailedServices = append(r.FailedServices, task.FailedService{Name: s, Cause: errors.New("api unavailable")})
			continue
		}
		g.added[s] = true
		r.SucceededServices = append(r.SucceededServices, s)
	}
	if len(r.FailedServices) > 0 {
		r.Retryable = true
		return r, &task.ErrPartialFailure{Result: r}
	}
	return task.PartialFailureResult{}, nil
}

// Gate probe TestGateAddRetry: only adding the failed service recovers a partial add.
func TestFailureRequest_PartialAddRecoversOnlyWhenTheFailedServiceIsAdded(t *testing.T) {
	for _, tt := range []struct {
		retry     string
		recovered bool
	}{
		{"web", false},
		{"api", true},
	} {
		t.Run(tt.retry, func(t *testing.T) {
			mgr := &partialAdds{mockManager: &mockManager{}, added: map[string]bool{}}
			assistant := &stepsAssistant{}
			m := taskFailureModelWith(t, mgr, assistant, "A")
			m = runOp(t, m, modal.SubmitAddMsg{TaskID: "A", Services: []string{"worker", "api"}})
			if _, r := m.failureRequest(); !strings.Contains(r.Error, "api unavailable") || r.Recovered || mgr.added["api"] || !mgr.added["worker"] {
				t.Fatalf("first add: %+v added=%v", r, mgr.added)
			}
			m = runOp(t, m, modal.SubmitAddMsg{TaskID: "A", Services: []string{tt.retry}})
			m, msg := explainSelected(t, m)
			m = feed(m, msg)
			view := ansi.Strip(m.modal.View())
			if assistant.got.Recovered != tt.recovered || strings.Contains(view, "remote add") == tt.recovered {
				t.Fatalf("retry %s: request = %+v, view:\n%s", tt.retry, assistant.got, view)
			}
		})
	}
}
