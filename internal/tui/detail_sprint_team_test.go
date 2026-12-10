package tui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/cache"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/worker"
)

func detailSprintTeamTestModel(t *testing.T, detail jira.IssueDetail, teamFieldID string) Model {
	t.Helper()
	model := NewModel(&fakeIssueSearcher{}, "project = ABC", WithDefaultTeam(teamFieldID, "10500", "Platform"))
	t.Cleanup(model.workers.Stop)
	model.mode = modeDetail
	model.width = 200
	model.height = 34
	detail.Key = "ABC-1"
	model.issues = []jira.Issue{detail.Issue}
	model.details = map[string]jira.IssueDetail{"ABC-1": detail}
	return model
}

func TestDetailHeaderShowsSprintAndTeam(t *testing.T) {
	tests := []struct {
		name        string
		detail      jira.IssueDetail
		teamFieldID string
		want        []string
		notWant     []string
	}{
		{
			name: "active sprint and team",
			detail: jira.IssueDetail{
				Issue:       jira.Issue{TeamID: "10500", TeamName: "Platform"},
				Sprint:      jira.IssueSprint{ID: 7, Name: "Sprint 24", State: "active"},
				SprintKnown: true,
			},
			teamFieldID: "customfield_10104",
			want:        []string{"Sprint Sprint 24", "Team Platform"},
			notWant:     []string{"(closed)"},
		},
		{
			name: "closed sprint is marked",
			detail: jira.IssueDetail{
				Sprint:      jira.IssueSprint{ID: 6, Name: "Sprint 23", State: "closed"},
				SprintKnown: true,
			},
			teamFieldID: "customfield_10104",
			want:        []string{"Sprint Sprint 23 (closed)", "Team None"},
		},
		{
			name:        "no sprint and no team value",
			detail:      jira.IssueDetail{SprintKnown: true},
			teamFieldID: "customfield_10104",
			want:        []string{"Sprint None", "Team None"},
		},
		{
			name:        "team id falls back to configured team name",
			detail:      jira.IssueDetail{Issue: jira.Issue{TeamID: "10500"}, SprintKnown: true},
			teamFieldID: "customfield_10104",
			want:        []string{"Team Platform"},
		},
		{
			name:    "unknown sprint field and no team field hide both",
			detail:  jira.IssueDetail{Issue: jira.Issue{TeamName: "Platform"}},
			notWant: []string{"Sprint", "Team"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			model := detailSprintTeamTestModel(t, tc.detail, tc.teamFieldID)
			for _, render := range []string{model.renderDetailControlStrip(200), model.renderDetailHeaderMeta(200)} {
				plain := render
				for _, want := range tc.want {
					if !strings.Contains(plain, want) {
						t.Fatalf("header %q missing %q", plain, want)
					}
				}
				for _, notWant := range tc.notWant {
					if strings.Contains(plain, notWant) {
						t.Fatalf("header %q should not contain %q", plain, notWant)
					}
				}
			}
		})
	}
}

func pressKeyForTest(t *testing.T, model Model, key tea.Key) Model {
	t.Helper()
	updated, _ := model.Update(tea.KeyPressMsg(key))
	return updated.(Model)
}

var detailFieldIDsForTest = []string{"status", "priority", "assignee", "sprint", "team"}

func focusedDetailFieldForTest(model Model) string {
	for _, id := range detailFieldIDsForTest {
		if model.detailFieldFocused(id) {
			return id
		}
	}
	return ""
}

// topFieldLineForTest presses down from the title onto the first header line.
func topFieldLineForTest(t *testing.T, model Model) Model {
	t.Helper()
	model.summaryFocus = true
	model = pressKeyForTest(t, model, tea.Key{Code: tea.KeyDown})
	if !model.fieldsFocus {
		t.Fatal("down from the title should focus the field row")
	}
	return model
}

// fieldRowLinesForTest reaches the first header line, tabs through each line
// until it wraps, then presses down to the next line.
func fieldRowLinesForTest(t *testing.T, model Model) (Model, [][]string) {
	t.Helper()
	model = topFieldLineForTest(t, model)
	var lines [][]string
	for model.fieldsFocus && len(lines) < 4 {
		line := []string{focusedDetailFieldForTest(model)}
		for range 8 {
			model = pressKeyForTest(t, model, tea.Key{Code: tea.KeyTab})
			if focused := focusedDetailFieldForTest(model); focused != line[0] {
				line = append(line, focused)
				continue
			}
			break
		}
		lines = append(lines, line)
		model = pressKeyForTest(t, model, tea.Key{Code: tea.KeyDown})
	}
	return model, lines
}

