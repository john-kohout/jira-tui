package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/config"
)

var (
	ctrlSPress = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	ctrlOPress = tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}
)

func useSubmitKey(t *testing.T, key string) {
	t.Helper()
	SetSubmitKey(key)
	t.Cleanup(func() { SetSubmitKey(config.DefaultSubmitKey) })
}

func newQueryModelForSubmitKey(t *testing.T) Model {
	t.Helper()
	model := NewModel(&fakeIssueSearcher{}, "project = SERV")
	t.Cleanup(model.workers.Stop)
	model.loading = false
	model.mode = modeTable
	model.startQueryModal()
	model.setQueryJQLDraft(`project = SERV AND "Assigned Team" = "Team Bifrost" ORDER BY updated DESC`)
	return model
}

func TestDefaultSubmitKeyRunsQueryWithCtrlS(t *testing.T) {
	model := newQueryModelForSubmitKey(t)

	updated, cmd := model.Update(ctrlSPress)
	next := updated.(Model)

	if cmd == nil || next.queryOpen {
		t.Fatalf("ctrl+s should run the query by default: cmd=%v queryOpen=%v", cmd != nil, next.queryOpen)
	}
}

func TestConfiguredSubmitKeyRunsQueryAndCtrlSNoLongerDoes(t *testing.T) {
	useSubmitKey(t, "ctrl+o")
	model := newQueryModelForSubmitKey(t)

	updated, cmd := model.Update(ctrlSPress)
	afterCtrlS := updated.(Model)
	if cmd != nil || !afterCtrlS.queryOpen || afterCtrlS.jql != "project = SERV" {
		t.Fatalf("ctrl+s must not submit when rebound: cmd=%v queryOpen=%v jql=%q", cmd != nil, afterCtrlS.queryOpen, afterCtrlS.jql)
	}
	rendered := afterCtrlS.render()
	if !strings.Contains(rendered, "ctrl+o Run JQL") || strings.Contains(rendered, "ctrl+s") {
		t.Fatalf("query modal should advertise ctrl+o, not ctrl+s:\n%s", rendered)
	}

	updated, cmd = afterCtrlS.Update(ctrlOPress)
	next := updated.(Model)
	if cmd == nil || next.queryOpen || !strings.Contains(next.jql, "Team Bifrost") {
		t.Fatalf("ctrl+o should run the query: cmd=%v queryOpen=%v jql=%q", cmd != nil, next.queryOpen, next.jql)
	}
}

func TestConfiguredSubmitKeyShowsInWorklogFooterAndHelp(t *testing.T) {
	useSubmitKey(t, "alt+s")
	model := uxSnapshotWorklogDialogModel(t)
	defer model.workers.Stop()

	rendered := model.render()
	if !strings.Contains(rendered, "alt+s save  tab field  esc cancel") || strings.Contains(rendered, "ctrl+s") {
		t.Fatalf("worklog dialog should show alt+s, not ctrl+s:\n%s", rendered)
	}

	help := strings.Join(model.helpLines(activeKeyContext(model)), "\n")
	if !strings.Contains(help, "alt+s") || strings.Contains(help, "ctrl+s") {
		t.Fatalf("help should list alt+s instead of ctrl+s:\n%s", help)
	}
}

// Every fixed modifier binding the TUI advertises must be rejected as a submit
// key, so a configured submit key never shadows another action.
func TestFixedModifierBindingsAreReservedFromSubmitKey(t *testing.T) {
	contexts := []keyContext{
		keyContextTable, keyContextDetail, keyContextLinks, keyContextHierarchy, keyContextComments,
		keyContextActions, keyContextActionPalette, keyContextStatus, keyContextPriority, keyContextLabels,
		keyContextComponents, keyContextSprint, keyContextGenericField, keyContextAssignee, keyContextIssueLink,
		keyContextWorklog, keyContextSummary, keyContextComment, keyContextMentionPicker, keyContextCommentConfirm,
		keyContextHelp, keyContextDiagnostics, keyContextNotifications, keyContextBugReport, keyContextCreate,
		keyContextToil, keyContextQuery,
	}
	for _, context := range contexts {
		for _, binding := range append(helpBindings(), keyBindings(context)...) {
			for _, key := range binding.Keys {
				if key == submitKey || !(strings.HasPrefix(key, "ctrl+") || strings.HasPrefix(key, "alt+")) {
					continue
				}
				if err := config.ValidateSubmitKey(key); err == nil {
					t.Errorf("%s binding %q (%s) is accepted as a submit key; add it to config reservedKeys", context, key, binding.Label)
				}
			}
		}
	}
}

func TestConfiguredSubmitKeyContinuesSprintActionForm(t *testing.T) {
	useSubmitKey(t, "ctrl+o")
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := openSprintCloseForm(t, searcher, newPlanningModel(t, searcher, 0))

	updated, _ := model.Update(ctrlSPress)
	afterCtrlS := updated.(Model)
	if afterCtrlS.sprintActionStage != sprintActionStageForm {
		t.Fatalf("ctrl+s must not continue the sprint form when rebound: stage=%v", afterCtrlS.sprintActionStage)
	}

	updated, cmd := afterCtrlS.Update(ctrlOPress)
	next := updated.(Model)
	if cmd != nil || next.sprintActionStage != sprintActionStageReview || len(searcher.calls) != 0 {
		t.Fatalf("ctrl+o should open review without writing: stage=%v cmd=%v calls=%#v", next.sprintActionStage, cmd != nil, searcher.calls)
	}
}
