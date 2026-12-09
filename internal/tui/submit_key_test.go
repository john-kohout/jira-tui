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

func newQueryModelForSubmitKey(t *testing.T, options ...Option) Model {
	t.Helper()
	model := NewModel(&fakeIssueSearcher{}, "project = SERV", options...)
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

func TestRemappedSubmitKeyRunsQueryAndCtrlSNoLongerDoes(t *testing.T) {
	model := newQueryModelForSubmitKey(t, WithKeys(config.Keys{Submit: "ctrl+o"}))

	updated, cmd := model.Update(ctrlSPress)
	afterCtrlS := updated.(Model)
	if cmd != nil || !afterCtrlS.queryOpen || afterCtrlS.jql != "project = SERV" {
		t.Fatalf("ctrl+s must not submit when remapped: cmd=%v queryOpen=%v jql=%q", cmd != nil, afterCtrlS.queryOpen, afterCtrlS.jql)
	}

	footer := afterCtrlS.render()
	if !strings.Contains(footer, "ctrl+o Run JQL") || strings.Contains(footer, "ctrl+s") {
		t.Fatalf("query modal should advertise ctrl+o, not ctrl+s:\n%s", footer)
	}

	updated, cmd = afterCtrlS.Update(ctrlOPress)
	next := updated.(Model)
	if cmd == nil || next.queryOpen {
		t.Fatalf("ctrl+o should run the query when remapped: cmd=%v queryOpen=%v", cmd != nil, next.queryOpen)
	}
	if !strings.Contains(next.jql, "Team Bifrost") {
		t.Fatalf("jql = %q", next.jql)
	}
}

func TestWithKeysFallsBackToCtrlSForInvalidKey(t *testing.T) {
	model := NewModel(&fakeIssueSearcher{}, "project = SERV", WithKeys(config.Keys{Submit: "ctrl+c"}))
	defer model.workers.Stop()
	if model.submitKey() != "ctrl+s" {
		t.Fatalf("submitKey() = %q, want ctrl+s fallback", model.submitKey())
	}
}

func TestRemappedSubmitKeyShowsInWorklogFooterAndHelp(t *testing.T) {
	model := uxSnapshotWorklogDialogModel(t)
	defer model.workers.Stop()
	WithKeys(config.Keys{Submit: "alt+s"})(&model)

	rendered := model.render()
	if !strings.Contains(rendered, "alt+s save  tab field  esc cancel") {
		t.Fatalf("worklog dialog footer should show alt+s:\n%s", rendered)
	}
	if strings.Contains(rendered, "ctrl+s") {
		t.Fatalf("worklog view still names ctrl+s:\n%s", rendered)
	}

	model.helpOpen = true
	help := strings.Join(model.helpLines(activeKeyContext(model)), "\n")
	if !strings.Contains(help, "alt+s") || strings.Contains(help, "ctrl+s") {
		t.Fatalf("help overlay should list alt+s instead of ctrl+s:\n%s", help)
	}
}

func TestRemappedSubmitKeyRewritesCommentReviewFooterKey(t *testing.T) {
	model := NewModel(&fakeIssueSearcher{}, "project = SERV", WithKeys(config.Keys{Submit: "ctrl+o"}))
	defer model.workers.Stop()
	for _, binding := range commentBindings() {
		if binding.Label != "review" {
			continue
		}
		got := model.withSubmitKeyBinding(binding)
		if got.FooterKey != "tab/ctrl+o" || strings.Join(got.Keys, ",") != "tab,ctrl+o" {
			t.Fatalf("review binding = %#v", got)
		}
		return
	}
	t.Fatal("comment review binding not found")
}

func TestReplaceKeyTokenOnlyReplacesWholeKeys(t *testing.T) {
	cases := map[string]string{
		"ctrl+s apply  ctrl+space select": "ctrl+o apply  ctrl+space select",
		"tab/ctrl+s":                      "tab/ctrl+o",
		"press `ctrl+s` to save":          "press `ctrl+o` to save",
		"ctrl+sx ctrl+s":                  "ctrl+sx ctrl+o",
		"no keys here":                    "no keys here",
	}
	for input, want := range cases {
		if got := replaceKeyToken(input, "ctrl+s", "ctrl+o"); got != want {
			t.Fatalf("replaceKeyToken(%q) = %q, want %q", input, got, want)
		}
	}
}

// Every fixed modifier binding the TUI advertises must be rejected as a submit
// key, so a remapped submit key can never take over another action.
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
				if key == config.DefaultSubmitKey || !(strings.HasPrefix(key, "ctrl+") || strings.HasPrefix(key, "alt+")) {
					continue
				}
				if _, err := config.ValidateSubmitKey(key); err == nil {
					t.Errorf("%s binding %q (%s) is accepted as a submit key; add it to config reservedKeys", context, key, binding.Label)
				}
			}
		}
	}
}
