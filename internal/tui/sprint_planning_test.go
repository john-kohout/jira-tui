package tui

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/worker"
)

// fakeSprintAPI is embedded in fakeIssueSearcher and stands in for the Jira Agile sprint API.
// calls records every sprint read/write so tests can prove nothing is written before the user
// confirms the review screen.
type fakeSprintAPI struct {
	pointsField  jira.EstimationField
	sprintIssues map[int][]jira.SprintIssue
	writeErr     error
	calls        []string
	backlogKeys  [][]string
	startRequest jira.StartSprintRequest
	goal         string
}

func (f *fakeSprintAPI) MoveIssuesToBacklog(_ context.Context, issueKeys []string) error {
	f.calls = append(f.calls, fmt.Sprintf("backlog:%d", len(issueKeys)))
	f.backlogKeys = append(f.backlogKeys, append([]string{}, issueKeys...))
	return nil
}

func (f *fakeSprintAPI) GetStoryPointsField(_ context.Context, boardID int) (jira.EstimationField, error) {
	f.calls = append(f.calls, fmt.Sprintf("field:%d", boardID))
	return f.pointsField, nil
}

func (f *fakeSprintAPI) GetSprintIssues(_ context.Context, sprintID int, pointsFieldID string) ([]jira.SprintIssue, error) {
	f.calls = append(f.calls, fmt.Sprintf("issues:%d:%s", sprintID, pointsFieldID))
	return append([]jira.SprintIssue(nil), f.sprintIssues[sprintID]...), nil
}

func (f *fakeSprintAPI) StartSprint(_ context.Context, sprintID int, request jira.StartSprintRequest) (jira.Sprint, error) {
	f.calls = append(f.calls, fmt.Sprintf("start:%d", sprintID))
	if f.writeErr != nil {
		return jira.Sprint{}, f.writeErr
	}
	f.startRequest = request
	return jira.Sprint{ID: sprintID, Name: request.Name, State: "active", Goal: request.Goal, StartDate: request.StartDate, EndDate: request.EndDate}, nil
}

func (f *fakeSprintAPI) CloseSprint(_ context.Context, sprintID int) (jira.Sprint, error) {
	f.calls = append(f.calls, fmt.Sprintf("close:%d", sprintID))
	if f.writeErr != nil {
		return jira.Sprint{}, f.writeErr
	}
	return jira.Sprint{ID: sprintID, State: "closed"}, nil
}

func (f *fakeSprintAPI) UpdateSprintGoal(_ context.Context, sprintID int, goal string) (jira.Sprint, error) {
	f.calls = append(f.calls, fmt.Sprintf("goal:%d", sprintID))
	if f.writeErr != nil {
		return jira.Sprint{}, f.writeErr
	}
	f.goal = goal
	return jira.Sprint{ID: sprintID, State: "future", Goal: goal}, nil
}

var planningFixtureStart = time.Date(2026, 8, 31, 9, 0, 0, 0, time.UTC)

func planningFixtureSprints() []jira.Sprint {
	return []jira.Sprint{
		{ID: 300, BoardID: 100, Name: "Team Alpha - Sprint 2026-09", State: "active", Goal: "Finish the importer", StartDate: planningFixtureStart, EndDate: planningFixtureStart.AddDate(0, 0, 14)},
		{ID: 301, BoardID: 100, Name: "Team Alpha - Sprint 2026-10", State: "future"},
	}
}

func planningFixtureIssues() map[int][]jira.SprintIssue {
	return map[int][]jira.SprintIssue{
		300: {
			{Key: "PROJ-1", AssigneeID: "acct-1", AssigneeName: "Alex Planner", StatusCategory: "done", Points: 5, Estimated: true},
			{Key: "PROJ-2", AssigneeID: "acct-1", AssigneeName: "Alex Planner", StatusCategory: "indeterminate", Points: 3, Estimated: true},
			{Key: "PROJ-3", StatusCategory: "new", Points: 2, Estimated: true},
			{Key: "PROJ-4", StatusCategory: "new", Subtask: true, Points: 1, Estimated: true},
		},
		301: {
			{Key: "PROJ-5", AssigneeID: "acct-1", AssigneeName: "Alex Planner", StatusCategory: "new", Points: 8, Estimated: true},
			{Key: "PROJ-6", AssigneeID: "acct-2", AssigneeName: "Blair Builder", StatusCategory: "new", Points: 5, Estimated: true},
			{Key: "PROJ-7", AssigneeID: "acct-2", AssigneeName: "Blair Builder", StatusCategory: "new"},
		},
	}
}

