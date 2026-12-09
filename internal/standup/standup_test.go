package standup

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jcharette/jira-tui/internal/jira"
)

var testZone = time.FixedZone("UTC-5", -5*60*60)

// at builds a timestamp in December 2026, where the 4th is a Friday and the
// 7th is a Monday.
func at(day int, hour int, minute int) time.Time {
	return time.Date(2026, time.December, day, hour, minute, 0, 0, testZone)
}

func TestFixtureCalendar(t *testing.T) {
	if at(4, 0, 0).Weekday() != time.Friday || at(7, 0, 0).Weekday() != time.Monday {
		t.Fatalf("fixture calendar drifted: Dec 4 = %s, Dec 7 = %s", at(4, 0, 0).Weekday(), at(7, 0, 0).Weekday())
	}
}

func inProgress(key string, assignee string, updated time.Time) jira.StandupIssue {
	return jira.StandupIssue{
		Issue:          jira.Issue{Key: key, Summary: "Work on " + key, Status: "In Progress", Assignee: assignee},
		StatusCategory: "indeterminate",
		Updated:        updated,
	}
}

func withStatusChange(issue jira.StandupIssue, when time.Time, from string, to string) jira.StandupIssue {
	issue.History = append(issue.History, jira.ChangeHistory{
		Author:  "A Developer",
		Created: when,
		Items:   []jira.ChangeItem{{Field: "status", From: from, To: to}},
	})
	if when.After(issue.Updated) {
		issue.Updated = when
	}
	return issue
}

func groupNames(report Report) []string {
	names := make([]string, 0, len(report.Groups))
	for _, group := range report.Groups {
		names = append(names, group.Assignee)
	}
	return names
}

func itemKeys(items []Item) []string {
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Issue.Key)
	}
	return keys
}

func findGroup(t *testing.T, report Report, assignee string) Group {
	t.Helper()
	for _, group := range report.Groups {
		if group.Assignee == assignee {
			return group
		}
	}
	t.Fatalf("no group %q in %v", assignee, groupNames(report))
	return Group{}
}

func TestBuildGroupsByAssigneeWithUnassignedLast(t *testing.T) {
	now := at(8, 10, 0)
	report := Build([]jira.StandupIssue{
		inProgress("PROJ-1", "Zed Example", now.Add(-time.Hour)),
		inProgress("PROJ-2", "Unassigned", now.Add(-time.Hour)),
		inProgress("PROJ-3", "alice Example", now.Add(-time.Hour)),
		inProgress("PROJ-4", "Bob Example", now.Add(-time.Hour)),
		inProgress("PROJ-5", "", now.Add(-time.Hour)),
		inProgress("PROJ-6", "Bob Example", now.Add(-2*time.Hour)),
	}, Options{Now: now})

	want := []string{"alice Example", "Bob Example", "Zed Example", UnassignedName}
	if got := groupNames(report); !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %v, want %v", got, want)
	}
	if got := itemKeys(report.Items()); !reflect.DeepEqual(got, []string{"PROJ-3", "PROJ-4", "PROJ-6", "PROJ-1", "PROJ-2", "PROJ-5"}) {
		t.Fatalf("items = %v", got)
	}
}

