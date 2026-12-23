package panels

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
)

func makeServices(taskID string, names ...string) (string, []domain.Service) {
	svcs := make([]domain.Service, len(names))
	for i, n := range names {
		svcs[i] = domain.Service{
			Name:         n,
			Branch:       "feature/" + taskID,
			BaseBranch:   "main",
			WorktreePath: "/tmp/.tasks/" + taskID + "/" + n,
		}
	}
	return taskID, svcs
}

func TestServicesPanel_New_EmptyByDefault(t *testing.T) {
	p := NewServicesPanel(60, 20)
	if p.taskID != "" {
		t.Errorf("expected empty taskID, got %q", p.taskID)
	}
	if len(p.list.Items()) != 0 {
		t.Errorf("expected 0 items, got %d", len(p.list.Items()))
	}
	if p.focused {
		t.Error("expected unfocused by default")
	}
}

func TestServicesPanel_SetServices_PopulatesList(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge", "reporting")
	p.SetServices(tid, svcs)

	if p.taskID != "IN-001" {
		t.Errorf("expected taskID=IN-001, got %q", p.taskID)
	}
	if got := len(p.list.Items()); got != 3 {
		t.Errorf("expected 3 items, got %d", got)
	}
}

func TestServicesPanel_SetServices_ClearsOnEmpty(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)

	p.SetServices("IN-001", nil)
	if len(p.list.Items()) != 0 {
		t.Error("SetServices with nil should clear the list")
	}
}

func TestServicesPanel_SetSize(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetSize(100, 30)
	if p.width != 100 || p.height != 30 {
		t.Errorf("SetSize: expected 100×30, got %d×%d", p.width, p.height)
	}
}

func TestServicesPanel_SetFocused(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetFocused(true)
	if !p.focused {
		t.Error("SetFocused(true) should set focused")
	}
	p.SetFocused(false)
	if p.focused {
		t.Error("SetFocused(false) should clear focused")
	}
}

func TestServicesPanel_KeyA_EmitsOpenAddServiceMsg(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	_, cmd := p.Update(sendKey("a"))
	if cmd == nil {
		t.Fatal("a key should return a cmd")
	}
	msg := cmd()
	got, ok := msg.(OpenAddServiceMsg)
	if !ok {
		t.Fatalf("expected OpenAddServiceMsg, got %T", msg)
	}
	if got.TaskID != "IN-001" {
		t.Errorf("expected TaskID=IN-001, got %s", got.TaskID)
	}
	if len(got.ExistingServices) != 2 {
		t.Errorf("expected 2 existing services, got %d", len(got.ExistingServices))
	}
	if got.ExistingServices[0] != "collection" || got.ExistingServices[1] != "databridge" {
		t.Errorf("expected ExistingServices=[collection, databridge], got %v", got.ExistingServices)
	}
}

func TestServicesPanel_KeyV_EmitsValidateTaskMsg(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	_, cmd := p.Update(sendKey("v"))
	if cmd == nil {
		t.Fatal("v key should return a cmd")
	}
	msg := cmd()
	got, ok := msg.(ValidateTaskMsg)
	if !ok {
		t.Fatalf("expected ValidateTaskMsg, got %T", msg)
	}
	if got.TaskID != "IN-001" {
		t.Fatalf("TaskID=%q, want IN-001", got.TaskID)
	}
}

func TestServicesPanel_KeyM_EmitsOpenForgeMenuMsg(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	_, cmd := p.Update(sendKey("m"))
	if cmd == nil {
		t.Fatal("m key should return a cmd")
	}
	msg := cmd()
	got, ok := msg.(OpenForgeMenuMsg)
	if !ok {
		t.Fatalf("expected OpenForgeMenuMsg, got %T", msg)
	}
	if got.TaskID != "IN-001" || got.ServiceName != "collection" {
		t.Fatalf("unexpected payload: %+v", got)
	}
	if got.Provider != forge.ForgeProviderUnknown {
		t.Fatalf("Provider=%q, want unknown", got.Provider)
	}
}