func newPlanningModel(t *testing.T, searcher *fakeIssueSearcher, capacity float64) Model {
	t.Helper()
	model := NewModel(searcher, "project = PROJ", WithPlanningProject("PROJ"), WithDefaultBoardID(100), WithSprintCapacity(capacity))
	t.Cleanup(func() { model.workers.Stop() })
	now := time.Date(2026, 9, 14, 10, 30, 0, 0, time.Local)
	model.now = func() time.Time { return now }
	model.loading = false
	model.width = 150
	model.height = 60
	model.issueLayout = issueLayoutPlanning
	model.issues = []jira.Issue{{Key: "PROJ-1", Summary: "Importer", Status: "Done", Priority: "P3"}}
	model.planningBoards = []jira.Board{{ID: 100, Name: "Team Alpha", Type: "scrum"}}
	model.planningBoardID = 100
	model.planningSprints = map[int][]jira.Sprint{100: planningFixtureSprints()}
	model.sprintPlanBoardID = 100
	model.sprintPlanFieldKnown = true
	model.sprintPlanPointsField = jira.EstimationField{ID: "customfield_10016", Name: "Story Points"}
	model.sprintPlanIssues = planningFixtureIssues()
	return model
}

func pressKey(t *testing.T, model Model, text string) (Model, tea.Cmd) {
	t.Helper()
	var key tea.Key
	switch text {
	case "enter":
		key = tea.Key{Text: "enter", Code: tea.KeyEnter}
	case "esc":
		key = tea.Key{Text: "esc", Code: tea.KeyEsc}
	case "tab":
		key = tea.Key{Text: "tab", Code: tea.KeyTab}
	default:
		runes := []rune(text)
		key = tea.Key{Text: text, Code: runes[0]}
	}
	updated, cmd := model.Update(tea.KeyPressMsg(key))
	return updated.(Model), cmd
}

func typeText(t *testing.T, model Model, text string) Model {
	t.Helper()
	for _, r := range text {
		model, _ = pressKey(t, model, string(r))
	}
	return model
}

// confirmSprintWrite presses y on the review screen, runs the submit command, and feeds the
// worker result back into the model.
func confirmSprintWrite(t *testing.T, model Model) Model {
	t.Helper()
	next, cmd := pressKey(t, model, "y")
	if cmd == nil || !next.sprintActionSubmitting {
		t.Fatalf("y on review should submit; cmd=%v submitting=%v", cmd, next.sprintActionSubmitting)
	}
	if submitted, ok := cmd().(workSubmittedMsg); !ok || submitted.kind != worker.KindSprintWrite {
		t.Fatalf("submit msg = %#v", submitted)
	}
	select {
	case result := <-next.workers.Results():
		updated, _ := next.Update(workerResultMsg{result: result})
		return updated.(Model)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sprint write result")
	}
	return next
}

func TestPlanningLayoutShowsCommittedPointsAndAssigneeBreakdown(t *testing.T) {
	model := newPlanningModel(t, &fakeIssueSearcher{}, 0)

	rendered := model.renderIssueWorkspace(model.browserLayout(model.width))

	for _, want := range []string{
		"Sprint plan  board 100",
		"Estimates: Story Points",
		"Team Alpha - Sprint 2026-09", "10 pts",
		"Team Alpha - Sprint 2026-10", "13 pts", "(1 unest.)",
		"Planning Team Alpha - Sprint 2026-10: 13 pts",
		"Alex Planner", "Blair Builder",
		"Finish the importer",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("planning layout missing %q:\n%s", want, rendered)
		}
	}
	for _, unwanted := range []string{"over capacity", " / "} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("planning layout without capacity should not show %q:\n%s", unwanted, rendered)
		}
	}
	totals := model.sprintTotals(300)
	if totals.Issues != 3 || totals.Points != 10 || totals.Subtasks != 1 || !reflect.DeepEqual(totals.IncompleteKeys, []string{"PROJ-2", "PROJ-3"}) {
		t.Fatalf("totals = %#v", totals)
	}
	if len(totals.Assignees) != 2 || totals.Assignees[1].Name != "Unassigned" {
		t.Fatalf("assignees = %#v", totals.Assignees)
	}
}