func TestBuildMovedUses24HourWindow(t *testing.T) {
	now := at(8, 10, 0) // Tuesday
	moved := withStatusChange(inProgress("PROJ-1", "Ann", at(6, 0, 0)), at(7, 11, 0), "To Do", "In Progress")
	old := withStatusChange(inProgress("PROJ-2", "Ann", at(6, 0, 0)), at(7, 9, 0), "To Do", "In Progress")
	commented := inProgress("PROJ-3", "Ann", at(8, 9, 30))

	report := Build([]jira.StandupIssue{moved, old, commented}, Options{Now: now})

	if want := at(7, 10, 0); !report.WindowStart.Equal(want) {
		t.Fatalf("window start = %s, want %s", report.WindowStart, want)
	}
	group := findGroup(t, report, "Ann")
	if got := itemKeys(group.Moved); !reflect.DeepEqual(got, []string{"PROJ-3", "PROJ-1"}) {
		t.Fatalf("moved = %v (newest first)", got)
	}
	if got := itemKeys(group.Open); !reflect.DeepEqual(got, []string{"PROJ-2"}) {
		t.Fatalf("open = %v", got)
	}
	if got := group.Moved[1].Changes; len(got) != 1 || got[0].Text != "To Do → In Progress" || got[0].Author != "A Developer" {
		t.Fatalf("status change = %#v", got)
	}
	if got := group.Moved[0].Changes; len(got) != 1 || !strings.Contains(got[0].Text, "comment or other activity") {
		t.Fatalf("update without changelog = %#v", got)
	}
	if report.Moved != 2 || report.InProgress != 3 {
		t.Fatalf("counts moved=%d inProgress=%d", report.Moved, report.InProgress)
	}
}

func TestBuildMondayWindowReachesBackToFriday(t *testing.T) {
	now := at(7, 10, 0) // Monday
	friday := withStatusChange(inProgress("PROJ-1", "Ann", at(3, 0, 0)), at(4, 11, 0), "In Progress", "In Review")
	early := withStatusChange(inProgress("PROJ-2", "Ann", at(3, 0, 0)), at(4, 9, 0), "To Do", "In Progress")

	report := Build([]jira.StandupIssue{friday, early}, Options{Now: now})

	if want := at(4, 10, 0); !report.WindowStart.Equal(want) {
		t.Fatalf("window start = %s, want Friday 10:00 %s", report.WindowStart, want)
	}
	group := findGroup(t, report, "Ann")
	if got := itemKeys(group.Moved); !reflect.DeepEqual(got, []string{"PROJ-1"}) {
		t.Fatalf("moved = %v", got)
	}
	if got := itemKeys(group.Open); !reflect.DeepEqual(got, []string{"PROJ-2"}) {
		t.Fatalf("open = %v", got)
	}
}

func TestBuildSummarizesNonStatusFieldsByName(t *testing.T) {
	now := at(8, 10, 0)
	issue := inProgress("PROJ-1", "Ann", at(8, 9, 0))
	issue.History = []jira.ChangeHistory{{
		Created: at(8, 9, 0),
		Items: []jira.ChangeItem{
			{Field: "description", From: "a very long old description", To: "a very long new description"},
			{Field: "status", From: "In Progress", To: "In Review"},
			{Field: "labels", To: "backend"},
			{Field: "Description"},
		},
	}}
	report := Build([]jira.StandupIssue{issue}, Options{Now: now})
	changes := findGroup(t, report, "Ann").Moved[0].Changes
	if len(changes) != 1 || changes[0].Text != "In Progress → In Review; updated description, labels" {
		t.Fatalf("changes = %#v", changes)
	}
}

