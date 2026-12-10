package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/config"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/standup"
	"github.com/jcharette/jira-tui/internal/worker"
)

// standupNow is a Tuesday, so the 24h window is a plain calendar day.
var standupNow = time.Date(2026, time.December, 8, 10, 0, 0, 0, time.UTC)

func standupFixtureClient() *fakeIssueSearcher {
	return &fakeIssueSearcher{
		sprintPage: jira.SprintPage{Sprints: []jira.Sprint{{ID: 300, Name: "Sprint 42", State: "active"}}},
		standupIssues: []jira.StandupIssue{
			{
				Issue:          jira.Issue{Key: "PROJ-1", Summary: "Wire up login", Status: "In Progress", Assignee: "Ann Example"},
				StatusCategory: "indeterminate",
				Updated:        standupNow.Add(-2 * time.Hour),
				History: []jira.ChangeHistory{{
					Author:  "Ann Example",
					Created: standupNow.Add(-2 * time.Hour),
					Items:   []jira.ChangeItem{{Field: "status", From: "To Do", To: "In Progress"}},
				}},
			},
			{
				Issue:          jira.Issue{Key: "PROJ-2", Summary: "Waiting on vendor", Status: "In Progress", Assignee: "Ann Example"},
				StatusCategory: "indeterminate",
				Updated:        standupNow.Add(-6 * 24 * time.Hour),
				Flagged:        true,
			},
			{
				Issue:          jira.Issue{Key: "PROJ-3", Summary: "Untriaged cleanup", Status: "In Progress", Assignee: "Unassigned"},
				StatusCategory: "indeterminate",
				Updated:        standupNow.Add(-26 * time.Hour),
			},
			{
				Issue:          jira.Issue{Key: "PROJ-4", Summary: "Plan rollout", Status: "To Do", Assignee: "Bob Example"},
				StatusCategory: "new",
				Updated:        standupNow.Add(-5 * 24 * time.Hour),
			},
			{
				Issue:          jira.Issue{Key: "PROJ-5", Summary: "Ship docs", Status: "Done", Assignee: "Bob Example"},
				StatusCategory: "done",
				Updated:        standupNow.Add(-5 * 24 * time.Hour),
			},
		},
	}
}

// pressStandupText presses each key; "tab" and "shift+tab" walk people.
func pressStandupText(t *testing.T, model Model, keys ...string) Model {
	t.Helper()
	for _, key := range keys {
		switch key {
		case "tab":
			model, _ = pressStandupKey(t, model, tea.Key{Code: tea.KeyTab})
		case "shift+tab":
			model, _ = pressStandupKey(t, model, tea.Key{Code: tea.KeyTab, Mod: tea.ModShift})
		default:
			model, _ = pressStandupKey(t, model, tea.Key{Text: key, Code: []rune(key)[0]})
		}
	}
	return model
}

func reverseOrder(n int) []int {
	perm := make([]int, n)
	for index := range perm {
		perm[index] = n - 1 - index
	}
	return perm
}

func newStandupTestModel(t *testing.T, client *fakeIssueSearcher, options ...Option) Model {
	t.Helper()
	base := []Option{WithNow(func() time.Time { return standupNow }), WithDefaultBoardID(100)}
	model := NewModel(client, "project = PROJ", append(base, options...)...)
	t.Cleanup(model.workers.Stop)
	model.width = 120
	model.height = 40
	model.loading = false
	model.issues = []jira.Issue{{Key: "PROJ-1", Summary: "Wire up login", Status: "In Progress"}}
	return model
}

func pressStandupKey(t *testing.T, model Model, key tea.Key) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := model.Update(tea.KeyPressMsg(key))
	return updated.(Model), cmd
}