func focusDetailFieldForTest(t *testing.T, model Model, id string) Model {
	t.Helper()
	model = topFieldLineForTest(t, model)
	for range 3 {
		for range 6 {
			if model.detailFieldFocused(id) {
				return model
			}
			model = pressKeyForTest(t, model, tea.Key{Code: tea.KeyTab})
		}
		model = pressKeyForTest(t, model, tea.Key{Code: tea.KeyDown})
	}
	t.Fatalf("field %q not reachable with tab and down from the field row", id)
	return model
}

func pressEnter(t *testing.T, model Model) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Text: "enter", Code: tea.KeyEnter}))
	return updated.(Model), cmd
}

func TestDetailFieldRowIncludesSprintAndConfiguredTeam(t *testing.T) {
	withoutTeam := detailSprintTeamTestModel(t, jira.IssueDetail{SprintKnown: true}, "")
	if _, lines := fieldRowLinesForTest(t, withoutTeam); fmt.Sprint(lines) != "[[status priority assignee] [sprint]]" {
		t.Fatalf("field lines without team field = %v, want sprint alone on the second line", lines)
	}

	withTeam := detailSprintTeamTestModel(t, jira.IssueDetail{SprintKnown: true}, "customfield_10104")
	if _, lines := fieldRowLinesForTest(t, withTeam); fmt.Sprint(lines) != "[[status priority assignee] [sprint team]]" {
		t.Fatalf("field lines with team field = %v, want team after sprint on the second line", lines)
	}
}

func TestFocusedSprintFieldOpensPickerOnCurrentSprintWithBacklog(t *testing.T) {
	model := detailSprintTeamTestModel(t, jira.IssueDetail{
		Sprint:      jira.IssueSprint{ID: 301, Name: "Platform Sprint 25", State: "future"},
		SprintKnown: true,
	}, "")
	model.defaultBoardID = 100
	model.planningSprints = map[int][]jira.Sprint{100: {
		{ID: 300, BoardID: 100, Name: "Platform Sprint 24", State: "active"},
		{ID: 301, BoardID: 100, Name: "Platform Sprint 25", State: "future"},
	}}
	model = focusDetailFieldForTest(t, model, "sprint")
	if strip := model.renderDetailControlStrip(200); !strings.Contains(strip, "Sprint Platform Sprint 25 ▾") {
		t.Fatalf("control strip %q should show the sprint as an editable field", strip)
	}

	next, cmd := pressEnter(t, model)
	if cmd != nil {
		t.Fatal("opening the sprint picker with loaded sprints should not submit work")
	}
	if !next.sprintFocus {
		t.Fatal("enter on the focused Sprint field should open the sprint picker")
	}
	choices := next.sprintChoices()
	if len(choices) != 3 || !choices[2].Backlog {
		t.Fatalf("choices = %#v, want active, future, then Backlog", choices)
	}
	if next.selectedSprint != 1 || !strings.Contains(choices[1].Description, "current") {
		t.Fatalf("cursor = %d, choices = %#v; want the cursor on the ticket's current future sprint", next.selectedSprint, choices)
	}
	view := next.render()
	for _, want := range []string{"Platform Sprint 24", "Backlog", "remove from sprint"} {
		if !strings.Contains(view, want) {
			t.Fatalf("sprint picker missing %q:\n%s", want, view)
		}
	}
}