func TestServicesPanel_KeyW_EmitsOpenServiceFlowDialogMsg(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetFocused(true)
	if _, cmd := p.Update(sendKey("w")); cmd != nil {
		t.Fatalf("w without a service emitted %T", cmd())
	}

	p.SetServices("IN-001", []domain.Service{{Name: "collection", Branch: "feature/IN-001"}, {Name: "databridge", Branch: "feature/IN-001-v2"}})
	p, _ = p.Update(sendKey("j"))
	_, cmd := p.Update(sendKey("w"))
	if cmd == nil {
		t.Fatal("w on a service must ask for its flow dialog")
	}
	want := OpenServiceFlowDialogMsg{TaskID: "IN-001", ServiceName: "databridge", BranchName: "feature/IN-001-v2"}
	if got, ok := cmd().(OpenServiceFlowDialogMsg); !ok || got != want {
		t.Fatalf("w emitted %#v, want %#v", cmd(), want)
	}
}

func TestServicesPanel_View_ServiceFlowDetailOnlyOnFollowUpRows(t *testing.T) {
	const detail = "hotfix/x -> release/3.5.0"
	tests := []struct {
		status     string
		wantDetail bool
	}{
		{status: "follow-up needed", wantDetail: true},
		{status: "waiting for follow-up MR !12", wantDetail: true},
		{status: "waiting"},
		{status: "blocked"},
		{status: "merged"},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			p := NewServicesPanel(140, 20)
			p.SetServices("IN-001", []domain.Service{{Name: "collection", Branch: "feature/IN-001"}})
			p.SetWorkflow(&domain.WorkflowSummary{Services: []domain.ServiceWorkflow{{ServiceName: "collection", Status: tt.status, Detail: detail}}})

			view := stripAnsi(p.View())
			if !strings.Contains(view, tt.status) || strings.Contains(view, detail) != tt.wantDetail {
				t.Fatalf("status %q: detail shown = %t, want %t:\n%s", tt.status, strings.Contains(view, detail), tt.wantDetail, view)
			}
			if !strings.Contains(view, "feature/IN-001") || !strings.Contains(view, "Path:") {
				t.Fatalf("a wide card must keep its branch and path:\n%s", view)
			}
		})
	}
}

func TestServicesPanel_View_ServiceFlowStatusIsNeverCut(t *testing.T) {
	tests := []struct {
		name    string
		service domain.Service
		status  string
		detail  string
		active  bool
	}{
		{name: "long status", service: domain.Service{Name: "mxagreementservice", Branch: "feature/ITPR-804"}, status: "waiting for follow-up MR !12", detail: "hotfix/3.4.6-agreement-event-key -> release/3.5.0"},
		{name: "long name with a short status", service: domain.Service{Name: "a-service-with-a-very-long-name", Branch: "feature/ITPR-804"}, status: "blocked"},
		{name: "modified worktree", service: domain.Service{Name: "mxagreementservice", Branch: "feature/ITPR-804", IsDirty: true}, status: "follow-up needed", detail: "hotfix/x -> release/3.5.0"},
		{name: "operation in progress", service: domain.Service{Name: "mxagreementservice", Branch: "feature/ITPR-804"}, status: "follow-up needed", detail: "hotfix/x -> release/3.5.0", active: true},
	}
	const paneWidthAt80Columns = 53
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewServicesPanel(paneWidthAt80Columns, 12)
			p.SetServices("ITPR-804", []domain.Service{tt.service})
			p.SetWorkflow(&domain.WorkflowSummary{Services: []domain.ServiceWorkflow{{ServiceName: tt.service.Name, Status: tt.status, Detail: tt.detail}}})
			if tt.active {
				op := NewOperationProgress("ITPR-804", "PUSH")
				op.ApplyLine("[" + tt.service.Name + "] pushing...")
				p.SetOperationProgress(op)
			}

			pane := p.View()
			view := stripAnsi(pane)
			if !strings.Contains(view, tt.status) || !strings.Contains(view, tt.service.Name) {
				t.Fatalf("the card must keep the whole status and name:\n%s", view)
			}
			if tt.active && !strings.Contains(view, "pushing") {
				t.Fatalf("the card must keep the live operation phase:\n%s", view)
			}
			for i, line := range strings.Split(pane, "\n") {
				if got := lipgloss.Width(line); got > paneWidthAt80Columns {
					t.Errorf("line %d width = %d, want <= %d:\n%s", i, got, paneWidthAt80Columns, view)
				}
			}
		})
	}
}