// openLoadedStandup presses S on the issue list and feeds the worker result
// back through Update, the same path the running program takes.
func openLoadedStandup(t *testing.T, model Model) Model {
	t.Helper()
	next, cmd := pressStandupKey(t, model, tea.Key{Text: "S", Code: 'S'})
	if !next.standupOpen || !next.standupLoading || cmd == nil {
		t.Fatalf("S should open standup and start loading: open=%v loading=%v cmd=%v", next.standupOpen, next.standupLoading, cmd != nil)
	}
	view := next.render()
	if !model.standupLoaded && !strings.Contains(view, "Loading standup") {
		t.Fatal("standup should show a loading state before Jira first answers")
	}
	if model.standupLoaded && !strings.Contains(view, "refreshing") {
		t.Fatal("reopened standup should keep the last report visible while refreshing")
	}
	if msg, ok := cmd().(workSubmittedMsg); !ok || msg.kind != worker.KindGetStandup {
		t.Fatalf("submit message = %#v", msg)
	}
	result, ok := next.waitForWorkerResult()().(workerResultMsg)
	if !ok || result.result.Kind != worker.KindGetStandup {
		t.Fatalf("worker result = %#v", result)
	}
	updated, _ := next.Update(result)
	next = updated.(Model)
	if next.standupLoading || next.standupErr != nil || !next.standupLoaded {
		t.Fatalf("standup after result: loading=%v err=%v loaded=%v", next.standupLoading, next.standupErr, next.standupLoaded)
	}
	return next
}

// openStandupWithBacklog opens standup and completes the default backlog load
// the sprint result starts.
func openStandupWithBacklog(t *testing.T, model Model) Model {
	t.Helper()
	next := openLoadedStandup(t, model)
	if !next.standupBacklogLoading || next.activeStandupBacklogReqID == 0 {
		t.Fatalf("the sprint result should start the default backlog load: loading=%v id=%d", next.standupBacklogLoading, next.activeStandupBacklogReqID)
	}
	// Update batches the load with the worker listener, so submit the active
	// request directly, as the running program's command would.
	return finishStandupBacklog(t, next, next.submitStandupBacklogLoad(next.activeStandupBacklogReqID))
}

// finishStandupBacklog runs a backlog load command and feeds the worker
// result back through Update.
func finishStandupBacklog(t *testing.T, model Model, cmd tea.Cmd) Model {
	t.Helper()
	if !model.standupBacklogLoaded && !strings.Contains(model.render(), "Backlog: loading") {
		t.Fatalf("a first backlog load should show a loading state:\n%s", model.render())
	}
	if msg, ok := cmd().(workSubmittedMsg); !ok || msg.kind != worker.KindGetStandup {
		t.Fatalf("submit message = %#v", msg)
	}
	updated, _ := model.Update(model.waitForWorkerResult()())
	return updated.(Model)
}

func TestStandupKeyShowsOnePersonLaneByColumn(t *testing.T) {
	client := standupFixtureClient()
	model := newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform"))

	next := openLoadedStandup(t, model)

	if len(client.standupJQLs) != 1 || client.standupJQLs[0] != "sprint = 300 AND cf[10001] = 10010 ORDER BY assignee ASC, updated DESC" {
		t.Fatalf("standup JQL = %v", client.standupJQLs)
	}
	if got := strings.Join(next.standupOrder, ","); got != "Ann Example,Bob Example,Unassigned" {
		t.Fatalf("lane order = %s", got)
	}
	view := next.render()
	for _, want := range []string{
		"Standup", "Sprint 42", "Team Platform",
		"1 moved", "3 in progress", "1 blocked", "1 stale",
		"Ann Example", "Bob Example", "Unassigned", "1/3",
		"To Do (0)", "In Progress (2)", "Done (0)",
		"> PROJ-2", "BLOCKED", "STALE 4d", "PROJ-1", "MOVED",
		"Blocked: flagged",
		"tab person", "s shuffle", "enter open", "esc back",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("standup view missing %q:\n%s", want, view)
		}
	}
	for _, other := range []string{"PROJ-3", "PROJ-4"} {
		if strings.Contains(view, other) {
			t.Fatalf("only the focused person's lane should show, found %s:\n%s", other, view)
		}
	}
	if strings.Contains(view, "No team configured") || strings.Contains(view, "No board configured") {
		t.Fatalf("configured team and board should not show fallback notices:\n%s", view)
	}
	if activeKeyContext(next) != keyContextStandup {
		t.Fatalf("key context = %q", activeKeyContext(next))
	}
}