func TestSprintPickerMovesTicketToBacklog(t *testing.T) {
	model := detailSprintTeamTestModel(t, jira.IssueDetail{
		Sprint:      jira.IssueSprint{ID: 300, Name: "Platform Sprint 24", State: "active"},
		SprintKnown: true,
	}, "")
	model.defaultBoardID = 100
	model.planningSprints = map[int][]jira.Sprint{100: {{ID: 300, BoardID: 100, Name: "Platform Sprint 24", State: "active"}}}
	model.sprintFocus = true
	model.selectedSprint = 1

	next, cmd := pressEnter(t, model)
	if cmd == nil || !next.sprintSubmitting || !next.sprintSubmitBacklog || next.sprintSubmitKey != "ABC-1" {
		t.Fatalf("backlog submit state submitting=%v backlog=%v key=%q cmd=%v", next.sprintSubmitting, next.sprintSubmitBacklog, next.sprintSubmitKey, cmd != nil)
	}

	done, _ := next.handleMoveIssuesToSprintResult(worker.Result{
		ID:                 next.activeSprintReqID,
		Kind:               worker.KindMoveIssuesToSprint,
		MoveIssuesToSprint: &worker.MoveIssuesToSprintResult{Backlog: true, IssueKeys: []string{"ABC-1"}},
	})
	if done.sprintFocus || done.detailNotice != "ABC-1 moved to the backlog." {
		t.Fatalf("after backlog move focus=%v notice=%q", done.sprintFocus, done.detailNotice)
	}
	if _, cached := done.details["ABC-1"]; cached {
		t.Fatal("the stale detail should be dropped so the header reloads the new sprint")
	}
}

func TestSprintPickerRefusesSubmitWhileSprintsLoad(t *testing.T) {
	model := detailSprintTeamTestModel(t, jira.IssueDetail{
		Sprint:      jira.IssueSprint{ID: 300, Name: "Platform Sprint 24", State: "active"},
		SprintKnown: true,
	}, "")
	model.defaultBoardID = 100
	model.planningBoardsLoading = true
	model.sprintFocus = true

	next, cmd := pressEnter(t, model)
	if cmd != nil || next.sprintSubmitting {
		t.Fatal("enter while sprints load must not move the ticket out of its active sprint")
	}
	if !next.sprintFocus || next.detailNotice != "Sprints are still loading." {
		t.Fatalf("focus=%v notice=%q, want the picker kept open with a loading notice", next.sprintFocus, next.detailNotice)
	}

	next.planningBoardsLoading = false
	next.planningSprintsLoading = true
	again, cmd := pressEnter(t, next)
	if cmd != nil || again.sprintSubmitting {
		t.Fatal("enter while board sprints load must not submit a move")
	}
}

func TestSprintPickerStartsWithoutSelectionWhenCurrentSprintIsNotListed(t *testing.T) {
	model := detailSprintTeamTestModel(t, jira.IssueDetail{
		Sprint:      jira.IssueSprint{ID: 300, Name: "Platform Sprint 24", State: "active"},
		SprintKnown: true,
	}, "")
	model.defaultBoardID = 100
	model.planningSprintsErr = errors.New("boom")
	model.planningSprints = map[int][]jira.Sprint{}

	opened, _ := model.startSprintPicker()
	if !opened.sprintFocus || opened.selectedSprint != -1 {
		t.Fatalf("focus=%v cursor=%d, want the picker open with no row selected", opened.sprintFocus, opened.selectedSprint)
	}
	if strings.Contains(opened.render(), "> Backlog") {
		t.Fatal("Backlog must not be marked selected when the ticket's active sprint is not listed")
	}

	next, cmd := pressEnter(t, opened)
	if cmd != nil || next.sprintSubmitting {
		t.Fatal("enter with no selection must not move the ticket out of its active sprint")
	}
	if !next.sprintFocus || next.detailNotice != "Choose a sprint first." {
		t.Fatalf("focus=%v notice=%q", next.sprintFocus, next.detailNotice)
	}

	next.moveSelectedSprint(1)
	if next.selectedSprint != 0 {
		t.Fatalf("cursor after j = %d, want the first row", next.selectedSprint)
	}
	moved, cmd := pressEnter(t, next)
	if cmd == nil || !moved.sprintSubmitting || !moved.sprintSubmitBacklog {
		t.Fatal("choosing Backlog explicitly should submit the move")
	}
}

