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
	if detail := done.details["ABC-1"]; !detail.SprintKnown || detail.Sprint.ID != 0 {
		t.Fatalf("sprint after backlog move = %+v known=%v, want the backlog", detail.Sprint, detail.SprintKnown)
	}
	if strip := done.renderDetailControlStrip(200); !strings.Contains(strip, "Sprint None ▾") {
		t.Fatalf("control strip %q should show the ticket left its sprint", strip)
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

func TestSprintMoveShowsNewSprintWithoutReload(t *testing.T) {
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
	done, _ := next.handleMoveIssuesToSprintResult(worker.Result{
		ID:                 next.activeSprintReqID,
		Kind:               worker.KindMoveIssuesToSprint,
		MoveIssuesToSprint: &worker.MoveIssuesToSprintResult{Sprint: jira.Sprint{ID: 301, Name: "Platform Sprint 25", State: "future"}, IssueKeys: []string{"ABC-1"}},
	})
	if strip := done.renderDetailControlStrip(200); !strings.Contains(strip, "Sprint Platform Sprint 25 ▾") {
		t.Fatalf("control strip %q should show the new sprint right after the move", strip)
	}

	reopened := NewModel(&fakeIssueSearcher{}, "project = ABC", WithActiveViewStore(store, "test"))
	t.Cleanup(reopened.workers.Stop)
	reopened.hydrateIssueDetail("ABC-1")
	if got := reopened.details["ABC-1"].Sprint; got.ID != 301 || got.Name != "Platform Sprint 25" {
		t.Fatalf("persisted sprint = %+v, want Platform Sprint 25", got)
	}
}

func headerLayoutTestModel(t *testing.T) Model {
	t.Helper()
	// Renders as:
	//   Status To Do ▾   Priority High ▾   Assignee Alex K. ▾
	//   Updated ...   Sprint Sprint 24 ▾   Team Platform ▾   Reporter Sam L.
	return detailSprintTeamTestModel(t, jira.IssueDetail{
		Issue:       jira.Issue{Status: "To Do", Priority: "High", Assignee: "Alex Kim", TeamID: "10500", TeamName: "Platform"},
		Updated:     time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC),
		Reporter:    "Sam Lee",
		Sprint:      jira.IssueSprint{ID: 7, Name: "Sprint 24", State: "active"},
		SprintKnown: true,
	}, "customfield_10104")
}

// detailNavPositionForTest reports the focused line (1 title, 2
// Status/Priority/Assignee, 3 Sprint/Team, 4 sections) and its item.
func detailNavPositionForTest(model Model) (int, string) {
	switch {
	case model.summaryFocus:
		return 1, "title"
	case model.fieldsFocus:
		field := focusedDetailFieldForTest(model)
		return detailFieldLine(field) + 2, field
	default:
		return 4, model.focusedDetailTargetID()
	}
}

func TestDetailNavigationFollowsCaptainsExample(t *testing.T) {
	up, down := tea.Key{Code: tea.KeyUp}, tea.Key{Code: tea.KeyDown}
	left, right := tea.Key{Code: tea.KeyLeft}, tea.Key{Code: tea.KeyRight}
	model := headerLayoutTestModel(t)
	steps := []struct {
		name string
		key  *tea.Key
		line int
		item string
	}{
		{"Start", nil, 4, "overview"},
		{"Right", &right, 4, "workbench"},
		{"Right", &right, 4, "comments"},
		{"Up", &up, 3, "sprint"},
		{"Up", &up, 2, "status"},
		{"Right", &right, 2, "priority"},
		{"Right", &right, 2, "assignee"},
		{"Left", &left, 2, "priority"},
		{"Down", &down, 3, "sprint"},
		{"Up", &up, 2, "priority"},
		{"Down", &down, 3, "sprint"},
		{"Down", &down, 4, "comments"},
		{"Left", &left, 4, "workbench"},
		{"Up", &up, 3, "sprint"},
		{"Right", &right, 3, "team"},
		{"Up", &up, 2, "priority"},
	}
	for index, step := range steps {
		if step.key != nil {
			model = pressKeyForTest(t, model, *step.key)
		}
		if line, item := detailNavPositionForTest(model); line != step.line || item != step.item {
			t.Fatalf("step %d (%s): at line %d %q, want line %d %q", index+1, step.name, line, item, step.line, step.item)
		}
	}
}

func TestDetailNeverVisitedLineSelectsItsFirstItem(t *testing.T) {
	up, down := tea.Key{Code: tea.KeyUp}, tea.Key{Code: tea.KeyDown}
	model := headerLayoutTestModel(t)
	if line, item := detailNavPositionForTest(pressKeyForTest(t, model, up)); line != 3 || item != "sprint" {
		t.Fatalf("first up from sections at line %d %q, want line 3 sprint", line, item)
	}
	if line, item := detailNavPositionForTest(pressKeyForTest(t, pressKeyForTest(t, model, up), up)); line != 2 || item != "status" {
		t.Fatalf("first visit to line 2 at line %d %q, want status", line, item)
	}

	// Visiting Team on line 3 must not change where line 2 starts.
	model = pressKeyForTest(t, pressKeyForTest(t, model, up), tea.Key{Code: tea.KeyRight})
	if line, item := detailNavPositionForTest(pressKeyForTest(t, model, up)); line != 2 || item != "status" {
		t.Fatalf("line 2 after choosing Team on line 3 at line %d %q, want status", line, item)
	}
	title := pressKeyForTest(t, pressKeyForTest(t, model, up), up)
	if line, item := detailNavPositionForTest(pressKeyForTest(t, title, down)); line != 2 || item != "status" {
		t.Fatalf("down from the title at line %d %q, want status", line, item)
	}
}

