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

func laneNames(report Report) []string {
	names := make([]string, 0, len(report.Lanes))
	for _, lane := range report.Lanes {
		names = append(names, lane.Assignee)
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

func findLane(t *testing.T, report Report, assignee string) Lane {
	t.Helper()
	lane, ok := report.Lane(assignee)
	if !ok {
		t.Fatalf("no lane %q in %v", assignee, laneNames(report))
	}
	return lane
}

// laneColumn returns the keys in one named column of one lane.
func laneColumn(t *testing.T, report Report, assignee string, column string) []string {
	t.Helper()
	lane := findLane(t, report, assignee)
	for index, name := range report.Columns {
		if name == column {
			return itemKeys(lane.Columns[index])
		}
	}
	t.Fatalf("no column %q in %v", column, report.Columns)
	return nil
}

func findItem(t *testing.T, report Report, key string) Item {
	t.Helper()
	for _, lane := range report.Lanes {
		for _, items := range lane.Columns {
			for _, item := range items {
				if item.Issue.Key == key {
					return item
				}
			}
		}
	}
	t.Fatalf("no ticket %s in the report", key)
	return Item{}
}

func TestBuildLanesByAssigneeWithUnassignedLast(t *testing.T) {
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
	if got := laneNames(report); !reflect.DeepEqual(got, want) {
		t.Fatalf("lanes = %v, want %v", got, want)
	}
	if got := laneColumn(t, report, "Bob Example", "In Progress"); !reflect.DeepEqual(got, []string{"PROJ-4", "PROJ-6"}) {
		t.Fatalf("Bob's In Progress = %v", got)
	}
	if got := laneColumn(t, report, UnassignedName, "In Progress"); !reflect.DeepEqual(got, []string{"PROJ-2", "PROJ-5"}) {
		t.Fatalf("Unassigned In Progress = %v", got)
	}
	if lane := findLane(t, report, "Bob Example"); lane.Total != 2 {
		t.Fatalf("Bob's total = %d", lane.Total)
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
	if got := laneColumn(t, report, "Ann", "In Progress"); !reflect.DeepEqual(got, []string{"PROJ-3", "PROJ-1", "PROJ-2"}) {
		t.Fatalf("In Progress = %v, want moved newest first, then the rest", got)
	}
	if item := findItem(t, report, "PROJ-2"); item.Moved {
		t.Fatalf("PROJ-2 last changed before the window: %#v", item)
	}
	if got := findItem(t, report, "PROJ-1").Changes; len(got) != 1 || got[0].Text != "To Do → In Progress" || got[0].Author != "A Developer" {
		t.Fatalf("status change = %#v", got)
	}
	if got := findItem(t, report, "PROJ-3").Changes; len(got) != 1 || !strings.Contains(got[0].Text, "comment or other activity") {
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
	if !findItem(t, report, "PROJ-1").Moved || findItem(t, report, "PROJ-2").Moved {
		t.Fatal("only the Friday 11:00 change is inside the window")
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
	changes := findItem(t, report, "PROJ-1").Changes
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

	if item := findItem(t, report, "PROJ-1"); !item.Blocked || item.BlockedReason != "flagged" {
		t.Fatalf("PROJ-1 = %#v", item)
	}
	if item := findItem(t, report, "PROJ-2"); !item.Blocked || item.BlockedReason != "blocked by PROJ-9, PROJ-10" {
		t.Fatalf("PROJ-2 = %#v", item)
	}
	if item := findItem(t, report, "PROJ-3"); !item.Blocked || item.Moved || item.Stale {
		t.Fatalf("blocked To Do ticket should be flagged without a stale flag: %#v", item)
	}
	if item := findItem(t, report, "PROJ-6"); !item.Moved || item.Changes[0].Text != "In Review → Done" {
		t.Fatalf("ticket finished in the window should show as moved: %#v", item)
	}
	// The lane is the person's whole sprint, quiet tickets included.
	if got := laneColumn(t, report, "Ann", "To Do"); !reflect.DeepEqual(got, []string{"PROJ-3", "PROJ-4"}) {
		t.Fatalf("To Do = %v, want the blocked ticket first", got)
	}
	if got := laneColumn(t, report, "Ann", "Done"); !reflect.DeepEqual(got, []string{"PROJ-6", "PROJ-5"}) {
		t.Fatalf("Done = %v, want the newly moved ticket first", got)
	}
	if lane := findLane(t, report, "Ann"); lane.Total != 6 || lane.Blocked != 3 || lane.Moved != 3 {
		t.Fatalf("lane counts = %#v", lane)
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

	if item := findItem(t, report, "PROJ-1"); !item.Stale || item.IdleDays != 2 {
		t.Fatalf("Thursday 10:00 to Monday 10:00 is two weekdays idle: %#v", item)
	}
	if item := findItem(t, report, "PROJ-2"); item.Stale || item.IdleDays != 1 {
		t.Fatalf("Friday 09:00 to Monday 10:00 is one weekday idle, not stale: %#v", item)
	}
	if got := laneColumn(t, report, "Ann", "In Progress"); !reflect.DeepEqual(got, []string{"PROJ-1", "PROJ-2"}) {
		t.Fatalf("In Progress = %v, want the stale ticket first", got)
	}
	if report.Stale != 1 {
		t.Fatalf("stale count = %d", report.Stale)
	}

	strict := Build([]jira.StandupIssue{friday}, Options{Now: now, StaleDays: 1})
	if item := findItem(t, strict, "PROJ-2"); !item.Stale {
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
	sprints     jira.SprintPage
	boardID     int
	jql         string
	since       time.Time
	issues      []jira.StandupIssue
	sprintEr    error
	columns     []jira.BoardColumn
	columnsErr  error
	columnBoard int
}

func (f *fakeClient) GetBoardColumns(_ context.Context, boardID int) ([]jira.BoardColumn, error) {
	f.columnBoard = boardID
	return f.columns, f.columnsErr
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
	columns := []jira.BoardColumn{{Name: "To Do", StatusIDs: []string{"1"}}, {Name: "Review", StatusIDs: []string{"5"}}}
	client := &fakeClient{sprints: activeSprintPage(), columns: columns, issues: []jira.StandupIssue{inProgress("PROJ-1", "Ann", at(8, 9, 0))}}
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
	if client.columnBoard != 100 || !reflect.DeepEqual(snapshot.Columns, columns) {
		t.Fatalf("board columns: board=%d columns=%#v", client.columnBoard, snapshot.Columns)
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
	if client.boardID != 0 || client.columnBoard != 0 {
		t.Fatalf("board lookups should be skipped, got sprints %d columns %d", client.boardID, client.columnBoard)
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
	client = &fakeClient{sprints: activeSprintPage(), columnsErr: errors.New("no board access")}
	if _, err := Load(context.Background(), client, LoadRequest{BoardID: 100}); err == nil || !strings.Contains(err.Error(), "load board 100 columns: no board access") {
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

	if item := findItem(t, report, "PROJ-1"); item.Moved || report.Moved != 0 {
		t.Fatalf("a Rank-only reorder is board housekeeping, not movement: %#v", item)
	}
}

func TestBuildRankOnlyReorderKeepsStaleClock(t *testing.T) {
	now := at(8, 10, 0) // Tuesday
	started := withStatusChange(inProgress("PROJ-1", "Ann", at(1, 9, 0)), at(3, 10, 0), "To Do", "In Progress")
	reordered := withRankChange(started, at(8, 9, 0))

	report := Build([]jira.StandupIssue{reordered}, Options{Now: now})

	item := findItem(t, report, "PROJ-1")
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

	changes := findItem(t, report, "PROJ-1").Changes
	if len(changes) != 1 || changes[0].Text != "updated Sprint" {
		t.Fatalf("changes = %#v", changes)
	}
}

func TestBuildCommentActivityResetsStaleClock(t *testing.T) {
	now := at(10, 10, 0) // Thursday
	started := withStatusChange(inProgress("PROJ-1", "Ann", at(1, 9, 0)), at(7, 9, 0), "To Do", "In Progress")
	started.Updated = at(10, 9, 0) // commented this morning; comments write no changelog

	report := Build([]jira.StandupIssue{started}, Options{Now: now})

	if item := findItem(t, report, "PROJ-1"); !item.Moved || item.Stale || item.IdleDays != 0 {
		t.Fatalf("a ticket commented an hour ago is not stale: %#v", item)
	}
}

func withStatus(issue jira.StandupIssue, id string, name string, category string) jira.StandupIssue {
	issue.StatusID = id
	issue.Status = name
	issue.StatusCategory = category
	return issue
}

func TestBuildPlacesTicketsInBoardColumns(t *testing.T) {
	now := at(8, 10, 0)
	columns := []jira.BoardColumn{
		{Name: "To Do", StatusIDs: []string{"1"}},
		{Name: "In Progress", StatusIDs: []string{"3"}},
		{Name: "Review", StatusIDs: []string{"10002"}},
		{Name: "Done", StatusIDs: []string{"10003"}},
	}
	report := Build([]jira.StandupIssue{
		withStatus(inProgress("PROJ-1", "Ann", at(8, 9, 0)), "10002", "In Review", "indeterminate"),
		withStatus(inProgress("PROJ-2", "Ann", at(8, 9, 0)), "3", "In Progress", "indeterminate"),
		withStatus(inProgress("PROJ-3", "Ann", at(8, 9, 0)), "1", "To Do", "new"),
		withStatus(inProgress("PROJ-4", "Ann", at(8, 9, 0)), "10003", "Done", "done"),
		// Statuses missing from the board fall back by category.
		withStatus(inProgress("PROJ-5", "Ann", at(8, 9, 0)), "900", "Triage", "new"),
		withStatus(inProgress("PROJ-6", "Ann", at(8, 9, 0)), "901", "Testing", "indeterminate"),
		withStatus(inProgress("PROJ-7", "Ann", at(8, 9, 0)), "902", "Won't Do", "done"),
	}, Options{Now: now, Columns: columns})

	if want := []string{"To Do", "In Progress", "Review", "Done"}; !reflect.DeepEqual(report.Columns, want) {
		t.Fatalf("columns = %v, want %v", report.Columns, want)
	}
	for column, want := range map[string][]string{
		"To Do":       {"PROJ-3", "PROJ-5"},
		"In Progress": {"PROJ-2", "PROJ-6"},
		"Review":      {"PROJ-1"},
		"Done":        {"PROJ-4", "PROJ-7"},
	} {
		if got := laneColumn(t, report, "Ann", column); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %v, want %v", column, got, want)
		}
	}
}

func TestBuildWithoutBoardColumnsUsesStatusCategories(t *testing.T) {
	report := Build([]jira.StandupIssue{
		withStatus(inProgress("PROJ-1", "Ann", at(8, 9, 0)), "1", "To Do", "new"),
		withStatus(inProgress("PROJ-2", "Ann", at(8, 9, 0)), "10003", "Done", "done"),
	}, Options{Now: at(8, 10, 0)})

	if want := []string{"To Do", "In Progress", "Done"}; !reflect.DeepEqual(report.Columns, want) {
		t.Fatalf("columns = %v, want %v", report.Columns, want)
	}
	if got := laneColumn(t, report, "Ann", "Done"); !reflect.DeepEqual(got, []string{"PROJ-2"}) {
		t.Fatalf("Done = %v", got)
	}
}

func TestLaneOrderKeepsPreviousOrderAndUnassignedLast(t *testing.T) {
	report := Build([]jira.StandupIssue{
		inProgress("PROJ-1", "Ann", at(8, 9, 0)),
		inProgress("PROJ-2", "Bob", at(8, 9, 0)),
		inProgress("PROJ-3", "", at(8, 9, 0)),
		inProgress("PROJ-4", "Cat", at(8, 9, 0)),
	}, Options{Now: at(8, 10, 0)})

	if got := LaneOrder(report, nil); !reflect.DeepEqual(got, []string{"Ann", "Bob", "Cat", UnassignedName}) {
		t.Fatalf("first order = %v", got)
	}
	// A shuffled order survives a refresh; people who left drop out and
	// newcomers join before Unassigned.
	got := LaneOrder(report, []string{UnassignedName, "Cat", "Gone", "Ann"})
	if want := []string{"Cat", "Ann", "Bob", UnassignedName}; !reflect.DeepEqual(got, want) {
		t.Fatalf("kept order = %v, want %v", got, want)
	}
}

func TestShuffleReordersPeopleAndKeepsUnassignedLast(t *testing.T) {
	reverse := func(n int) []int {
		perm := make([]int, n)
		for index := range perm {
			perm[index] = n - 1 - index
		}
		return perm
	}
	got := Shuffle([]string{"Ann", "Bob", UnassignedName, "Cat"}, reverse)
	if want := []string{"Cat", "Bob", "Ann", UnassignedName}; !reflect.DeepEqual(got, want) {
		t.Fatalf("shuffled = %v, want %v", got, want)
	}
	if got := Shuffle([]string{"Ann"}, reverse); !reflect.DeepEqual(got, []string{"Ann"}) {
		t.Fatalf("single person = %v", got)
	}
}

func TestBacklogJQLWithTeamExcludesActiveSprints(t *testing.T) {
	now := at(8, 10, 0)
	request := LoadRequest{ProjectKey: "PROJ", TeamFieldID: "customfield_10001", TeamID: "10010", Since: now.Add(-24 * time.Hour), Now: now}

	got, err := BacklogJQL(request)
	if err != nil {
		t.Fatalf("BacklogJQL() error = %v", err)
	}
	want := `cf[10001] = 10010 AND (sprint is EMPTY OR sprint not in openSprints() OR sprint in futureSprints()) AND (updated >= "-1440m" OR statusCategory = "In Progress") ORDER BY updated DESC`
	if got != want {
		t.Fatalf("BacklogJQL() = %q, want %q", got, want)
	}
}

func TestBacklogJQLWithoutTeamUsesProject(t *testing.T) {
	now := at(7, 9, 30)
	request := LoadRequest{ProjectKey: "PROJ", Since: WindowStart(now, DefaultWindow), Now: now}

	got, err := BacklogJQL(request)
	if err != nil {
		t.Fatalf("BacklogJQL() error = %v", err)
	}
	// Monday 09:30 reaches back to Friday 09:30: 72 hours of wall time.
	want := `project = "PROJ" AND (sprint is EMPTY OR sprint not in openSprints() OR sprint in futureSprints()) AND (updated >= "-4320m" OR statusCategory = "In Progress") ORDER BY updated DESC`
	if got != want {
		t.Fatalf("BacklogJQL() = %q, want %q", got, want)
	}
}

func TestBacklogJQLWithoutScopeRefusesToSearchEverything(t *testing.T) {
	if _, err := BacklogJQL(LoadRequest{Since: at(8, 9, 0), Now: at(8, 10, 0)}); !errors.Is(err, ErrNoBacklogScope) {
		t.Fatalf("BacklogJQL() error = %v, want ErrNoBacklogScope", err)
	}
}

func TestLoadBacklogSearchesWithWindowStart(t *testing.T) {
	now := at(8, 10, 0)
	since := now.Add(-24 * time.Hour)
	client := &fakeClient{issues: []jira.StandupIssue{inProgress("PROJ-9", "Ann Example", now)}}

	issues, err := LoadBacklog(context.Background(), client, LoadRequest{ProjectKey: "PROJ", Since: since, Now: now})
	if err != nil || len(issues) != 1 {
		t.Fatalf("LoadBacklog() = %v, %v", issues, err)
	}
	want := `project = "PROJ" AND (sprint is EMPTY OR sprint not in openSprints() OR sprint in futureSprints()) AND (updated >= "-1440m" OR statusCategory = "In Progress") ORDER BY updated DESC`
	if client.jql != want || !client.since.Equal(since) || client.boardID != 0 {
		t.Fatalf("search jql=%q since=%s board=%d", client.jql, client.since, client.boardID)
	}
}

func TestBuildAddsMovedBacklogTicketsMarked(t *testing.T) {
	now := at(8, 10, 0)
	sprint := []jira.StandupIssue{inProgress("PROJ-1", "Ann Example", at(8, 8, 0))}
	moved := withStatusChange(inProgress("PROJ-7", "Ann Example", at(7, 9, 0)), at(8, 9, 0), "To Do", "In Progress")
	rankOnly := withRankChange(withStatus(inProgress("PROJ-8", "Bob Example", at(1, 9, 0)), "1", "To Do", "new"), at(8, 9, 0))
	duplicate := withStatusChange(inProgress("PROJ-1", "Ann Example", at(8, 8, 0)), at(8, 9, 0), "To Do", "In Progress")
	epic := withStatusChange(inProgress("PROJ-20", "Ann Example", at(7, 9, 0)), at(8, 9, 0), "To Do", "In Progress")
	epic.IssueType = "Epic"

	report := Build(sprint, Options{Now: now, Backlog: []jira.StandupIssue{moved, rankOnly, duplicate, epic}})

	if report.Backlog != 1 {
		t.Fatalf("report.Backlog = %d, want 1", report.Backlog)
	}
	if !reflect.DeepEqual(laneNames(report), []string{"Ann Example"}) {
		t.Fatalf("lanes = %v (rank-only backlog ticket must not add a lane)", laneNames(report))
	}
	lane := findLane(t, report, "Ann Example")
	if lane.Total != 2 || lane.Backlog != 1 {
		t.Fatalf("lane total=%d backlog=%d", lane.Total, lane.Backlog)
	}
	if !findItem(t, report, "PROJ-7").Backlog || findItem(t, report, "PROJ-1").Backlog {
		t.Fatal("only the backlog ticket should be marked backlog")
	}
}

func TestBuildWithoutBacklogIsUnchanged(t *testing.T) {
	now := at(8, 10, 0)
	report := Build([]jira.StandupIssue{inProgress("PROJ-1", "Ann Example", at(8, 8, 0))}, Options{Now: now})
	if report.Backlog != 0 || findItem(t, report, "PROJ-1").Backlog {
		t.Fatalf("report without backlog = %#v", report)
	}
}

func withFieldEdit(issue jira.StandupIssue, when time.Time, fields ...string) jira.StandupIssue {
	items := make([]jira.ChangeItem, 0, len(fields))
	for _, field := range fields {
		items = append(items, jira.ChangeItem{Field: field, To: "edited"})
	}
	issue.History = append(issue.History, jira.ChangeHistory{Author: "A Product Owner", Created: when, Items: items})
	if when.After(issue.Updated) {
		issue.Updated = when
	}
	return issue
}

func TestBuildBacklogKeepsDevWorkAndDropsRefinement(t *testing.T) {
	now := at(8, 10, 0)
	toDo := func(key string, assignee string) jira.StandupIssue {
		return withStatus(inProgress(key, assignee, at(1, 9, 0)), "1", "To Do", "new")
	}
	// Kept: a dev finished a backlog ticket inside the window.
	finished := withStatus(withStatusChange(inProgress("PROJ-30", "Ann Example", at(1, 9, 0)), at(8, 9, 0), "In Progress", "Done"), "3", "Done", "done")
	// Kept: in progress now, with only a comment inside the window.
	commented := inProgress("PROJ-31", "Ann Example", at(8, 9, 30))
	// Dropped: refinement and planning edits on To Do tickets.
	refined := withFieldEdit(toDo("PROJ-32", "Bob Example"), at(8, 9, 0), "description", "Story Points", "labels")
	removedFromSprint := withFieldEdit(toDo("PROJ-33", "Cid Example"), at(8, 9, 0), "Sprint")
	unassignedRefined := withFieldEdit(toDo("PROJ-34", ""), at(8, 9, 0), "summary")
	ranked := withRankChange(toDo("PROJ-35", "Bob Example"), at(8, 9, 0))
	commentOnly := toDo("PROJ-36", "Bob Example")
	commentOnly.Updated = at(8, 9, 0)
	// Dropped: a status change before the window does not count.
	oldMove := withStatus(withStatusChange(inProgress("PROJ-37", "Bob Example", at(1, 9, 0)), at(5, 9, 0), "In Progress", "Done"), "3", "Done", "done")

	report := Build(nil, Options{Now: now, Backlog: []jira.StandupIssue{
		finished, commented, refined, removedFromSprint, unassignedRefined, ranked, commentOnly, oldMove,
	}})

	if !reflect.DeepEqual(laneNames(report), []string{"Ann Example"}) {
		t.Fatalf("lanes = %v, want only Ann's dev work", laneNames(report))
	}
	if report.Backlog != 2 || !findItem(t, report, "PROJ-30").Backlog || !findItem(t, report, "PROJ-31").Backlog {
		t.Fatalf("report.Backlog = %d, want PROJ-30 and PROJ-31", report.Backlog)
	}
}

func TestBuildBacklogKeepsInProgressTicketUntouchedDuringWindow(t *testing.T) {
	now := at(8, 10, 0)
	started := withStatusChange(inProgress("PROJ-90", "Ann Example", at(1, 9, 0)), at(6, 9, 0), "To Do", "In Progress")

	report := Build(nil, Options{Now: now, Backlog: []jira.StandupIssue{started}})

	item := findItem(t, report, "PROJ-90")
	if !item.Backlog || item.Moved {
		t.Fatalf("PROJ-90 backlog=%v moved=%v, want an unmoved backlog card", item.Backlog, item.Moved)
	}
	if !reflect.DeepEqual(laneNames(report), []string{"Ann Example"}) {
		t.Fatalf("lanes = %v", laneNames(report))
	}
}