func TestStandupWalksPeopleAndColumns(t *testing.T) {
	next := openLoadedStandup(t, newStandupTestModel(t, standupFixtureClient()))

	next = pressStandupText(t, next, "tab")
	view := next.render()
	if next.standupFocusedName() != "Bob Example" || !strings.Contains(view, "2/3") || !strings.Contains(view, "> PROJ-4") {
		t.Fatalf("tab should focus Bob on his first card:\n%s", view)
	}
	next = pressStandupText(t, next, "l")
	if view := next.render(); !strings.Contains(view, "> PROJ-5") || !strings.Contains(view, "Done (1)") {
		t.Fatalf("l should skip the empty In Progress column to Done:\n%s", view)
	}
	next = pressStandupText(t, next, "h")
	if item, _ := next.standupSelectedItem(); item.Issue.Key != "PROJ-4" {
		t.Fatalf("h should return to To Do, selected %s", item.Issue.Key)
	}

	next = pressStandupText(t, next, "tab", "tab")
	if next.standupFocusedName() != "Unassigned" || !strings.Contains(next.render(), "> PROJ-3") {
		t.Fatalf("tab past the last person should stay on Unassigned, focused %q", next.standupFocusedName())
	}
	next = pressStandupText(t, next, "shift+tab", "shift+tab", "shift+tab")
	if next.standupFocusedName() != "Ann Example" {
		t.Fatalf("shift+tab should walk back to the first person, focused %q", next.standupFocusedName())
	}
	next = pressStandupText(t, next, "j")
	if item, _ := next.standupSelectedItem(); item.Issue.Key != "PROJ-1" {
		t.Fatalf("j should select the next card in the column, selected %s", item.Issue.Key)
	}
}

func TestStandupShuffleKeepsOrderForTheSession(t *testing.T) {
	next := openLoadedStandup(t, newStandupTestModel(t, standupFixtureClient()))
	next.standupPerm = reverseOrder

	next = pressStandupText(t, next, "tab", "s")
	if got := strings.Join(next.standupOrder, ","); got != "Bob Example,Ann Example,Unassigned" {
		t.Fatalf("shuffled order = %s, want people reordered with Unassigned last", got)
	}
	if next.standupLane != 0 || next.standupFocusedName() != "Bob Example" {
		t.Fatalf("shuffle should focus the first person, focused %q", next.standupFocusedName())
	}

	// A refresh and a reopen keep the shuffled order.
	next, cmd := pressStandupKey(t, next, tea.Key{Text: "r", Code: 'r'})
	cmd()
	updated, _ := next.Update(next.waitForWorkerResult()())
	next = updated.(Model)
	next = pressStandupText(t, next, "tab")
	next, _ = pressStandupKey(t, next, tea.Key{Text: "esc", Code: tea.KeyEsc})
	next = openLoadedStandup(t, next)
	if got := strings.Join(next.standupOrder, ","); got != "Bob Example,Ann Example,Unassigned" {
		t.Fatalf("order after refresh and reopen = %s", got)
	}
	if next.standupFocusedName() != "Ann Example" {
		t.Fatalf("focus should stay on the same person across a reload, focused %q", next.standupFocusedName())
	}
}

func TestStandupUsesBoardColumns(t *testing.T) {
	client := standupFixtureClient()
	client.boardColumns = []jira.BoardColumn{
		{Name: "To Do", StatusIDs: []string{"1"}},
		{Name: "In Progress", StatusIDs: []string{"3"}},
		{Name: "Review", StatusIDs: []string{"10002"}},
		{Name: "Done", StatusIDs: []string{"10003"}},
	}
	client.standupIssues[0].StatusID = "10002"
	client.standupIssues[0].Status = "In Review"
	client.standupIssues[1].StatusID = "3"

	next := openLoadedStandup(t, newStandupTestModel(t, client))

	view := next.render()
	for _, want := range []string{"To Do (0)", "In Progress (1)", "Review (1)", "Done (0)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("board columns missing %q:\n%s", want, view)
		}
	}
}

func TestStandupWithoutTeamShowsWholeSprintNotice(t *testing.T) {
	client := standupFixtureClient()
	model := newStandupTestModel(t, client)

	next := openLoadedStandup(t, model)

	if len(client.standupJQLs) != 1 || strings.Contains(client.standupJQLs[0], "cf[") {
		t.Fatalf("standup JQL without a team should cover the whole sprint: %v", client.standupJQLs)
	}
	view := next.render()
	if !strings.Contains(view, "No team configured") || !strings.Contains(view, "showing the whole sprint") {
		t.Fatalf("missing no-team notice:\n%s", view)
	}
}