func TestSprintPickerStartsWithoutSelectionWhenSprintIsUnknown(t *testing.T) {
	model := detailSprintTeamTestModel(t, jira.IssueDetail{SprintKnown: false}, "")
	model.defaultBoardID = 100
	model.planningSprintsErr = errors.New("boom")
	model.planningSprints = map[int][]jira.Sprint{}

	opened, _ := model.startSprintPicker()
	if !opened.sprintFocus || opened.selectedSprint != -1 {
		t.Fatalf("focus=%v cursor=%d, want the picker open with no row selected", opened.sprintFocus, opened.selectedSprint)
	}

	next, cmd := pressEnter(t, opened)
	if cmd != nil || next.sprintSubmitting {
		t.Fatal("enter with an unknown sprint and no selection must not move the ticket to the backlog")
	}
	if next.detailNotice != "Choose a sprint first." {
		t.Fatalf("notice = %q", next.detailNotice)
	}
}

func TestSprintPickerSkipsMoveToCurrentSprint(t *testing.T) {
	model := detailSprintTeamTestModel(t, jira.IssueDetail{SprintKnown: true}, "")
	model.defaultBoardID = 100
	model.planningSprints = map[int][]jira.Sprint{100: {{ID: 300, BoardID: 100, Name: "Platform Sprint 24", State: "active"}}}
	model.sprintFocus = true
	model.selectedSprint = 1 // Backlog, where the ticket already is.

	next, cmd := pressEnter(t, model)
	if cmd != nil || next.sprintSubmitting {
		t.Fatal("choosing the ticket's current sprint should not write to Jira")
	}
	if next.detailNotice != "ABC-1 is already in Backlog." {
		t.Fatalf("notice = %q", next.detailNotice)
	}
}

func TestFocusedTeamFieldOpensTeamEditorAndPatchesHeader(t *testing.T) {
	model := detailSprintTeamTestModel(t, jira.IssueDetail{
		Issue:       jira.Issue{TeamID: "10500", TeamName: "Platform"},
		SprintKnown: true,
	}, "customfield_10104")
	model = focusDetailFieldForTest(t, model, "team")

	next, _ := pressEnter(t, model)
	if !next.genericFieldFocus || next.genericFieldEditingID != "customfield_10104" {
		t.Fatalf("enter on Team should edit the configured team field, focus=%v id=%q", next.genericFieldFocus, next.genericFieldEditingID)
	}

	next.activeGenericFieldReqID = 77
	next.genericFieldSubmitKey = "ABC-1"
	done := next.handleUpdateEditFieldResult(worker.Result{
		ID:   77,
		Kind: worker.KindUpdateEditField,
		UpdateEditField: &worker.UpdateEditFieldResult{
			Key:   "ABC-1",
			Field: jira.EditField{ID: "customfield_10104", Name: "Assigned Team"},
			Value: jira.EditFieldValue{FieldID: "customfield_10104", Option: jira.FieldOption{ID: "10501", Name: "Payments"}},
		},
	})
	if detail := done.details["ABC-1"]; detail.TeamID != "10501" || detail.TeamName != "Payments" {
		t.Fatalf("team after save = %q/%q, want the saved option", detail.TeamID, detail.TeamName)
	}
	if strip := done.renderDetailControlStrip(200); !strings.Contains(strip, "Team Payments ▾") {
		t.Fatalf("control strip %q should show the saved team", strip)
	}
}

func TestSprintMoveReloadsDetailEvenWhenPersistedCopyIsFresh(t *testing.T) {
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.sqlite"))
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	model := NewModel(&fakeIssueSearcher{}, "project = ABC", WithActiveViewStore(store, "test"))
	t.Cleanup(model.workers.Stop)
	model.mode = modeDetail
	model.width = 200
	model.height = 34
	detail := jira.IssueDetail{
		Issue:       jira.Issue{Key: "ABC-1"},
		Sprint:      jira.IssueSprint{ID: 300, Name: "Platform Sprint 24", State: "active"},
		SprintKnown: true,
	}
	model.issues = []jira.Issue{detail.Issue}
	model.cacheIssueDetail("ABC-1", detail, time.Now())
	model.defaultBoardID = 100
	model.planningSprints = map[int][]jira.Sprint{100: {
		{ID: 300, BoardID: 100, Name: "Platform Sprint 24", State: "active"},
		{ID: 301, BoardID: 100, Name: "Platform Sprint 25", State: "future"},
	}}
	model.sprintFocus = true
	model.selectedSprint = 1

	next, cmd := pressEnter(t, model)
	if cmd == nil || !next.sprintSubmitting || next.sprintSubmit.ID != 301 {
		t.Fatalf("sprint submit state submitting=%v sprint=%d cmd=%v", next.sprintSubmitting, next.sprintSubmit.ID, cmd != nil)
	}
	done, reload := next.handleMoveIssuesToSprintResult(worker.Result{
		ID:                 next.activeSprintReqID,
		Kind:               worker.KindMoveIssuesToSprint,
		MoveIssuesToSprint: &worker.MoveIssuesToSprintResult{Sprint: jira.Sprint{ID: 301, Name: "Platform Sprint 25"}, IssueKeys: []string{"ABC-1"}},
	})
	if reload == nil || !done.detailLoading || done.detailRequestKey != "ABC-1" {
		t.Fatalf("sprint move should reload ABC-1 detail: loading=%v key=%q cmd=%v", done.detailLoading, done.detailRequestKey, reload != nil)
	}
	if done.isIssueDetailFresh("ABC-1") {
		t.Fatal("cached ABC-1 detail should be stale after a sprint move")
	}
}