func TestPlanningLayoutWarnsWhenSprintIsOverCapacity(t *testing.T) {
	model := newPlanningModel(t, &fakeIssueSearcher{}, 12)

	rendered := model.renderIssueWorkspace(model.browserLayout(model.width))

	for _, want := range []string{"13 / 12 pts  over by 1", "over capacity", "10 / 12 pts  2 left"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("planning layout missing %q:\n%s", want, rendered)
		}
	}
}

func TestPlanningLayoutCyclesPlannedSprintAndAdvertisesSprintKeys(t *testing.T) {
	model := newPlanningModel(t, &fakeIssueSearcher{}, 0)
	if planned, _ := model.plannedSprint(); planned.ID != 301 {
		t.Fatalf("default planned sprint = %d, want next future sprint", planned.ID)
	}
	if activeKeyContext(model) != keyContextPlanning {
		t.Fatalf("activeKeyContext = %q", activeKeyContext(model))
	}
	if footer := model.render(); !strings.Contains(footer, "sprint actions") || !strings.Contains(footer, "</>") {
		t.Fatalf("planning footer missing sprint keys:\n%s", footer)
	}

	if panel := model.renderIssueWorkspace(model.browserLayout(model.width)); !strings.Contains(panel, "A sprint actions") || strings.Contains(panel, "S sprint actions") {
		t.Fatalf("planning panel should advertise A for sprint actions:\n%s", panel)
	}

	next, _ := pressKey(t, model, ">")

	if planned, _ := next.plannedSprint(); planned.ID != 300 {
		t.Fatalf("planned sprint after > = %d", planned.ID)
	}
	rendered := next.renderIssueWorkspace(next.browserLayout(next.width))
	if !strings.Contains(rendered, "Planning Team Alpha - Sprint 2026-09: 10 pts") {
		t.Fatalf("breakdown did not follow selection:\n%s", rendered)
	}
}

func TestSprintPlanLoadDiscoversPointsFieldThroughWorker(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.pointsField = jira.EstimationField{ID: "customfield_10016", Name: "Story Points"}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)
	model.sprintPlanFieldKnown = false
	model.sprintPlanPointsField = jira.EstimationField{}
	model.sprintPlanIssues = nil

	next, cmd := model.startSprintPlanLoad(false)
	if cmd == nil || !next.sprintPlanLoading {
		t.Fatalf("expected sprint plan load; cmd=%v loading=%v", cmd, next.sprintPlanLoading)
	}
	if submitted, ok := cmd().(workSubmittedMsg); !ok || submitted.kind != worker.KindGetSprintPlanning {
		t.Fatalf("submit msg = %#v", submitted)
	}
	select {
	case result := <-next.workers.Results():
		updated, _ := next.Update(workerResultMsg{result: result})
		next = updated.(Model)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sprint plan result")
	}
	if next.sprintPlanLoading || next.sprintPlanPointsField.ID != "customfield_10016" {
		t.Fatalf("plan state loading=%v field=%#v err=%v", next.sprintPlanLoading, next.sprintPlanPointsField, next.sprintPlanErr)
	}
	if totals := next.sprintTotals(301); totals.Points != 13 {
		t.Fatalf("sprint 301 totals = %#v", totals)
	}
	want := []string{"field:100", "issues:300:customfield_10016", "issues:301:customfield_10016"}
	if !reflect.DeepEqual(searcher.calls, want) {
		t.Fatalf("calls = %#v, want %#v", searcher.calls, want)
	}
	if _, cmd := next.startSprintPlanLoad(false); cmd != nil {
		t.Fatal("loaded sprints should not reload without force")
	}
}

// openSprintCloseForm opens the Close action and completes the fresh issue load it starts, so
// the form reflects what Jira holds now. Read calls are cleared so tests see only writes.
func openSprintCloseForm(t *testing.T, searcher *fakeIssueSearcher, model Model) Model {
	t.Helper()
	next, _ := pressKey(t, model, "A")
	next, cmd := pressKey(t, next, "enter")
	if cmd == nil || next.sprintActionStage != sprintActionStageForm || !next.sprintPlanLoading {
		t.Fatalf("close form should reload sprint issues; stage=%v loading=%v cmd=%v", next.sprintActionStage, next.sprintPlanLoading, cmd)
	}
	if next.sprintTotals(300).Loaded {
		t.Fatal("close form must not use cached issues for the sprint being closed")
	}
	if view := next.render(); !strings.Contains(view, "Loading sprint issues") {
		t.Fatalf("close form should wait for fresh issues:\n%s", view)
	}
	if submitted, ok := cmd().(workSubmittedMsg); !ok || submitted.kind != worker.KindGetSprintPlanning {
		t.Fatalf("submit msg = %#v", submitted)
	}
	select {
	case result := <-next.workers.Results():
		updated, _ := next.Update(workerResultMsg{result: result})
		next = updated.(Model)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sprint issues")
	}
	if !next.sprintTotals(300).Loaded {
		t.Fatalf("sprint issues did not load; err=%v", next.sprintPlanErr)
	}
	searcher.calls = nil
	return next
}

