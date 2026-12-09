package tui

import (
	"context"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/config"
)

const sprintSuffix = " AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC"

func newSprintViewModel(t *testing.T, views []config.IssueView, options ...Option) (Model, *[][]config.IssueView) {
	t.Helper()
	writes := &[][]config.IssueView{}
	options = append([]Option{
		WithViews(views, "Assigned"),
		WithPlanningProject("ABC"),
		WithSavedViewsWriter(func(views []config.IssueView, _ string) error {
			*writes = append(*writes, append([]config.IssueView(nil), views...))
			return nil
		}),
	}, options...)
	model := NewModel(&fakeIssueSearcher{}, "project = ABC", options...)
	t.Cleanup(model.workers.Stop)
	model.loading = false
	return model, writes
}

func TestLegacySprintViewMovesToBoardFilterOnConfirm(t *testing.T) {
	model, writes := newSprintViewModel(t, config.DefaultViews("ABC"),
		WithDefaultBoardID(77),
		WithDefaultTeam("customfield_10001", "17", "Core"),
		WithBoardFilterResolver(func(_ context.Context, boardID int) (int, error) {
			if boardID != 77 {
				t.Fatalf("board = %d, want 77", boardID)
			}
			return 4242, nil
		}),
	)
	updated, _ := model.Update(model.checkSprintViewCmd()())
	next := updated.(Model)
	if !next.sprintViewUpdatePending() || len(*writes) != 0 {
		t.Fatalf("update should be offered without writing config, writes=%d", len(*writes))
	}

	next.startQueryModal()
	next.queryMode = queryModeViews
	updated, _ = next.Update(tea.KeyPressMsg(tea.Key{Text: "u", Code: 'u'}))
	next = updated.(Model)
	if len(*writes) != 1 || (*writes)[0][3].JQL != "filter = 4242"+sprintSuffix {
		t.Fatalf("writes = %#v", *writes)
	}
	if next.sprintViewUpdatePending() {
		t.Fatal("offer should clear once applied")
	}
}

func TestLegacySprintViewFallsBackToTeamWhenBoardLookupFails(t *testing.T) {
	model, _ := newSprintViewModel(t, config.DefaultViews("ABC"),
		WithDefaultBoardID(77),
		WithDefaultTeam("customfield_10001", "17", "Core"),
		WithBoardFilterResolver(func(context.Context, int) (int, error) { return 0, errors.New("forbidden") }),
	)
	msg := model.checkSprintViewCmd()().(sprintViewUpdateMsg)
	if msg.jql != "project = ABC AND cf[10001] = 17"+sprintSuffix {
		t.Fatalf("jql = %q", msg.jql)
	}
}

func TestSprintViewUpdateSkipsEditedViewsAndUnscopedConfigs(t *testing.T) {
	edited := config.DefaultViews("ABC")
	edited[3].JQL += " "
	model, _ := newSprintViewModel(t, edited, WithDefaultTeam("customfield_10001", "17", "Core"))
	if model.checkSprintViewCmd() != nil {
		t.Fatal("an edited Current Sprint must not be offered an update")
	}
	model, _ = newSprintViewModel(t, config.DefaultViews("ABC"))
	if model.checkSprintViewCmd() != nil {
		t.Fatal("without a board or team there is nothing to scope by")
	}
}