func TestServicesPanel_Refresh_KeepsCursorOnTheSameServiceOfOneTask(t *testing.T) {
	services := []domain.Service{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	tests := []struct {
		name    string
		refresh func(*ServicesPanel)
		want    string
	}{
		{name: "workflow arrives", refresh: func(p *ServicesPanel) { p.SetWorkflow(&domain.WorkflowSummary{}) }, want: "b"},
		{name: "same task reloads", refresh: func(p *ServicesPanel) { p.SetServices("IN-001", services) }, want: "b"},
		{name: "same task reloads in another order", refresh: func(p *ServicesPanel) {
			p.SetServices("IN-001", []domain.Service{{Name: "b"}, {Name: "c"}, {Name: "a"}})
		}, want: "b"},
		{name: "selected service is gone", refresh: func(p *ServicesPanel) { p.SetServices("IN-001", services[:1]) }, want: "a"},
		{name: "another task with the same service names", refresh: func(p *ServicesPanel) { p.SetServices("IN-002", services) }, want: "a"},
		{name: "cleared and loaded again", refresh: func(p *ServicesPanel) {
			p.SetServices("", nil)
			p.SetServices("IN-001", services)
		}, want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewServicesPanel(60, 20)
			p.SetServices("IN-001", services)
			p.SetFocused(true)
			p, _ = p.Update(sendKey("j"))

			tt.refresh(&p)
			if selected := p.SelectedService(); selected == nil || selected.Name != tt.want {
				t.Fatalf("selected = %+v, want %q", selected, tt.want)
			}
		})
	}
}

func TestServicesPanel_KeyP_DoesNothing(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	_, cmd := p.Update(sendKey("p"))
	if cmd != nil {
		t.Fatal("p must not emit direct pipeline command")
	}
}

func TestServicesPanel_DirectGitKeysDoNothing(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	for _, key := range []string{"P", "s", "ctrl+s", "ctrl+u"} {
		_, cmd := p.Update(sendKey(key))
		if cmd != nil {
			t.Fatalf("%s emitted direct Git command: %T", key, cmd())
		}
	}
}

func TestServicesPanel_KeyEnter_WhenLazygitAvailable_EmitsOpenLazygitServiceMsg(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetLazygitAvailable(true)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	svcs[0].Stale = true
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter key should return a cmd when lazygit is available")
	}

	msg := cmd()
	got, ok := msg.(OpenLazygitServiceMsg)
	if !ok {
		t.Fatalf("expected OpenLazygitServiceMsg, got %T", msg)
	}
	if got.TaskID != "IN-001" {
		t.Errorf("TaskID = %q, want IN-001", got.TaskID)
	}
	if got.ServiceName != "collection" {
		t.Errorf("ServiceName = %q, want collection", got.ServiceName)
	}
	if got.WorktreePath != "/tmp/.tasks/IN-001/collection" {
		t.Errorf("WorktreePath = %q, want /tmp/.tasks/IN-001/collection", got.WorktreePath)
	}
	if !got.Stale {
		t.Error("Stale = false, want true")
	}
}

func TestServicesPanel_KeyEnter_WhenLazygitAvailableNoServiceSelected_EmitsNoSelectionMessage(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetLazygitAvailable(true)
	p.SetServices("IN-001", nil)
	p.SetFocused(true)

	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter key should return a cmd when lazygit is available but no service is selected")
	}

	msg := cmd()
	got, ok := msg.(OpenLazygitServiceMsg)
	if !ok {
		t.Fatalf("expected OpenLazygitServiceMsg, got %T", msg)
	}
	if got.TaskID != "IN-001" {
		t.Errorf("TaskID = %q, want IN-001", got.TaskID)
	}
	if got.ServiceName != "" {
		t.Errorf("ServiceName = %q, want empty", got.ServiceName)
	}
	if got.WorktreePath != "" {
		t.Errorf("WorktreePath = %q, want empty", got.WorktreePath)
	}
}