func TestStandupShowsLoadErrorWithRetry(t *testing.T) {
	client := standupFixtureClient()
	client.sprintPage = jira.SprintPage{}
	model := newStandupTestModel(t, client)

	next, cmd := pressStandupKey(t, model, tea.Key{Text: "S", Code: 'S'})
	cmd()
	updated, _ := next.Update(next.waitForWorkerResult()())
	next = updated.(Model)

	view := next.render()
	if !strings.Contains(view, "no active sprint found for board 100") || !strings.Contains(view, "r retry") {
		t.Fatalf("missing load error:\n%s", view)
	}
	next, cmd = pressStandupKey(t, next, tea.Key{Text: "r", Code: 'r'})
	if !next.standupLoading || cmd == nil {
		t.Fatal("r should retry the standup load")
	}
}

func TestStandupEnterOpensDetailAndEscReturnsToStandup(t *testing.T) {
	model := newStandupTestModel(t, standupFixtureClient())
	next := openLoadedStandup(t, model)

	// Lanes run Ann, Bob, Unassigned; PROJ-3 is the only unassigned ticket.
	next = pressStandupText(t, next, "tab", "tab")
	if !strings.Contains(next.render(), "> PROJ-3") {
		t.Fatal("selected card should show the cursor")
	}

	next, cmd := pressStandupKey(t, next, tea.Key{Text: "enter", Code: tea.KeyEnter})
	if cmd == nil || next.mode != modeDetail || next.standupOpen {
		t.Fatalf("enter should open ticket detail: mode=%v standupOpen=%v", next.mode, next.standupOpen)
	}
	if next.detailRequestKey != "PROJ-3" || len(next.issues) != 2 {
		t.Fatalf("detail key = %q issues = %#v", next.detailRequestKey, next.issues)
	}

	next, _ = pressStandupKey(t, next, tea.Key{Text: "esc", Code: tea.KeyEsc})
	if !next.standupOpen || next.mode != modeTable {
		t.Fatalf("esc from detail should return to standup: open=%v mode=%v", next.standupOpen, next.mode)
	}
	if len(next.issues) != 1 || next.selected != 0 {
		t.Fatalf("issue list should be restored: issues=%#v selected=%d", next.issues, next.selected)
	}
	if next.standupFocusedName() != "Unassigned" {
		t.Fatalf("standup focus should be kept, got %q", next.standupFocusedName())
	}

	next, _ = pressStandupKey(t, next, tea.Key{Text: "esc", Code: tea.KeyEsc})
	if next.standupOpen {
		t.Fatal("esc on standup should return to the issue list")
	}
	if view := next.render(); strings.Contains(view, "tab person") {
		t.Fatalf("issue list should render after leaving standup:\n%s", view)
	}

	// Opening a ticket already in the issue list does not duplicate it.
	next = openLoadedStandup(t, next)
	next = pressStandupText(t, next, "shift+tab", "shift+tab", "j")
	next, _ = pressStandupKey(t, next, tea.Key{Text: "enter", Code: tea.KeyEnter})
	if next.detailRequestKey != "PROJ-1" || len(next.issues) != 1 {
		t.Fatalf("detail key = %q issues = %#v", next.detailRequestKey, next.issues)
	}
}

func TestStandupOnStartOpensStandupBeforeFirstLoad(t *testing.T) {
	model := NewModel(standupFixtureClient(), "project = PROJ", WithStandupOnStart())
	defer model.workers.Stop()

	if !model.standupOpen || !model.standupLoading || model.activeStandupReqID == model.activeRequestID {
		t.Fatalf("standup on start: open=%v loading=%v standupReq=%d searchReq=%d", model.standupOpen, model.standupLoading, model.activeStandupReqID, model.activeRequestID)
	}
	view := model.render()
	if !strings.Contains(view, "Loading standup") || !strings.Contains(view, "No board configured") {
		t.Fatalf("startup standup view:\n%s", view)
	}
}

func TestIssueListHelpAdvertisesStandupKey(t *testing.T) {
	model := newStandupTestModel(t, standupFixtureClient())
	model.helpOpen = true
	model.height = 80
	if view := model.render(); !strings.Contains(view, "Open the team standup") {
		t.Fatalf("issue list help should list the standup key:\n%s", view)
	}
}