func TestPlanningStandupKeyStaysStandup(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)

	next, cmd := pressKey(t, model, "S")
	if !next.standupOpen || next.sprintActionOpen || cmd == nil {
		t.Fatalf("S in Planning should open standup; standup=%v sprintActions=%v cmd=%v", next.standupOpen, next.sprintActionOpen, cmd != nil)
	}
}

func TestSprintCloseMovesIncompleteIssuesToNextSprintOnlyAfterConfirmation(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)

	next, cmd := pressKey(t, model, "A")
	if cmd != nil || !next.sprintActionOpen || activeKeyContext(next) != keyContextSprintActions {
		t.Fatalf("A should open sprint actions; open=%v cmd=%v", next.sprintActionOpen, cmd)
	}
	if view := next.render(); !strings.Contains(view, "Close Team Alpha - Sprint 2026-09") || !strings.Contains(view, "2 incomplete of 3 issues") {
		t.Fatalf("menu missing close action:\n%s", view)
	}

	next = openSprintCloseForm(t, searcher, model)
	if next.sprintActionDestination != worker.SprintMoveToNextSprint {
		t.Fatalf("close form destination=%q", next.sprintActionDestination)
	}
	view := next.render()
	for _, want := range []string{"Incomplete: 2 issues (5 pts)", "PROJ-2, PROJ-3", "> Next sprint: Team Alpha - Sprint 2026-10", "Backlog", "1 sub-task follows"} {
		if !strings.Contains(view, want) {
			t.Fatalf("close form missing %q:\n%s", want, view)
		}
	}

	next, cmd = pressKey(t, next, "enter")
	if cmd != nil || next.sprintActionStage != sprintActionStageReview {
		t.Fatalf("enter should open review without writing; stage=%v cmd=%v", next.sprintActionStage, cmd)
	}
	if len(searcher.calls) != 0 || searcher.moveSprintID != 0 {
		t.Fatalf("no Jira write may happen before confirmation; calls=%#v move=%d", searcher.calls, searcher.moveSprintID)
	}
	view = next.render()
	for _, want := range []string{"Review: Close Sprint", "2 incomplete issues to Team Alpha - Sprint 2026-10", "mark the sprint closed", "Press y to confirm"} {
		if !strings.Contains(view, want) {
			t.Fatalf("review missing %q:\n%s", want, view)
		}
	}

	next = confirmSprintWrite(t, next)

	if searcher.moveSprintID != 301 || !reflect.DeepEqual(searcher.moveIssueKeys, []string{"PROJ-2", "PROJ-3"}) {
		t.Fatalf("move = sprint %d keys %#v", searcher.moveSprintID, searcher.moveIssueKeys)
	}
	if !reflect.DeepEqual(searcher.calls, []string{"close:300"}) {
		t.Fatalf("calls = %#v", searcher.calls)
	}
	if next.sprintActionOpen {
		t.Fatal("dialog should close after a successful write")
	}
	if want := "Closed Team Alpha - Sprint 2026-09. Moved 2 incomplete issues to Team Alpha - Sprint 2026-10."; next.detailNotice != want {
		t.Fatalf("notice = %q", next.detailNotice)
	}
	for _, sprint := range next.planningOpenSprints() {
		if sprint.ID == 300 {
			t.Fatal("closed sprint should leave the open sprint list")
		}
	}
}