func headerLayoutTestModel(t *testing.T) Model {
	t.Helper()
	// Renders as:
	//   Status To Do ▾   Priority High ▾   Assignee Alex K. ▾
	//   Updated ...   Sprint Sprint 24 ▾   Team Platform ▾   Reporter Sam L.
	// Sprint sits under Assignee; Team starts past it.
	return detailSprintTeamTestModel(t, jira.IssueDetail{
		Issue:       jira.Issue{Status: "To Do", Priority: "High", Assignee: "Alex Kim", TeamID: "10500", TeamName: "Platform"},
		Updated:     time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC),
		Reporter:    "Sam Lee",
		Sprint:      jira.IssueSprint{ID: 7, Name: "Sprint 24", State: "active"},
		SprintKnown: true,
	}, "customfield_10104")
}

func TestDetailFieldArrowsFollowRenderedHeaderLines(t *testing.T) {
	up, down := tea.Key{Code: tea.KeyUp}, tea.Key{Code: tea.KeyDown}
	left, right := tea.Key{Code: tea.KeyLeft}, tea.Key{Code: tea.KeyRight}
	model := focusDetailFieldForTest(t, headerLayoutTestModel(t), "assignee")
	if strip := model.renderDetailControlStrip(model.detailHeaderWidth()); !strings.Contains(strip, "Sprint Sprint 24 ▾   Team Platform ▾") {
		t.Fatalf("fixture header no longer renders Sprint then Team on line 2:\n%s", strip)
	}

	if got := focusedDetailFieldForTest(pressKeyForTest(t, model, left)); got != "priority" {
		t.Fatalf("left from Assignee focused %q, want priority", got)
	}
	if got := focusedDetailFieldForTest(pressKeyForTest(t, model, right)); got != "status" {
		t.Fatalf("right from Assignee focused %q, want status (wrap within line 1)", got)
	}

	sprint := pressKeyForTest(t, model, down)
	if !sprint.fieldsFocus || focusedDetailFieldForTest(sprint) != "sprint" {
		t.Fatalf("down from Assignee: fields=%v focused=%q, want sprint below it", sprint.fieldsFocus, focusedDetailFieldForTest(sprint))
	}
	if got := sprint.focusedDetailTargetID(); got != "overview" {
		t.Fatalf("down from Assignee moved the section to %q", got)
	}
	team := pressKeyForTest(t, sprint, right)
	if got := focusedDetailFieldForTest(team); got != "team" {
		t.Fatalf("right from Sprint focused %q, want team", got)
	}
	if got := focusedDetailFieldForTest(pressKeyForTest(t, team, right)); got != "sprint" {
		t.Fatalf("right from Team focused %q, want sprint (wrap within line 2)", got)
	}
	if got := focusedDetailFieldForTest(pressKeyForTest(t, team, up)); got != "assignee" {
		t.Fatalf("up from Team focused %q, want assignee above it", got)
	}
	if got := focusedDetailFieldForTest(pressKeyForTest(t, sprint, up)); got != "assignee" {
		t.Fatalf("up from Sprint focused %q, want assignee above it", got)
	}

	sections := pressKeyForTest(t, sprint, down)
	if sections.fieldsFocus || sections.summaryFocus || sections.focusedDetailTargetID() != "overview" {
		t.Fatalf("down from line 2: fields=%v summary=%v section=%q, want the Overview row", sections.fieldsFocus, sections.summaryFocus, sections.focusedDetailTargetID())
	}
	title := pressKeyForTest(t, model, up)
	if !title.summaryFocus || title.fieldsFocus {
		t.Fatalf("up from line 1: summary=%v fields=%v, want the title", title.summaryFocus, title.fieldsFocus)
	}
}