func TestBuildFlagsBlockedTickets(t *testing.T) {
	now := at(8, 10, 0)
	flagged := inProgress("PROJ-1", "Ann", at(8, 9, 0))
	flagged.Flagged = true
	linked := inProgress("PROJ-2", "Ann", at(8, 9, 0))
	linked.BlockedBy = []string{"PROJ-9", "PROJ-10"}
	blockedTodo := jira.StandupIssue{
		Issue:          jira.Issue{Key: "PROJ-3", Status: "To Do", Assignee: "Ann"},
		StatusCategory: "new",
		Updated:        at(1, 9, 0),
		Flagged:        true,
	}
	idleTodo := jira.StandupIssue{
		Issue:          jira.Issue{Key: "PROJ-4", Status: "To Do", Assignee: "Ann"},
		StatusCategory: "new",
		Updated:        at(1, 9, 0),
	}
	oldDone := jira.StandupIssue{
		Issue:          jira.Issue{Key: "PROJ-5", Status: "Done", Assignee: "Ann"},
		StatusCategory: "done",
		Updated:        at(1, 9, 0),
	}
	newlyDone := withStatusChange(jira.StandupIssue{
		Issue:          jira.Issue{Key: "PROJ-6", Status: "Done", Assignee: "Ann"},
		StatusCategory: "done",
		Updated:        at(1, 9, 0),
	}, at(8, 8, 0), "In Review", "Done")

	report := Build([]jira.StandupIssue{flagged, linked, blockedTodo, idleTodo, oldDone, newlyDone}, Options{Now: now})

	group := findGroup(t, report, "Ann")
	byKey := map[string]Item{}
	for _, item := range append(append([]Item{}, group.Moved...), group.Open...) {
		byKey[item.Issue.Key] = item
	}
	for _, key := range []string{"PROJ-4", "PROJ-5"} {
		if _, ok := byKey[key]; ok {
			t.Fatalf("%s should be left out: not moved, not in progress, not blocked", key)
		}
	}
	if item := byKey["PROJ-1"]; !item.Blocked || item.BlockedReason != "flagged" {
		t.Fatalf("PROJ-1 = %#v", item)
	}
	if item := byKey["PROJ-2"]; !item.Blocked || item.BlockedReason != "blocked by PROJ-9, PROJ-10" {
		t.Fatalf("PROJ-2 = %#v", item)
	}
	if item, ok := byKey["PROJ-3"]; !ok || !item.Blocked || item.Moved || item.Stale {
		t.Fatalf("blocked To Do ticket should stay visible in Open without a stale flag: %#v", item)
	}
	if item := byKey["PROJ-6"]; !item.Moved || item.Changes[0].Text != "In Review → Done" {
		t.Fatalf("ticket finished in the window should show as moved: %#v", item)
	}
	if report.Blocked != 3 {
		t.Fatalf("blocked count = %d", report.Blocked)
	}
}

func TestBuildFlagsStaleInProgressSkippingWeekends(t *testing.T) {
	now := at(7, 10, 0) // Monday
	thursday := inProgress("PROJ-1", "Ann", at(3, 10, 0))
	friday := inProgress("PROJ-2", "Ann", at(4, 9, 0))
	review := jira.StandupIssue{
		Issue:          jira.Issue{Key: "PROJ-3", Status: "To Do", Assignee: "Ann"},
		StatusCategory: "new",
		Updated:        at(1, 9, 0),
		BlockedBy:      []string{"PROJ-9"},
	}

	report := Build([]jira.StandupIssue{friday, thursday, review}, Options{Now: now})

	group := findGroup(t, report, "Ann")
	byKey := map[string]Item{}
	for _, item := range group.Open {
		byKey[item.Issue.Key] = item
	}
	if item := byKey["PROJ-1"]; !item.Stale || item.IdleDays != 2 {
		t.Fatalf("Thursday 10:00 to Monday 10:00 is two weekdays idle: %#v", item)
	}
	if item := byKey["PROJ-2"]; item.Stale || item.IdleDays != 1 {
		t.Fatalf("Friday 09:00 to Monday 10:00 is one weekday idle, not stale: %#v", item)
	}
	if got := itemKeys(group.Open); !reflect.DeepEqual(got, []string{"PROJ-3", "PROJ-1", "PROJ-2"}) {
		t.Fatalf("open order = %v, want blocked, then stale, then oldest update", got)
	}
	if report.Stale != 1 {
		t.Fatalf("stale count = %d", report.Stale)
	}

	strict := Build([]jira.StandupIssue{friday}, Options{Now: now, StaleDays: 1})
	if item := findGroup(t, strict, "Ann").Open[0]; !item.Stale {
		t.Fatalf("stale_days = 1 should flag a ticket idle one weekday: %#v", item)
	}
}

func TestBusinessDurationIgnoresWeekend(t *testing.T) {
	if got := BusinessDuration(at(4, 18, 0), at(7, 6, 0)); got != 12*time.Hour {
		t.Fatalf("Friday 18:00 to Monday 06:00 = %s, want 12h", got)
	}
	if got := BusinessDuration(at(5, 9, 0), at(6, 9, 0)); got != 0 {
		t.Fatalf("weekend-only span = %s, want 0", got)
	}
	if got := BusinessDuration(at(8, 9, 0), at(7, 9, 0)); got != 0 {
		t.Fatalf("reversed span = %s, want 0", got)
	}
}