func TestSprintCloseCanMoveIncompleteIssuesToBacklog(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)

	next := openSprintCloseForm(t, searcher, model)
	next, _ = pressKey(t, next, "j")
	if next.sprintActionDestination != worker.SprintMoveToBacklog {
		t.Fatalf("destination = %q", next.sprintActionDestination)
	}
	next, _ = pressKey(t, next, "enter")
	if view := next.render(); !strings.Contains(view, "2 incomplete issues to the backlog") {
		t.Fatalf("review missing backlog destination:\n%s", view)
	}

	next = confirmSprintWrite(t, next)

	if !reflect.DeepEqual(searcher.backlogKeys, [][]string{{"PROJ-2", "PROJ-3"}}) || searcher.moveSprintID != 0 {
		t.Fatalf("backlog=%#v move=%d", searcher.backlogKeys, searcher.moveSprintID)
	}
	if !reflect.DeepEqual(searcher.calls, []string{"backlog:2", "close:300"}) {
		t.Fatalf("calls = %#v", searcher.calls)
	}
	if !strings.Contains(next.detailNotice, "to the backlog") {
		t.Fatalf("notice = %q", next.detailNotice)
	}
}

func TestSprintCloseDoesNotMoveIssuesCompletedAfterPanelLoaded(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	searcher.sprintIssues[300][1].StatusCategory = "done"
	model := newPlanningModel(t, searcher, 0)
	if totals := model.sprintTotals(300); !reflect.DeepEqual(totals.IncompleteKeys, []string{"PROJ-2", "PROJ-3"}) {
		t.Fatalf("panel should start with PROJ-2 cached as incomplete; keys=%#v", totals.IncompleteKeys)
	}

	next := openSprintCloseForm(t, searcher, model)
	if view := next.render(); !strings.Contains(view, "Incomplete: 1 issue (2 pts)") || strings.Contains(view, "PROJ-2,") {
		t.Fatalf("close form should reflect PROJ-2 completed in Jira:\n%s", view)
	}
	next, _ = pressKey(t, next, "enter")
	next = confirmSprintWrite(t, next)

	if searcher.moveSprintID != 301 || !reflect.DeepEqual(searcher.moveIssueKeys, []string{"PROJ-3"}) {
		t.Fatalf("move = sprint %d keys %#v, want only PROJ-3", searcher.moveSprintID, searcher.moveIssueKeys)
	}
}

func TestSprintWritesRequireExplicitConfirmation(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)

	// Review then n: back to the form, nothing written.
	next := openSprintCloseForm(t, searcher, model)
	next, _ = pressKey(t, next, "enter")
	next, cmd := pressKey(t, next, "n")
	if cmd != nil || next.sprintActionStage != sprintActionStageForm {
		t.Fatalf("n should return to the form; stage=%v cmd=%v", next.sprintActionStage, cmd)
	}
	// Review then esc: dialog closes, nothing written.
	next, _ = pressKey(t, next, "enter")
	next, cmd = pressKey(t, next, "esc")
	if cmd != nil || next.sprintActionOpen {
		t.Fatalf("esc on review should cancel; open=%v cmd=%v", next.sprintActionOpen, cmd)
	}
	// In the goal form, y is text, not a confirmation.
	next, _ = pressKey(t, next, "A")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "enter")
	if next.sprintActionKind != worker.SprintActionGoal || next.sprintActionStage != sprintActionStageForm {
		t.Fatalf("expected goal form; kind=%q stage=%v", next.sprintActionKind, next.sprintActionStage)
	}
	next = typeText(t, next, "yes")
	if got := next.sprintActionInputValue(0); got != "yes" {
		t.Fatalf("goal input = %q", got)
	}
	if next.sprintActionSubmitting || next.activeSprintWriteReqID != 0 {
		t.Fatal("typing y in a form must not submit")
	}
	if next.submitSprintWriteWithoutReviewForTest() {
		t.Fatal("submitSprintWrite must refuse outside the review stage")
	}
	if len(searcher.calls) != 0 || searcher.moveSprintID != 0 {
		t.Fatalf("no Jira write may happen without confirmation; calls=%#v", searcher.calls)
	}
}

func TestSprintGoalFormAcceptsQuestionMark(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)

	next, _ := pressKey(t, model, "A")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "enter")
	if next.sprintActionKind != worker.SprintActionGoal || next.sprintActionStage != sprintActionStageForm {
		t.Fatalf("expected goal form; kind=%q stage=%v", next.sprintActionKind, next.sprintActionStage)
	}
	if strings.Contains(next.render(), "? help") {
		t.Fatalf("goal form footer must not offer ? help while typing:\n%s", next.render())
	}
	next = typeText(t, next, "Ship v2?")
	if next.helpOpen {
		t.Fatal("? in the goal field must not open help")
	}
	if got := next.sprintActionInputValue(0); got != "Ship v2?" {
		t.Fatalf("goal input = %q, want %q", got, "Ship v2?")
	}
}