func TestServicesPanel_KeyEnter_WhenLazygitUnavailable_EmitsNoLazygitMessage(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		return
	}
	if _, ok := cmd().(OpenLazygitServiceMsg); ok {
		t.Fatal("g key emitted OpenLazygitServiceMsg when lazygit unavailable")
	}
}

func TestServicesPanel_KeyEnter_FilterMode_DoesNotEmitLazygitMessage(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetLazygitAvailable(true)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)
	p.SetFocused(true)
	p, _ = p.Update(sendKey("f"))

	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		return
	}
	if _, ok := cmd().(OpenLazygitServiceMsg); ok {
		t.Fatal("filter mode g emitted OpenLazygitServiceMsg")
	}
}

func TestServicesPanel_KeyEsc_EmitsFocusTasksMsg(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetFocused(true)

	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("Esc should return a cmd")
	}
	msg := cmd()
	if _, ok := msg.(FocusTasksMsg); !ok {
		t.Fatalf("expected FocusTasksMsg, got %T", msg)
	}
}

func TestServicesPanel_KeyJ_MovesDown(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	initial := p.list.Index()
	p, _ = p.Update(sendKey("j"))
	if p.list.Index() == initial && len(p.list.Items()) > 1 {
		t.Error("j key should move cursor down")
	}
}

func TestServicesPanel_KeyK_MovesUp(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	p.SetServices(tid, svcs)
	p.SetFocused(true)
	p.list.Select(1)

	p, _ = p.Update(sendKey("k"))
	if p.list.Index() == 1 {
		t.Error("k key should move cursor up")
	}
}

func TestServicesPanel_Unfocused_EscNoOp(t *testing.T) {
	p := NewServicesPanel(60, 20)

	_, cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if cmd != nil {
		msg := cmd()
		if _, ok := msg.(FocusTasksMsg); ok {
			t.Error("unfocused panel should not emit FocusTasksMsg on Esc")
		}
	}
}

func TestServicesPanel_View_NoTaskSelected_ShowsPlaceholder(t *testing.T) {
	p := NewServicesPanel(60, 20)
	view := stripAnsi(p.View())
	if !strings.Contains(view, "Select a task to view services") {
		t.Errorf("expected placeholder when no task selected, got: %q", view)
	}
}

func TestServicesPanel_View_TaskSelectedNoServices_ShowsAddHint(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetServices("IN-001", nil)
	view := stripAnsi(p.View())
	if !strings.Contains(view, "No services in this task") {
		t.Errorf("expected no-services placeholder, got: %q", view)
	}
	if !strings.Contains(view, hint("[a]")) {
		t.Errorf("expected [a] hint in placeholder, got: %q", view)
	}
}

func TestServicesPanel_View_ContainsTitle(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection")
	p.SetServices(tid, svcs)
	view := stripAnsi(p.View())
	if !strings.Contains(view, "SERVICES") {
		t.Errorf("expected 'SERVICES' in title, got: %q", view)
	}
	if !strings.Contains(view, "IN-001") {
		t.Errorf("expected task ID in title, got: %q", view)
	}
}

func TestServicesPanel_View_DoesNotDuplicateWorkflow(t *testing.T) {
	p := NewServicesPanel(70, 20)
	p.SetServices("IN-001", []domain.Service{{Name: "collection"}})
	p.SetWorkflow(&domain.WorkflowSummary{
		Steps:      []domain.WorkflowStep{{Label: "code", State: "done"}, {Label: "MR", State: "now"}},
		NextAction: "request review",
		Services:   []domain.ServiceWorkflow{{ServiceName: "collection", Status: "next"}},
	})

	view := stripAnsi(p.View())
	if strings.Contains(view, "✓ code") || strings.Contains(view, "ⓘ request review") {
		t.Fatalf("services pane must not duplicate workflow output: %q", view)
	}
	if !strings.Contains(view, "next") {
		t.Fatalf("services pane must keep the workflow badge: %q", view)
	}
}