func TestWindowStartFromWeekend(t *testing.T) {
	if got, want := WindowStart(at(5, 12, 0), 24*time.Hour), at(4, 0, 0); !got.Equal(want) {
		t.Fatalf("Saturday noon window start = %s, want %s", got, want)
	}
	if got, want := WindowStart(at(7, 0, 0), 24*time.Hour), at(4, 0, 0); !got.Equal(want) {
		t.Fatalf("Monday midnight window start = %s, want %s", got, want)
	}
}

type fakeClient struct {
	sprints  jira.SprintPage
	boardID  int
	jql      string
	since    time.Time
	issues   []jira.StandupIssue
	sprintEr error
}

func (f *fakeClient) GetBoardSprints(_ context.Context, boardID int, _ []string, _, _ int) (jira.SprintPage, error) {
	f.boardID = boardID
	return f.sprints, f.sprintEr
}

func (f *fakeClient) SearchStandupIssues(_ context.Context, jql string, since time.Time, _ int) ([]jira.StandupIssue, error) {
	f.jql = jql
	f.since = since
	return f.issues, nil
}

func activeSprintPage() jira.SprintPage {
	return jira.SprintPage{Sprints: []jira.Sprint{
		{ID: 41, Name: "Sprint 41", State: "closed"},
		{ID: 42, Name: "Sprint 42", State: "active"},
	}}
}

func TestLoadWithoutTeamUsesWholeActiveSprint(t *testing.T) {
	client := &fakeClient{sprints: activeSprintPage(), issues: []jira.StandupIssue{inProgress("PROJ-1", "Ann", at(8, 9, 0))}}
	since := at(7, 10, 0)

	snapshot, err := Load(context.Background(), client, LoadRequest{BoardID: 100, ProjectKey: "PROJ", Since: since})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if client.boardID != 100 {
		t.Fatalf("board = %d", client.boardID)
	}
	if client.jql != "sprint = 42 ORDER BY assignee ASC, updated DESC" {
		t.Fatalf("jql = %q", client.jql)
	}
	if !client.since.Equal(since) {
		t.Fatalf("since = %s", client.since)
	}
	if snapshot.TeamFiltered || snapshot.Sprint.Name != "Sprint 42" || len(snapshot.Issues) != 1 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}

