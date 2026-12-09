package worker

import (
	"testing"
	"time"

	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/standup"
)

func TestPoolGetStandupLoadsActiveSprintWithChangelog(t *testing.T) {
	client := &fakeIssueSearcher{
		sprintPage:   jira.SprintPage{Sprints: []jira.Sprint{{ID: 300, Name: "Sprint 42", State: "active"}}},
		boardColumns: []jira.BoardColumn{{Name: "Review", StatusIDs: []string{"5"}}},
		standupIssues: []jira.StandupIssue{{
			Issue:          jira.Issue{Key: "ABC-1", Assignee: "Ann Example"},
			StatusCategory: "indeterminate",
		}},
	}
	pool := NewPool(client, WithWorkerCount(1), WithQueueSize(1))
	defer pool.Stop()
	since := time.Date(2026, time.December, 7, 9, 0, 0, 0, time.UTC)

	err := pool.Submit(Request{
		ID:   31,
		Kind: KindGetStandup,
		GetStandup: &GetStandupRequest{Load: standup.LoadRequest{
			BoardID:     100,
			TeamFieldID: "customfield_10001",
			TeamID:      "10010",
			TeamName:    "Team Platform",
			Since:       since,
		}},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	result := readResult(t, pool)
	if result.ID != 31 || result.Kind != KindGetStandup || result.Err != nil {
		t.Fatalf("result = %#v", result)
	}
	snapshot := result.GetStandup.Snapshot
	if snapshot.Sprint.ID != 300 || !snapshot.TeamFiltered || len(snapshot.Issues) != 1 || len(snapshot.Columns) != 1 || client.columnsBoardID != 100 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	if client.sprintBoardID != 100 || len(client.sprintStates) != 1 || client.sprintStates[0] != "active" {
		t.Fatalf("sprint lookup board=%d states=%v", client.sprintBoardID, client.sprintStates)
	}
	if client.standupJQL != "sprint = 300 AND cf[10001] = 10010 ORDER BY assignee ASC, updated DESC" || !client.standupSince.Equal(since) {
		t.Fatalf("standup search jql=%q since=%s", client.standupJQL, client.standupSince)
	}
}

func TestPoolGetStandupRejectsMissingRequest(t *testing.T) {
	pool := NewPool(&fakeIssueSearcher{}, WithWorkerCount(1), WithQueueSize(1))
	defer pool.Stop()

	if err := pool.Submit(Request{ID: 32, Kind: KindGetStandup}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	if result := readResult(t, pool); result.Err != ErrInvalidRequest {
		t.Fatalf("Err = %v, want ErrInvalidRequest", result.Err)
	}
}

func TestPoolGetStandupBacklogSearchesOutsideTheSprint(t *testing.T) {
	client := &fakeIssueSearcher{
		standupIssues: []jira.StandupIssue{{Issue: jira.Issue{Key: "ABC-9", Assignee: "Ann Example"}}},
	}
	pool := NewPool(client, WithWorkerCount(1), WithQueueSize(1))
	defer pool.Stop()
	now := time.Date(2026, time.December, 8, 9, 0, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)

	err := pool.Submit(Request{
		ID:   33,
		Kind: KindGetStandup,
		GetStandup: &GetStandupRequest{
			Load:    standup.LoadRequest{TeamFieldID: "customfield_10001", TeamID: "10010", Since: since, Now: now},
			Backlog: true,
		},
	})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	result := readResult(t, pool)
	if result.Err != nil || result.GetStandup == nil || len(result.GetStandup.Backlog) != 1 {
		t.Fatalf("result = %#v", result)
	}
	want := `cf[10001] = 10010 AND (sprint is EMPTY OR sprint not in openSprints() OR sprint in futureSprints()) AND (updated >= "-1440m" OR statusCategory = "In Progress") ORDER BY updated DESC`
	if client.standupJQL != want || result.GetStandup.BacklogJQL != want {
		t.Fatalf("backlog jql = %q, result jql = %q", client.standupJQL, result.GetStandup.BacklogJQL)
	}
	if client.sprintBoardID != 0 {
		t.Fatalf("backlog load should not look up sprints, board = %d", client.sprintBoardID)
	}
}