func TestServicesPanel_View_ItemCount(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	p.SetServices(tid, svcs)
	view := stripAnsi(p.View())

	if !strings.Contains(view, "/2]") {
		t.Errorf("expected total count in title, got: %q", view)
	}
}

func TestServicesPanel_View_BlockedServiceShowsBadgeOnly(t *testing.T) {
	p := NewServicesPanel(120, 20)
	p.SetServices("IN-001", []domain.Service{{Name: "collection"}})
	p.SetWorkflow(&domain.WorkflowSummary{
		Steps: []domain.WorkflowStep{{Label: "code", State: "done"}, {Label: "MR", State: "done"}, {Label: "review + CI", State: "blocked"}},
		Services: []domain.ServiceWorkflow{
			{ServiceName: "collection", Status: "blocked", Detail: "merge blocked: need rebase"},
		},
	})

	view := stripAnsi(p.View())
	if !strings.Contains(view, "blocked") {
		t.Fatalf("view missing blocked badge: %q", view)
	}
	if strings.Contains(view, "merge blocked: need rebase") {
		t.Fatalf("view duplicates workflow detail already shown by workflow panel: %q", view)
	}
}

func TestServicesPanel_View_DirtyService_ShowsWarningIcon(t *testing.T) {
	p := NewServicesPanel(80, 20)
	p.SetFocused(false)
	svcs := []domain.Service{
		{
			Name:         "collection",
			Branch:       "feature/IN-001",
			BaseBranch:   "main",
			WorktreePath: "/tmp/.tasks/IN-001/collection",
			IsDirty:      true,
		},
	}
	p.SetServices("IN-001", svcs)
	view := p.View()
	if !strings.Contains(view, "⚠") {
		t.Errorf("dirty service should show ⚠ icon, got: %q", view)
	}
}

func TestServicesPanel_View_CleanService_ShowsCheckIcon(t *testing.T) {
	p := NewServicesPanel(80, 20)
	svcs := []domain.Service{
		{
			Name:         "collection",
			Branch:       "feature/IN-001",
			BaseBranch:   "main",
			WorktreePath: "/tmp/.tasks/IN-001/collection",
			IsDirty:      false,
		},
	}
	p.SetServices("IN-001", svcs)
	view := p.View()
	if !strings.Contains(view, "✓") {
		t.Errorf("clean service should show ✓ icon, got: %q", view)
	}
}

func TestServiceDelegate_UsesBorderedCard(t *testing.T) {
	if got := (serviceDelegate{}).Height(); got != 4 {
		t.Fatalf("Height() = %d, want 4", got)
	}
}

func TestServicesPanel_View_ShowsReferenceGitMetadata(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetServices("IN-001", []domain.Service{{
		Name:         "collection",
		Branch:       "feature/IN-001",
		BaseBranch:   "main",
		WorktreePath: "/tmp/.tasks/IN-001/collection",
		Ahead:        2,
		Behind:       1,
	}})

	view := stripAnsi(p.View())
	for _, want := range []string{"clean", "↑2", "↓1", "feature/IN-001", "Path:", "/tmp/.tasks/IN-001/collection"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q: %q", want, view)
		}
	}
}

func TestServicesPanel_View_ShowsModifiedAndStaleStates(t *testing.T) {
	tests := []struct {
		name string
		svc  domain.Service
		want string
	}{
		{name: "modified", svc: domain.Service{Name: "api", IsDirty: true}, want: "modified"},
		{name: "stale", svc: domain.Service{Name: "api", Stale: true}, want: "worktree missing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := NewServicesPanel(60, 20)
			p.SetServices("IN-001", []domain.Service{tc.svc})
			view := stripAnsi(p.View())
			if !strings.Contains(view, tc.want) {
				t.Fatalf("view = %q, want state %q", view, tc.want)
			}
		})
	}
}

