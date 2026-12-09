package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/config"
)

func TestBuiltInViewUpdateIsOfferedAndAppliedOnConfirm(t *testing.T) {
	legacy := config.DefaultViews("ABC")
	custom := config.IssueView{Name: "Mine", JQL: "assignee = currentUser()"}
	var writes [][]config.IssueView
	var resolvedBoard int
	model := NewModel(
		&fakeIssueSearcher{},
		legacy[0].JQL,
		WithViews(append(append([]config.IssueView(nil), legacy...), custom), "Assigned"),
		WithPlanningProject("ABC"),
		WithDefaultBoardID(77),
		WithDefaultTeam("customfield_10001", "17", "Core"),
		WithBoardFilterResolver(func(_ context.Context, boardID int) (int, error) {
			resolvedBoard = boardID
			return 4242, nil
		}),
		WithSavedViewsWriter(func(views []config.IssueView, _ string) error {
			writes = append(writes, append([]config.IssueView(nil), views...))
			return nil
		}),
	)
	defer model.workers.Stop()
	model.loading = false

	if model.builtInViewUpdateHint() != "" {
		t.Fatal("no offer should show before the scope is known")
	}
	msg := model.checkBuiltInViewsCmd()()
	if resolvedBoard != 77 {
		t.Fatalf("resolver called with board %d, want 77", resolvedBoard)
	}
	updated, _ := model.Update(msg)
	next := updated.(Model)
	if next.builtInViewUpdateHint() == "" {
		t.Fatal("header should hint at the pending view update")
	}
	if len(writes) != 0 {
		t.Fatal("the config must not be written before the user confirms")
	}

	next.startQueryModal()
	next.queryMode = queryModeViews
	if rendered := strings.Join(next.renderBuiltInViewUpdateOffer(120), "\n"); !strings.Contains(rendered, "Current Sprint") || !strings.Contains(rendered, "your board") {
		t.Fatalf("offer = %q", rendered)
	}
	if !strings.Contains(next.queryFooterText(), "u update built-ins") {
		t.Fatalf("footer = %q", next.queryFooterText())
	}

	updated, _ = next.Update(tea.KeyPressMsg(tea.Key{Text: "u", Code: 'u'}))
	next = updated.(Model)
	if len(writes) != 1 {
		t.Fatalf("writes = %d, want 1", len(writes))
	}
	saved := writes[0]
	if len(saved) != len(legacy)+2 || saved[4].Name != config.MyTeamViewName {
		t.Fatalf("saved views = %#v", saved)
	}
	if saved[3].JQL != "filter = 4242 AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC" {
		t.Fatalf("saved Current Sprint = %q", saved[3].JQL)
	}
	if saved[len(saved)-1] != custom {
		t.Fatalf("custom view changed: %#v", saved[len(saved)-1])
	}
	if next.builtInViewUpdateHint() != "" {
		t.Fatal("hint should clear once the update is applied")
	}
}

func TestBuiltInViewUpdateCanBeDeclinedForTheSession(t *testing.T) {
	model := NewModel(
		&fakeIssueSearcher{},
		"project = ABC",
		WithViews(config.DefaultViews("ABC"), "Assigned"),
		WithPlanningProject("ABC"),
		WithDefaultTeam("customfield_10001", "17", "Core"),
		WithSavedViewsWriter(func([]config.IssueView, string) error {
			t.Fatal("declining must not write the config")
			return nil
		}),
	)
	defer model.workers.Stop()
	model.loading = false
	updated, _ := model.Update(model.checkBuiltInViewsCmd()())
	next := updated.(Model)
	next.startQueryModal()
	next.queryMode = queryModeViews

	updated, _ = next.Update(tea.KeyPressMsg(tea.Key{Text: "x", Code: 'x'}))
	next = updated.(Model)
	if next.builtInViewUpdateHint() != "" {
		t.Fatal("hint should clear after declining")
	}
}

func TestBuiltInViewCheckSkipsWhenNoBuiltInViewIsSaved(t *testing.T) {
	model := NewModel(
		&fakeIssueSearcher{},
		"project = ABC",
		WithViews([]config.IssueView{{Name: "Current Sprint", JQL: "project = ABC AND sprint in openSprints()"}}, ""),
		WithPlanningProject("ABC"),
		WithDefaultBoardID(77),
		WithBoardFilterResolver(func(context.Context, int) (int, error) {
			t.Fatal("no built-in view is saved, so the board should not be looked up")
			return 0, nil
		}),
	)
	defer model.workers.Stop()
	if cmd := model.checkBuiltInViewsCmd(); cmd != nil {
		t.Fatal("edited views should not trigger a check")
	}
}