func TestStandupDetailSurvivesIssueListRefresh(t *testing.T) {
	model := newStandupTestModel(t, standupFixtureClient())
	next := openLoadedStandup(t, model)
	next = pressStandupText(t, next, "tab", "tab")
	next, _ = pressStandupKey(t, next, tea.Key{Text: "enter", Code: tea.KeyEnter})
	if next.detailRequestKey != "PROJ-3" {
		t.Fatalf("detail key = %q", next.detailRequestKey)
	}

	// A background refresh of the issue list, which never held PROJ-3.
	next.activeRequestID = 99
	updated, _ := next.Update(workerResultMsg{result: worker.Result{
		ID:   99,
		Kind: worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{
			Query:    next.activeIssueSearchRequest(),
			Issues:   []jira.Issue{{Key: "PROJ-1", Summary: "Wire up login"}, {Key: "PROJ-9", Summary: "Other"}},
			SyncedAt: standupNow,
		},
	}})
	next = updated.(Model)

	selected, ok := next.selectedIssue()
	if !ok || selected.Key != "PROJ-3" || next.detailRequestKey != "PROJ-3" || next.mode != modeDetail {
		t.Fatalf("refresh swapped the open ticket: selected=%q detail=%q mode=%v", selected.Key, next.detailRequestKey, next.mode)
	}

	next, _ = pressStandupKey(t, next, tea.Key{Text: "esc", Code: tea.KeyEsc})
	if !next.standupOpen {
		t.Fatal("esc should return to standup")
	}
	keys := make([]string, 0, len(next.issues))
	for _, issue := range next.issues {
		keys = append(keys, issue.Key)
	}
	if strings.Join(keys, ",") != "PROJ-1,PROJ-9" {
		t.Fatalf("issue list after esc = %v, want the refreshed list without PROJ-3", keys)
	}
}

func TestStandupVisitEndsWhenTicketIsCreatedFromDetail(t *testing.T) {
	model := newStandupTestModel(t, standupFixtureClient())
	next := openLoadedStandup(t, model)
	next = pressStandupText(t, next, "tab", "tab")
	next, _ = pressStandupKey(t, next, tea.Key{Text: "enter", Code: tea.KeyEnter})
	if next.detailRequestKey != "PROJ-3" {
		t.Fatalf("detail key = %q", next.detailRequestKey)
	}

	// A follow-up ticket created from the standup-opened detail.
	next.createOpen = true
	next.createSubmitting = true
	next.activeCreateIssueReqID = 77
	updated, _ := next.Update(workerResultMsg{result: worker.Result{
		ID:          77,
		Kind:        worker.KindCreateIssue,
		CreateIssue: &worker.CreateIssueResult{Issue: jira.Issue{Key: "PROJ-10", Summary: "Follow-up"}},
	}})
	next = updated.(Model)

	issueKeys := func(m Model) string {
		keys := make([]string, 0, len(m.issues))
		for _, issue := range m.issues {
			keys = append(keys, issue.Key)
		}
		return strings.Join(keys, ",")
	}
	if next.mode != modeTable || next.standupOpen {
		t.Fatalf("create should land on the issue list: mode=%v standupOpen=%v", next.mode, next.standupOpen)
	}
	if got := issueKeys(next); got != "PROJ-10,PROJ-1" {
		t.Fatalf("issue list after create = %v, want the new ticket without the standup visit's PROJ-3", got)
	}

	next.activeRequestID = 99
	updated, _ = next.Update(workerResultMsg{result: worker.Result{
		ID:   99,
		Kind: worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{
			Query:    next.activeIssueSearchRequest(),
			Issues:   []jira.Issue{{Key: "PROJ-1", Summary: "Wire up login"}, {Key: "PROJ-10", Summary: "Follow-up"}},
			SyncedAt: standupNow,
		},
	}})
	next = updated.(Model)
	if got := issueKeys(next); strings.Contains(got, "PROJ-3") {
		t.Fatalf("refresh re-added the finished standup visit's ticket: %v", got)
	}

	next, _ = pressStandupKey(t, next, tea.Key{Text: "enter", Code: tea.KeyEnter})
	if next.mode != modeDetail {
		t.Fatalf("enter should open a ticket detail, mode=%v", next.mode)
	}
	next, _ = pressStandupKey(t, next, tea.Key{Text: "esc", Code: tea.KeyEsc})
	if next.standupOpen || next.mode != modeTable {
		t.Fatalf("esc from an unrelated detail should return to the issue list: standupOpen=%v mode=%v", next.standupOpen, next.mode)
	}
}