func TestServicesPanel_View_LongContentDoesNotExceedPanelWidth(t *testing.T) {
	const width = 30
	p := NewServicesPanel(width, 12)
	p.SetServices("IN-001-WITH-A-VERY-LONG-TASK-ID", []domain.Service{{
		Name:         "очень-длинное-название-сервиса-которое-не-помещается",
		Branch:       "feature/IN-001-WITH-A-VERY-LONG-TASK-ID",
		WorktreePath: "/tmp/an/extremely/long/worktree/path/service",
	}})

	view := p.View()
	for i, line := range strings.Split(view, "\n") {
		if got := lipgloss.Width(line); got > width {
			t.Errorf("line %d width = %d, want <= %d: %q", i, got, width, stripAnsi(line))
		}
	}
	if !strings.Contains(stripAnsi(view), "…") {
		t.Fatalf("view = %q, want truncation ellipsis", stripAnsi(view))
	}
}

func TestServicesPanel_SelectedService_NilOnEmpty(t *testing.T) {
	p := NewServicesPanel(60, 20)
	if p.SelectedService() != nil {
		t.Error("expected nil SelectedService on empty list")
	}
}

func TestServicesPanel_SelectedService_ReturnsFirstByDefault(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	p.SetServices(tid, svcs)

	svc := p.SelectedService()
	if svc == nil {
		t.Fatal("expected non-nil SelectedService")
	}
	if svc.Name != "collection" {
		t.Errorf("expected first service 'collection', got %q", svc.Name)
	}
}

func TestServicesPanel_SelectedService_ReturnsSecondAfterMove(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	p, _ = p.Update(sendKey("j"))
	svc := p.SelectedService()
	if svc == nil {
		t.Fatal("expected non-nil SelectedService")
	}
	if svc.Name != "databridge" {
		t.Errorf("expected second service 'databridge', got %q", svc.Name)
	}
}

func TestServicesPanel_CtrlS_NoServiceSelected_ReturnsNil(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetFocused(true)

	_, cmd := p.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if cmd != nil {
		msg := cmd()
		if _, ok := msg.(OpenStashDialogMsg); ok {
			t.Error("ctrl+s with no service should not emit OpenStashDialogMsg")
		}
	}
}

func TestServicesPanel_CtrlU_NoServiceSelected_ReturnsNil(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetFocused(true)

	_, cmd := p.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if cmd != nil {
		msg := cmd()
		if _, ok := msg.(OpenStashDialogMsg); ok {
			t.Error("ctrl+u with no service should not emit OpenStashDialogMsg")
		}
	}
}

func TestServicesPanel_FilterMode_EntersFilterMode(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge", "reporting")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	if p.FilterActive() {
		t.Error("Panel should not be in filter mode initially")
	}

	p, _ = p.Update(sendKey("f"))

	if !p.FilterActive() {
		t.Error("Panel should be in filter mode after pressing 'f'")
	}
}

func TestServicesPanel_FilterMode_NoFilterIndicatorWhenNotFiltering(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	if p.FilterActive() {
		t.Error("Panel should not be in filter mode initially")
	}
}

func TestServicesPanel_FilterMode_EscClearsFilter(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge", "reporting")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	p, _ = p.Update(sendKey("f"))
	p, _ = p.Update(sendKey("c"))
	p, _ = p.Update(sendKey("o"))

	if !p.FilterActive() {
		t.Error("Panel should be in filter mode after typing")
	}

	p, _ = p.Update(sendSpecialKey(tea.KeyEsc))

	if p.FilterActive() {
		t.Error("Panel should NOT be in filter mode after ESC clears filter")
	}
}

func TestServicesPanel_FilterMode_EnterExitsFilterMode(t *testing.T) {
	p := NewServicesPanel(60, 20)
	tid, svcs := makeServices("IN-001", "collection", "databridge", "reporting")
	p.SetServices(tid, svcs)
	p.SetFocused(true)

	p, _ = p.Update(sendKey("f"))
	p, _ = p.Update(sendKey("c"))
	p, _ = p.Update(sendKey("o"))

	if !p.FilterActive() {
		t.Error("Panel should be in filter mode after typing")
	}

	p, _ = p.Update(sendSpecialKey(tea.KeyEnter))

	if p.FilterActive() {
		t.Error("Panel should NOT be in filter mode after ENTER exits filter mode")
	}

	if p.list.FilterState() != list.FilterApplied {
		t.Error("Filter should still be applied after ENTER")
	}
}