func TestSprintCloseFormQuestionMarkOpensHelp(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)

	next := openSprintCloseForm(t, searcher, model)
	if !strings.Contains(next.render(), "? help") {
		t.Fatalf("close form footer should offer ? help:\n%s", next.render())
	}
	next, _ = pressKey(t, next, "?")
	if !next.helpOpen {
		t.Fatal("? on the close form should open help")
	}
	next, _ = pressKey(t, next, "?")
	if next.helpOpen || !next.sprintActionOpen || next.sprintActionKind != worker.SprintActionClose {
		t.Fatalf("? should close help and keep the close form; help=%v open=%v kind=%q", next.helpOpen, next.sprintActionOpen, next.sprintActionKind)
	}
}

func TestSprintPlanningIgnoresOtherBoardsSprints(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)
	foreignActive := jira.Sprint{ID: 900, BoardID: 200, Name: "Team X - Sprint 41", State: "active", StartDate: planningFixtureStart, EndDate: planningFixtureStart.AddDate(0, 0, 14)}
	foreignFuture := jira.Sprint{ID: 901, BoardID: 200, Name: "Team X - Sprint 42", State: "future"}
	model.planningSprints[100] = []jira.Sprint{foreignActive, foreignFuture}
	model.planningSprints[100] = append(model.planningSprints[100], planningFixtureSprints()...)

	view := model.render()
	_, plan, ok := strings.Cut(view, "Sprint plan")
	if !ok || !strings.Contains(plan, "Team Alpha - Sprint 2026-09") || strings.Contains(plan, "Team X") {
		t.Fatalf("sprint plan must list only the planning board's own sprints:\n%s", view)
	}
	next, _ := pressKey(t, model, "A")
	if !next.sprintActionOpen {
		t.Fatalf("sprint actions should open; notice=%q", next.detailNotice)
	}
	for _, item := range next.sprintActionMenu() {
		if item.Sprint.ID == foreignActive.ID || item.Sprint.ID == foreignFuture.ID {
			t.Fatalf("menu offers another board's sprint: %q", item.Label)
		}
	}
	if view := next.render(); strings.Contains(view, "Team X") {
		t.Fatalf("sprint actions must not offer another board's sprints:\n%s", view)
	}

	next = openSprintCloseForm(t, searcher, model)
	if next.sprintActionSprint.ID != 300 {
		t.Fatalf("close target = %d, want 300", next.sprintActionSprint.ID)
	}
	next, _ = pressKey(t, next, "enter")
	_ = confirmSprintWrite(t, next)
	if searcher.moveSprintID != 301 {
		t.Fatalf("incomplete issues moved to sprint %d, want 301", searcher.moveSprintID)
	}
}

func (m Model) submitSprintWriteWithoutReviewForTest() bool {
	_, cmd := m.submitSprintWrite()
	return cmd != nil
}

func TestSprintStartWritesNameDatesAndGoalAfterConfirmation(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	model := newPlanningModel(t, searcher, 0)

	next, _ := pressKey(t, model, "A")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "enter")
	if next.sprintActionKind != worker.SprintActionStart || next.sprintActionSprint.ID != 301 {
		t.Fatalf("expected start form for sprint 301; kind=%q sprint=%d", next.sprintActionKind, next.sprintActionSprint.ID)
	}
	if got := next.sprintActionInputValue(sprintStartNameField); got != "Team Alpha - Sprint 2026-10" {
		t.Fatalf("name default = %q", got)
	}
	if got := next.sprintActionInputValue(sprintStartBeginField); got != "2026-09-14 10:30" {
		t.Fatalf("start default = %q", got)
	}
	if got := next.sprintActionInputValue(sprintStartEndField); got != "2026-09-28 10:30" {
		t.Fatalf("end default = %q (board sprints are two weeks)", got)
	}
	for range 3 {
		next, _ = pressKey(t, next, "tab")
	}
	next = typeText(t, next, "Ship importer v2")
	next, _ = pressKey(t, next, "enter")
	if next.sprintActionStage != sprintActionStageReview || len(searcher.calls) != 0 {
		t.Fatalf("expected review with no writes; stage=%v calls=%#v err=%v", next.sprintActionStage, searcher.calls, next.sprintActionErr)
	}
	view := next.render()
	for _, want := range []string{"Review: Start Sprint", "2026-09-14 10:30 to 2026-09-28 10:30 (14 days)", "Goal: Ship importer v2", "is still active"} {
		if !strings.Contains(view, want) {
			t.Fatalf("start review missing %q:\n%s", want, view)
		}
	}

	next = confirmSprintWrite(t, next)

	request := searcher.startRequest
	if request.Name != "Team Alpha - Sprint 2026-10" || request.Goal != "Ship importer v2" || request.EndDate.Sub(request.StartDate) != 14*24*time.Hour {
		t.Fatalf("start request = %#v", request)
	}
	if next.detailNotice != "Started Team Alpha - Sprint 2026-10." {
		t.Fatalf("notice = %q", next.detailNotice)
	}
}