func TestStandupTabWalksPeopleWithoutSwitchingSavedViews(t *testing.T) {
	model := newStandupTestModel(t, standupFixtureClient(), WithViews([]config.IssueView{
		{Name: "Mine", JQL: "project = PROJ"},
		{Name: "Team", JQL: "project = TEAM"},
	}, "Mine"))
	next := openLoadedStandup(t, model)
	view, jql := next.view, next.jql

	next = pressStandupText(t, next, "tab")
	if next.standupFocusedName() != "Bob Example" || next.view != view || next.jql != jql || !next.standupOpen {
		t.Fatalf("tab on standup: focused=%q view=%d jql=%q open=%v", next.standupFocusedName(), next.view, next.jql, next.standupOpen)
	}
	next, _ = pressStandupKey(t, next, tea.Key{Code: tea.KeyTab, Mod: tea.ModShift})
	if next.standupFocusedName() != "Ann Example" || next.view != view {
		t.Fatalf("shift+tab on standup: focused=%q view=%d", next.standupFocusedName(), next.view)
	}
	next = pressStandupText(t, next, "n")
	if next.standupFocusedName() != "Ann Example" {
		t.Fatalf("n no longer changes person, focused=%q", next.standupFocusedName())
	}
}

// pressStandupBacklog presses b and, when it starts a backlog load, feeds the
// worker result back through Update.
func pressStandupBacklog(t *testing.T, model Model) Model {
	t.Helper()
	next, cmd := pressStandupKey(t, model, tea.Key{Text: "b", Code: 'b'})
	if cmd == nil {
		return next
	}
	return finishStandupBacklog(t, next, cmd)
}

func backlogFixture() []jira.StandupIssue {
	return []jira.StandupIssue{{
		Issue:          jira.Issue{Key: "PROJ-90", Summary: "Hotfix from backlog", Status: "In Progress", Assignee: "Bob Example"},
		StatusCategory: "indeterminate",
		Updated:        standupNow.Add(-time.Hour),
		History: []jira.ChangeHistory{{
			Author:  "Bob Example",
			Created: standupNow.Add(-time.Hour),
			Items:   []jira.ChangeItem{{Field: "status", From: "To Do", To: "In Progress"}},
		}},
	}}
}

func TestStandupBacklogShownByDefaultAndBTogglesWithoutRefetching(t *testing.T) {
	client := standupFixtureClient()
	client.standupBacklogIssues = backlogFixture()
	model := newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform"))

	next := openStandupWithBacklog(t, model)

	if len(client.standupJQLs) != 2 {
		t.Fatalf("standup JQLs = %v", client.standupJQLs)
	}
	want := `cf[10001] = 10010 AND (sprint is EMPTY OR sprint not in openSprints() OR sprint in futureSprints()) AND (updated >= "-1440m" OR statusCategory = "In Progress") ORDER BY updated DESC`
	if client.standupJQLs[1] != want {
		t.Fatalf("backlog JQL = %q, want %q", client.standupJQLs[1], want)
	}
	if !next.standupBacklogShown || !next.standupBacklogLoaded || next.standupBacklogErr != nil {
		t.Fatalf("backlog shown=%v loaded=%v err=%v", next.standupBacklogShown, next.standupBacklogLoaded, next.standupBacklogErr)
	}
	next = pressStandupText(t, next, "tab", "l")
	view := next.render()
	for _, want := range []string{"Backlog: shown · 1 across team", "Bob Example +1", "PROJ-90", "BACKLOG", "1 backlog", "Backlog: not in an active sprint", "b backlog"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}

	next = pressStandupBacklog(t, next)
	if view := next.render(); next.standupBacklogShown || strings.Contains(view, "PROJ-90") || strings.Contains(view, "+1") || !strings.Contains(view, "Backlog: hidden") {
		t.Fatalf("b should hide the backlog:\n%s", next.render())
	}
	next = pressStandupBacklog(t, next)
	if len(client.standupJQLs) != 2 || !strings.Contains(next.render(), "PROJ-90") {
		t.Fatalf("showing again should reuse the fetched backlog: JQLs=%v", client.standupJQLs)
	}
}