func TestLoadWithTeamFiltersJQL(t *testing.T) {
	client := &fakeClient{sprints: activeSprintPage()}

	snapshot, err := Load(context.Background(), client, LoadRequest{
		BoardID:     100,
		TeamFieldID: "customfield_10001",
		TeamID:      "10010",
		TeamName:    "Team Platform",
	})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if client.jql != "sprint = 42 AND cf[10001] = 10010 ORDER BY assignee ASC, updated DESC" {
		t.Fatalf("jql = %q", client.jql)
	}
	if !snapshot.TeamFiltered || snapshot.TeamName != "Team Platform" {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}

func TestLoadWithoutBoardUsesProjectOpenSprints(t *testing.T) {
	client := &fakeClient{}

	snapshot, err := Load(context.Background(), client, LoadRequest{ProjectKey: "PROJ", TeamFieldID: "customfield_10001"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if client.boardID != 0 {
		t.Fatalf("board lookup should be skipped, got board %d", client.boardID)
	}
	if client.jql != `project = "PROJ" AND sprint in openSprints() ORDER BY assignee ASC, updated DESC` {
		t.Fatalf("jql = %q", client.jql)
	}
	if snapshot.TeamFiltered {
		t.Fatal("a team field without a team ID must not filter")
	}
}

func TestLoadReportsMissingActiveSprint(t *testing.T) {
	client := &fakeClient{sprints: jira.SprintPage{Sprints: []jira.Sprint{{ID: 41, State: "closed"}}}}
	if _, err := Load(context.Background(), client, LoadRequest{BoardID: 100}); err == nil || !strings.Contains(err.Error(), "no active sprint found for board 100") {
		t.Fatalf("err = %v", err)
	}
	client = &fakeClient{sprintEr: errors.New("boom")}
	if _, err := Load(context.Background(), client, LoadRequest{BoardID: 100}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func withRankChange(issue jira.StandupIssue, when time.Time) jira.StandupIssue {
	issue.History = append(issue.History, jira.ChangeHistory{
		Author:  "A Developer",
		Created: when,
		Items:   []jira.ChangeItem{{Field: "Rank", To: "Ranked higher"}},
	})
	if when.After(issue.Updated) {
		issue.Updated = when
	}
	return issue
}

func TestBuildRankOnlyReorderIsNotMovement(t *testing.T) {
	now := at(8, 10, 0) // Tuesday
	started := withStatusChange(inProgress("PROJ-1", "Ann", at(1, 9, 0)), at(2, 9, 0), "To Do", "In Progress")
	reordered := withRankChange(started, at(8, 9, 0))

	report := Build([]jira.StandupIssue{reordered}, Options{Now: now})

	group := findGroup(t, report, "Ann")
	if len(group.Moved) != 0 || report.Moved != 0 {
		t.Fatalf("a Rank-only reorder is board housekeeping, not movement: moved = %v", itemKeys(group.Moved))
	}
	if got := itemKeys(group.Open); !reflect.DeepEqual(got, []string{"PROJ-1"}) {
		t.Fatalf("open = %v", got)
	}
}

func TestBuildRankOnlyReorderKeepsStaleClock(t *testing.T) {
	now := at(8, 10, 0) // Tuesday
	started := withStatusChange(inProgress("PROJ-1", "Ann", at(1, 9, 0)), at(3, 10, 0), "To Do", "In Progress")
	reordered := withRankChange(started, at(8, 9, 0))

	report := Build([]jira.StandupIssue{reordered}, Options{Now: now})

	item := findGroup(t, report, "Ann").Open[0]
	if !item.Stale || item.IdleDays != 3 {
		t.Fatalf("Thursday 10:00 to Tuesday 10:00 is three weekdays idle despite the reorder: %#v", item)
	}
	if report.Stale != 1 {
		t.Fatalf("stale count = %d", report.Stale)
	}
}

func TestBuildSprintChangeCountsAsMovement(t *testing.T) {
	now := at(8, 10, 0)
	issue := inProgress("PROJ-1", "Ann", at(8, 9, 0))
	issue.History = []jira.ChangeHistory{{
		Created: at(8, 9, 0),
		Items:   []jira.ChangeItem{{Field: "Sprint", From: "Sprint 1", To: "Sprint 2"}, {Field: "Rank", To: "Ranked higher"}},
	}}

	report := Build([]jira.StandupIssue{issue}, Options{Now: now})

	changes := findGroup(t, report, "Ann").Moved[0].Changes
	if len(changes) != 1 || changes[0].Text != "updated Sprint" {
		t.Fatalf("changes = %#v", changes)
	}
}

func TestBuildCommentActivityResetsStaleClock(t *testing.T) {
	now := at(10, 10, 0) // Thursday
	started := withStatusChange(inProgress("PROJ-1", "Ann", at(1, 9, 0)), at(7, 9, 0), "To Do", "In Progress")
	started.Updated = at(10, 9, 0) // commented this morning; comments write no changelog

	report := Build([]jira.StandupIssue{started}, Options{Now: now})

	group := findGroup(t, report, "Ann")
	if got := itemKeys(group.Moved); !reflect.DeepEqual(got, []string{"PROJ-1"}) {
		t.Fatalf("moved = %v", got)
	}
	if item := group.Moved[0]; item.Stale || item.IdleDays != 0 {
		t.Fatalf("a ticket commented an hour ago is not stale: %#v", item)
	}
}
