package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/jira"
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
		},
	}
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
	if !model.standupLoaded && !strings.Contains(view, "Loading the active sprint") {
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

func TestStandupKeyLoadsTeamSprintGroupedByPerson(t *testing.T) {
	client := standupFixtureClient()
	model := newStandupTestModel(t, client, WithDefaultTeam("customfield_10001", "10010", "Team Platform"))

	next := openLoadedStandup(t, model)

	if len(client.standupJQLs) != 1 || client.standupJQLs[0] != "sprint = 300 AND cf[10001] = 10010 ORDER BY assignee ASC, updated DESC" {
		t.Fatalf("standup JQL = %v", client.standupJQLs)
	}
	view := next.render()
	for _, want := range []string{
		"Standup", "Sprint 42", "Team Platform",
		"1 moved", "3 in progress", "1 blocked", "1 stale",
		"Ann Example", "Moved", "Still open", "PROJ-1", "To Do → In Progress",
		"PROJ-2", "BLOCKED", "Blocked: flagged", "STALE 4d",
		"Unassigned", "PROJ-3",
		"enter open", "r refresh", "esc back",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("standup view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "No team configured") || strings.Contains(view, "No board configured") {
		t.Fatalf("configured team and board should not show fallback notices:\n%s", view)
	}
	if strings.Count(view, "STALE") != 1 {
		t.Fatalf("PROJ-3 has been idle one weekday, below the 2-day default, and must not be flagged:\n%s", view)
	}
	if strings.Index(view, "Ann Example") > strings.Index(view, "Unassigned") {
		t.Fatal("Unassigned should be listed after named people")
	}
	if activeKeyContext(next) != keyContextStandup {
		t.Fatalf("key context = %q", activeKeyContext(next))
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

	// Items run PROJ-1 (moved), PROJ-2 (open), PROJ-3 (unassigned, open).
	next, _ = pressStandupKey(t, next, tea.Key{Text: "j", Code: 'j'})
	next, _ = pressStandupKey(t, next, tea.Key{Text: "j", Code: 'j'})
	if next.standupSelected != 2 {
		t.Fatalf("selected = %d", next.standupSelected)
	}
	if !strings.Contains(next.render(), "> PROJ-3") {
		t.Fatal("selected standup row should show the cursor")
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
	if next.standupSelected != 2 {
		t.Fatalf("standup selection should be kept, got %d", next.standupSelected)
	}

	next, _ = pressStandupKey(t, next, tea.Key{Text: "esc", Code: tea.KeyEsc})
	if next.standupOpen {
		t.Fatal("esc on standup should return to the issue list")
	}
	if view := next.render(); strings.Contains(view, "Still open") {
		t.Fatalf("issue list should render after leaving standup:\n%s", view)
	}

	// Opening a ticket already in the issue list does not duplicate it.
	next = openLoadedStandup(t, next)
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
	if !strings.Contains(view, "Loading the active sprint") || !strings.Contains(view, "No board configured") {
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
	next, _ = pressStandupKey(t, next, tea.Key{Text: "j", Code: 'j'})
	next, _ = pressStandupKey(t, next, tea.Key{Text: "j", Code: 'j'})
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
	next, _ = pressStandupKey(t, next, tea.Key{Text: "j", Code: 'j'})
	next, _ = pressStandupKey(t, next, tea.Key{Text: "j", Code: 'j'})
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