func TestDetailFieldLinesWithoutTeamHoldOnlySprint(t *testing.T) {
	model := headerLayoutTestModel(t)
	model.defaultTeamFieldID = ""
	sprint := pressKeyForTest(t, model, tea.Key{Code: tea.KeyUp})
	if line, item := detailNavPositionForTest(pressKeyForTest(t, sprint, tea.Key{Code: tea.KeyRight})); line != 3 || item != "sprint" {
		t.Fatalf("right on a Sprint-only line 3 at line %d %q, want sprint", line, item)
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

func TestDetailLeftRightWrapOnEveryLine(t *testing.T) {
	left, right := tea.Key{Code: tea.KeyLeft}, tea.Key{Code: tea.KeyRight}
	model := headerLayoutTestModel(t)
	targets := model.detailTargets()
	lastSection := targets[len(targets)-1].ID
	tests := []struct {
		name        string
		start       Model
		first, last string
	}{
		{"sections", model, "overview", lastSection},
		{"sprint and team", focusDetailFieldForTest(t, model, "sprint"), "sprint", "team"},
		{"status priority assignee", focusDetailFieldForTest(t, model, "status"), "status", "assignee"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			startLine, _ := detailNavPositionForTest(tc.start)
			wrappedLeft := pressKeyForTest(t, tc.start, left)
			if line, item := detailNavPositionForTest(wrappedLeft); line != startLine || item != tc.last {
				t.Fatalf("left from %s at line %d %q, want line %d %q", tc.first, line, item, startLine, tc.last)
			}
			if line, item := detailNavPositionForTest(pressKeyForTest(t, wrappedLeft, right)); line != startLine || item != tc.first {
				t.Fatalf("right from %s at line %d %q, want line %d %q", tc.last, line, item, startLine, tc.first)
			}
		})
	}

	title := pressKeyForTest(t, focusDetailFieldForTest(t, model, "status"), tea.Key{Code: tea.KeyUp})
	for _, key := range []tea.Key{left, right} {
		if line, item := detailNavPositionForTest(pressKeyForTest(t, title, key)); line != 1 || item != "title" {
			t.Fatalf("%s on the title moved to line %d %q", key.String(), line, item)
		}
	}
}

func TestDetailUpDownDoNotWrapPastTitleOrSections(t *testing.T) {
	up, down := tea.Key{Code: tea.KeyUp}, tea.Key{Code: tea.KeyDown}
	model := headerLayoutTestModel(t)
	title := pressKeyForTest(t, pressKeyForTest(t, pressKeyForTest(t, model, up), up), up)
	if line, _ := detailNavPositionForTest(title); line != 1 {
		t.Fatalf("three ups from sections at line %d, want the title", line)
	}
	if line, item := detailNavPositionForTest(pressKeyForTest(t, title, up)); line != 1 || item != "title" {
		t.Fatalf("up from the title wrapped to line %d %q", line, item)
	}
	if line, item := detailNavPositionForTest(pressKeyForTest(t, model, down)); line != 4 || item != "overview" {
		t.Fatalf("down from the section row wrapped to line %d %q", line, item)
	}
}

func TestDetailEachLineRemembersItsOwnSelection(t *testing.T) {
	up, down := tea.Key{Code: tea.KeyUp}, tea.Key{Code: tea.KeyDown}
	left, right := tea.Key{Code: tea.KeyLeft}, tea.Key{Code: tea.KeyRight}
	model := headerLayoutTestModel(t)
	for _, key := range []tea.Key{right, right, up, left, up, left, up, down, down, down} {
		model = pressKeyForTest(t, model, key)
	}
	// Comments on the sections, Team on line 3, Assignee on line 2.
	if line, item := detailNavPositionForTest(model); line != 4 || item != "comments" {
		t.Fatalf("back on the section row at line %d %q, want comments", line, item)
	}
	for _, want := range []struct {
		line int
		item string
	}{{3, "team"}, {2, "assignee"}, {1, "title"}} {
		model = pressKeyForTest(t, model, up)
		if line, item := detailNavPositionForTest(model); line != want.line || item != want.item {
			t.Fatalf("up reached line %d %q, want line %d %q", line, item, want.line, want.item)
		}
	}
	for _, want := range []struct {
		line int
		item string
	}{{2, "assignee"}, {3, "team"}, {4, "comments"}} {
		model = pressKeyForTest(t, model, down)
		if line, item := detailNavPositionForTest(model); line != want.line || item != want.item {
			t.Fatalf("down reached line %d %q, want line %d %q", line, item, want.line, want.item)
		}
	}
}

func TestDetailUpSkipsSprintLineMissingFromNarrowHeader(t *testing.T) {
	model := headerLayoutTestModel(t)
	model.width = 46
	if line, item := detailNavPositionForTest(pressKeyForTest(t, model, tea.Key{Code: tea.KeyUp})); line != 2 || item != "status" {
		t.Fatalf("up with no Sprint/Team on screen at line %d %q, want line 2 status", line, item)
	}
}