func TestSprintStartRejectsEndBeforeStart(t *testing.T) {
	model := newPlanningModel(t, &fakeIssueSearcher{}, 0)
	next, _ := pressKey(t, model, "A")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "enter")
	next.sprintActionInputs[sprintStartEndField].Input.SetValue("2026-09-01 10:30")

	next, _ = pressKey(t, next, "enter")

	if next.sprintActionStage != sprintActionStageForm || next.sprintActionErr == nil || !strings.Contains(next.render(), "end must be after start") {
		t.Fatalf("expected validation error; stage=%v err=%v", next.sprintActionStage, next.sprintActionErr)
	}
}

func TestSprintGoalEditWritesGoalAfterConfirmation(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	model := newPlanningModel(t, searcher, 0)

	next, _ := pressKey(t, model, "A")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "enter")
	next = typeText(t, next, "Stabilize payments")
	next, _ = pressKey(t, next, "enter")
	view := next.render()
	for _, want := range []string{"Review: Edit Sprint Goal", "Current goal: (none)", "New goal: Stabilize payments"} {
		if !strings.Contains(view, want) {
			t.Fatalf("goal review missing %q:\n%s", want, view)
		}
	}
	if len(searcher.calls) != 0 {
		t.Fatalf("calls before confirm = %#v", searcher.calls)
	}

	next = confirmSprintWrite(t, next)

	if searcher.goal != "Stabilize payments" || !reflect.DeepEqual(searcher.calls, []string{"goal:301"}) {
		t.Fatalf("goal=%q calls=%#v", searcher.goal, searcher.calls)
	}
	if next.detailNotice != "Updated the goal of Team Alpha - Sprint 2026-10." {
		t.Fatalf("notice = %q", next.detailNotice)
	}
}

func TestSprintWritePermissionErrorIsExplained(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.writeErr = fmt.Errorf("update jira sprint goal 301: %w (HTTP 403)", jira.ErrSprintPermission)
	model := newPlanningModel(t, searcher, 0)

	next, _ := pressKey(t, model, "A")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "enter")
	next = typeText(t, next, "Goal")
	next, _ = pressKey(t, next, "enter")
	next = confirmSprintWrite(t, next)

	if !next.sprintActionOpen || next.sprintActionStage != sprintActionStageReview {
		t.Fatalf("failed write should stay on review; open=%v stage=%v", next.sprintActionOpen, next.sprintActionStage)
	}
	view := next.render()
	for _, want := range []string{"Sprint write failed", "Manage Sprints", "board 100", "403"} {
		if !strings.Contains(view, want) {
			t.Fatalf("permission error missing %q:\n%s", want, view)
		}
	}
	event := apiDiagnosticEvent(worker.Result{Kind: worker.KindSprintWrite, Err: searcher.writeErr, SprintWrite: &worker.SprintWriteResult{Action: worker.SprintActionGoal, Sprint: jira.Sprint{ID: 301}}}, time.Now(), time.Time{})
	if !strings.Contains(event.Detail, "error=forbidden") || !strings.Contains(event.Detail, "endpoint=agile") || strings.Contains(event.Detail, "Goal") {
		t.Fatalf("diagnostic detail = %q", event.Detail)
	}
}

func TestSprintActionsRequireDefaultBoard(t *testing.T) {
	model := newPlanningModel(t, &fakeIssueSearcher{}, 0)
	model.defaultBoardID = 0

	next, cmd := pressKey(t, model, "A")

	if cmd != nil || next.sprintActionOpen {
		t.Fatal("sprint actions must not open without a default board")
	}
	if !strings.Contains(next.detailNotice, "Set Default Board ID") {
		t.Fatalf("notice = %q", next.detailNotice)
	}
}

func runCmdMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var msgs []tea.Msg
		for _, c := range batch {
			msgs = append(msgs, runCmdMsgs(c)...)
		}
		return msgs
	}
	return []tea.Msg{msg}
}

func TestPlanningRefreshReloadsSprintGoalEditedInJira(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	model := newPlanningModel(t, searcher, 0)
	jiraSprints := planningFixtureSprints()
	jiraSprints[1].Goal = "Ship importer v2"
	searcher.sprintPage = jira.SprintPage{Sprints: jiraSprints, IsLast: true}

	next, issueLoads := refreshPlanning(t, model)
	if searcher.sprintBoardID != 100 {
		t.Fatalf("r should reload board 100 sprints; got board %d", searcher.sprintBoardID)
	}
	if issueLoads != 1 {
		t.Fatalf("r should load sprint issues once, after the sprint list; got %d loads", issueLoads)
	}
	if !next.sprintTotals(301).Loaded {
		t.Fatalf("sprint issues did not reload; err=%v", next.sprintPlanErr)
	}

	next, _ = pressKey(t, next, "A")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "j")
	next, _ = pressKey(t, next, "enter")
	if next.sprintActionKind != worker.SprintActionGoal || next.sprintActionStage != sprintActionStageForm {
		t.Fatalf("expected goal form; kind=%q stage=%v", next.sprintActionKind, next.sprintActionStage)
	}
	if got := next.sprintActionInputValue(0); got != "Ship importer v2" {
		t.Fatalf("goal input = %q, want the goal Jira holds now", got)
	}
}

// refreshPlanning presses r, runs every submitted worker request to completion, and counts the
// sprint-issue loads submitted along the way.
func refreshPlanning(t *testing.T, model Model) (Model, int) {
	t.Helper()
	next, cmd := pressKey(t, model, "r")
	submitted, issueLoads := 0, 0
	countSubmitted := func(cmd tea.Cmd) {
		for _, msg := range runCmdMsgs(cmd) {
			if sub, ok := msg.(workSubmittedMsg); ok {
				submitted++
				if sub.kind == worker.KindGetSprintPlanning {
					issueLoads++
				}
			}
		}
	}
	countSubmitted(cmd)
	deadline := time.After(2 * time.Second)
	for submitted > 0 {
		select {
		case result := <-next.workers.Results():
			var followUp tea.Cmd
			next, followUp = next.handleWorkerResult(result)
			submitted--
			countSubmitted(followUp)
		case <-deadline:
			t.Fatal("timed out waiting for refresh results")
		}
	}
	return next, issueLoads
}

func TestPlanningRefreshReloadsWhileOtherBoardSprintsLoad(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	searcher.sprintPage = jira.SprintPage{Sprints: planningFixtureSprints(), IsLast: true}
	model := newPlanningModel(t, searcher, 0)
	model.sprintPlanIssues = nil
	model.activePlanningSprintReqIDs = map[int]int{9999: 200}
	model.planningSprintsLoading = true

	next, issueLoads := refreshPlanning(t, model)
	if searcher.sprintBoardID != 100 {
		t.Fatalf("r should reload board 100 sprints while board 200 loads; got board %d", searcher.sprintBoardID)
	}
	if issueLoads != 1 || !next.sprintTotals(301).Loaded {
		t.Fatalf("r should load sprint issues once; loads=%d loaded=%v", issueLoads, next.sprintTotals(301).Loaded)
	}
}

func TestPlanningRefreshLoadsIssuesWhenSprintListFails(t *testing.T) {
	searcher := &fakeIssueSearcher{}
	searcher.sprintIssues = planningFixtureIssues()
	searcher.sprintPageErr = fmt.Errorf("boom")
	model := newPlanningModel(t, searcher, 0)
	model.sprintPlanIssues = nil

	next, issueLoads := refreshPlanning(t, model)
	if issueLoads != 1 || !next.sprintTotals(301).Loaded {
		t.Fatalf("sprint issues should load from the cached sprint list; loads=%d loaded=%v", issueLoads, next.sprintTotals(301).Loaded)
	}
	if next.planningSprintsErr == nil {
		t.Fatal("sprint list error should be kept")
	}
}