func TestDetailFieldArrowsSkipFieldsCutFromNarrowHeader(t *testing.T) {
	model := headerLayoutTestModel(t)
	model.width = 46
	model = pressKeyForTest(t, model, tea.Key{Code: tea.KeyUp})
	strip := model.renderDetailControlStrip(model.detailHeaderWidth())
	if strings.Contains(strip, "Assignee") || strings.Contains(strip, "Sprint") {
		t.Fatalf("fixture expects a header too narrow for Assignee and Sprint:\n%s", strip)
	}

	right := pressKeyForTest(t, pressKeyForTest(t, model, tea.Key{Code: tea.KeyRight}), tea.Key{Code: tea.KeyRight})
	if got := focusedDetailFieldForTest(right); got != "status" {
		t.Fatalf("right twice on a line showing Status and Priority focused %q, want status", got)
	}
	down := pressKeyForTest(t, model, tea.Key{Code: tea.KeyDown})
	if down.fieldsFocus {
		t.Fatalf("down should leave for sections when line 2 shows no editable field, focused=%q", focusedDetailFieldForTest(down))
	}
}

func TestDetailUpFromSectionsEntersBottomHeaderLineNearestColumn(t *testing.T) {
	up := tea.Key{Code: tea.KeyUp}
	esc := tea.Key{Code: tea.KeyEsc}

	fresh := pressKeyForTest(t, headerLayoutTestModel(t), up)
	if got := focusedDetailFieldForTest(fresh); got != "sprint" {
		t.Fatalf("up from Overview focused %q, want sprint on the header line just above the sections", got)
	}

	fromAssignee := pressKeyForTest(t, focusDetailFieldForTest(t, headerLayoutTestModel(t), "assignee"), esc)
	if fromAssignee.fieldsFocus {
		t.Fatal("esc should return to the sections")
	}
	sprint := pressKeyForTest(t, fromAssignee, up)
	if got := focusedDetailFieldForTest(sprint); got != "sprint" {
		t.Fatalf("up from Overview after Assignee focused %q, want sprint below Assignee", got)
	}
	assignee := pressKeyForTest(t, sprint, up)
	if got := focusedDetailFieldForTest(assignee); got != "assignee" {
		t.Fatalf("second up focused %q, want assignee on line 1", got)
	}
	if title := pressKeyForTest(t, assignee, up); !title.summaryFocus || title.fieldsFocus {
		t.Fatalf("third up: summary=%v fields=%v, want the title", title.summaryFocus, title.fieldsFocus)
	}
}

func TestDetailHiddenFieldSelectionResolvesToVisibleField(t *testing.T) {
	model := pressKeyForTest(t, focusDetailFieldForTest(t, headerLayoutTestModel(t), "assignee"), tea.Key{Code: tea.KeyEsc})
	model.width = 46
	if strip := model.renderDetailControlStrip(model.detailHeaderWidth()); strings.Contains(strip, "Assignee") {
		t.Fatalf("fixture expects a header too narrow for Assignee:\n%s", strip)
	}

	fields := pressKeyForTest(t, model, tea.Key{Code: tea.KeyUp})
	if got := focusedDetailFieldForTest(fields); got != "status" {
		t.Fatalf("up with Assignee cut from the header focused %q, want status", got)
	}
	opened, _ := pressEnter(t, fields)
	if opened.assigneeFocus || !(opened.transitionFocus || opened.transitionLoading) {
		t.Fatalf("enter should open the visible Status field: assignee=%v transition=%v loading=%v", opened.assigneeFocus, opened.transitionFocus, opened.transitionLoading)
	}

	stale := headerLayoutTestModel(t)
	stale.width = 46
	stale.fieldsFocus = true
	stale.selectDetailField("assignee")
	if opened, _ := pressEnter(t, stale); opened.assigneeFocus {
		t.Fatal("enter on a field row whose selection is cut from the header opened the hidden assignee picker")
	}
}