func TestServicesPanel_View_OperationProgressRow(t *testing.T) {
	p := NewServicesPanel(80, 40)
	p.SetServices("IN-001", []domain.Service{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}})
	op := NewOperationProgress("IN-001", "SYNC")
	op.ApplyLine("[a] done.")
	op.ApplyLine("[b] fetching...")
	op.ApplyLine("[c] fetch error: boom")
	op.ApplyLine("[d] worktree missing, skipping.")
	p.SetOperationProgress(op)

	view := stripAnsi(p.View())
	if !strings.Contains(view, "SYNC") {
		t.Fatalf("view missing op label: %q", view)
	}
	if !strings.Contains(view, "2/4") {
		t.Fatalf("view missing finished count: %q", view)
	}
	if !strings.Contains(view, "1 running") {
		t.Fatalf("view missing running count: %q", view)
	}
	if !strings.Contains(view, "1 failed") {
		t.Fatalf("view missing failed count: %q", view)
	}
	if !strings.Contains(view, "● fetching") {
		t.Fatalf("view missing per-service phase: %q", view)
	}
	if !strings.Contains(view, "✗ fetch error") {
		t.Fatalf("view missing per-service error: %q", view)
	}
	if !strings.Contains(view, "Path:") {
		t.Fatalf("view should keep path line: %q", view)
	}
}

func TestServicesPanel_View_OperationProgressHiddenForOtherTask(t *testing.T) {
	p := NewServicesPanel(80, 20)
	p.SetServices("IN-001", []domain.Service{{Name: "a"}})
	p.SetOperationProgress(NewOperationProgress("IN-999", "SYNC"))

	view := stripAnsi(p.View())
	if strings.Contains(view, "SYNC") {
		t.Fatalf("progress of another task should be hidden: %q", view)
	}
}

func TestServicesPanel_SetOperationProgress_PreservesCursor(t *testing.T) {
	p := NewServicesPanel(60, 20)
	p.SetServices("IN-001", []domain.Service{{Name: "a"}, {Name: "b"}})
	p.SetFocused(true)
	p, _ = p.Update(sendKey("j"))

	p.SetOperationProgress(NewOperationProgress("IN-001", "PUSH"))
	if p.list.Index() != 1 {
		t.Fatalf("cursor = %d, want 1 after progress update", p.list.Index())
	}
}

func TestServicesPanel_View_OperationProgressNarrowWidth(t *testing.T) {
	const width = 30
	p := NewServicesPanel(width, 12)
	p.SetServices("IN-001", []domain.Service{{Name: "very-long-service-name"}, {Name: "another-long-service-name"}})
	op := NewOperationProgress("IN-001", "SYNC")
	op.ApplyLine("[very-long-service-name] fetching...")
	p.SetOperationProgress(op)

	view := p.View()
	for i, line := range strings.Split(view, "\n") {
		if got := lipgloss.Width(line); got > width {
			t.Errorf("line %d width = %d, want <= %d: %q", i, got, width, stripAnsi(line))
		}
	}
}

func TestServicesPanel_ViewRendersReferenceServiceCard(t *testing.T) {
	p := NewServicesPanel(100, 18)
	p.SetServices("IIPR-596", []domain.Service{{
		Name:     "paymentservice",
		Branch:   "feature/IIPR-596",
		RepoPath: "/dev/tasks/IIPR-596/services/paymentservice",
	}})

	view := stripAnsi(p.View())
	for _, want := range []string{"paymentservice", "✓ clean", "feature/IIPR-596", "Path:"} {
		if !strings.Contains(view, want) {
			t.Fatalf("service card missing %q: %q", want, view)
		}
	}
}