func TestStandupBacklogRefreshesWithSprintWhileShown(t *testing.T) {
	client := standupFixtureClient()
	client.standupBacklogIssues = backlogFixture()
	model := newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform"))
	next := openStandupWithBacklog(t, model)

	next = openLoadedStandup(t, next.closeStandupForTest())
	if !next.standupBacklogLoading || len(client.standupJQLs) != 3 {
		t.Fatalf("sprint reload while shown should refetch the backlog: loading=%v JQLs=%v", next.standupBacklogLoading, client.standupJQLs)
	}
	if !strings.Contains(next.render(), "refreshing") || next.standupReport.Backlog != 1 {
		t.Fatalf("previous backlog should stay visible while refreshing:\n%s", next.render())
	}
}

func TestStandupBacklogWithoutScopeIsANoteNotAFailure(t *testing.T) {
	client := standupFixtureClient()
	model := newStandupTestModel(t, client)
	next := openStandupWithBacklog(t, model)

	view := next.render()
	if !strings.Contains(view, "Backlog: unavailable") || !strings.Contains(view, "team or project") || strings.Contains(view, "Backlog failed") {
		t.Fatalf("missing backlog scope note:\n%s", view)
	}
	if len(client.standupJQLs) != 1 {
		t.Fatalf("no backlog search should run without a scope: %v", client.standupJQLs)
	}
}

func TestStandupBacklogHiddenBeforeLoadSkipsTheFetch(t *testing.T) {
	client := standupFixtureClient()
	client.standupBacklogIssues = backlogFixture()
	model := newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform"), WithStandupOnStart())

	next, cmd := pressStandupKey(t, model, tea.Key{Text: "b", Code: 'b'})
	if cmd != nil || next.standupBacklogShown || next.standupBacklogLoading {
		t.Fatalf("b before the sprint loads should only record the choice: cmd=%v shown=%v loading=%v", cmd != nil, next.standupBacklogShown, next.standupBacklogLoading)
	}
	next.submitStandupLoad(next.activeStandupReqID)()
	updated, _ := next.Update(next.waitForWorkerResult()())
	next = updated.(Model)
	if next.activeStandupBacklogReqID != 0 || next.standupBacklogLoading || !strings.Contains(next.render(), "Backlog: hidden") {
		t.Fatalf("a backlog hidden before load should not be fetched: id=%d loading=%v\n%s", next.activeStandupBacklogReqID, next.standupBacklogLoading, next.render())
	}
}

// closeStandupForTest returns to the issue list so S can reopen standup.
func (m Model) closeStandupForTest() Model {
	m.standupOpen = false
	return m
}

func TestStandupBacklogSaysWhenTheCapWasHit(t *testing.T) {
	client := standupFixtureClient()
	issues := make([]jira.StandupIssue, 0, standup.DefaultBacklogMaxResults)
	for index := range standup.DefaultBacklogMaxResults {
		issue := backlogFixture()[0]
		issue.Key = fmt.Sprintf("PROJ-%d", 1000+index)
		issues = append(issues, issue)
	}
	client.standupBacklogIssues = issues
	model := newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform"))
	full := openStandupWithBacklog(t, model)
	if view := full.render(); !strings.Contains(view, "truncated") {
		t.Fatalf("a backlog at the cap should say it was truncated:\n%s", view)
	}

	client.standupBacklogIssues = backlogFixture()
	partial := openStandupWithBacklog(t, newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform")))
	if view := partial.render(); strings.Contains(view, "truncated") {
		t.Fatalf("a backlog under the cap should not say truncated:\n%s", view)
	}
}

// TestStandupBacklogCountsReadAsTeamTotalAndPerPerson covers a header total
// that differs from the focused lane's count: two backlog tickets for Bob and
// one for Ann must read as "3 across team", "Bob Example +2", "Ann Example +1",
// and Bob's lane title "2 backlog", so no count looks like a contradiction.
func TestStandupBacklogCountsReadAsTeamTotalAndPerPerson(t *testing.T) {
	client := standupFixtureClient()
	backlog := backlogFixture()
	second := backlog[0]
	second.Key, second.Summary = "PROJ-91", "Second backlog fix"
	third := backlog[0]
	third.Key, third.Summary, third.Assignee = "PROJ-92", "Ann backlog fix", "Ann Example"
	client.standupBacklogIssues = append(backlog, second, third)
	model := newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform"))
	next := openStandupWithBacklog(t, model)
	next = pressStandupText(t, next, "tab")

	view := next.render()
	for _, want := range []string{"Backlog: shown · 3 across team", "Ann Example +1", "Bob Example +2", "2 backlog"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Unassigned +") {
		t.Fatalf("people without backlog tickets should not get a count:\n%s", view)
	}
}
