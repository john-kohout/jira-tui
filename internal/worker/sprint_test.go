package worker

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/jcharette/jira-tui/internal/jira"
)

// fakeSprintAPI is embedded in fakeIssueSearcher to satisfy the sprint planning part of
// JiraClient. calls records every sprint read/write in order.
type fakeSprintAPI struct {
	pointsField     jira.EstimationField
	pointsFieldErr  error
	sprintIssues    map[int][]jira.SprintIssue
	sprintIssuesErr error
	writeErr        error
	closeErr        error
	backlogErr      error
	calls           []string
	backlogKeys     [][]string
	startRequest    jira.StartSprintRequest
	goal            string
}

func (f *fakeSprintAPI) MoveIssuesToBacklog(_ context.Context, issueKeys []string) error {
	f.calls = append(f.calls, fmt.Sprintf("backlog:%d", len(issueKeys)))
	if f.backlogErr != nil {
		return f.backlogErr
	}
	f.backlogKeys = append(f.backlogKeys, append([]string{}, issueKeys...))
	return nil
}

func (f *fakeSprintAPI) GetStoryPointsField(_ context.Context, boardID int) (jira.EstimationField, error) {
	f.calls = append(f.calls, fmt.Sprintf("field:%d", boardID))
	return f.pointsField, f.pointsFieldErr
}

func (f *fakeSprintAPI) GetSprintIssues(_ context.Context, sprintID int, pointsFieldID string) ([]jira.SprintIssue, error) {
	f.calls = append(f.calls, fmt.Sprintf("issues:%d:%s", sprintID, pointsFieldID))
	if f.sprintIssuesErr != nil {
		return nil, f.sprintIssuesErr
	}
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
	if f.closeErr != nil {
		return jira.Sprint{}, f.closeErr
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

func runSprintRequest(t *testing.T, client *fakeIssueSearcher, request Request) Result {
	t.Helper()
	pool := NewPool(client, WithWorkerCount(1), WithQueueSize(1))
	defer pool.Stop()
	if err := pool.Submit(request); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	select {
	case result := <-pool.Results():
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sprint result")
	}
	return Result{}
}

func TestPoolSprintPlanningDiscoversFieldAndLoadsEachSprint(t *testing.T) {
	client := &fakeIssueSearcher{}
	client.pointsField = jira.EstimationField{ID: "customfield_10016", Name: "Story Points"}
	client.sprintIssues = map[int][]jira.SprintIssue{
		300: {{Key: "PROJ-1", Points: 3, Estimated: true}},
		301: {{Key: "PROJ-2", Points: 5, Estimated: true}},
	}

	result := runSprintRequest(t, client, Request{
		ID:   1,
		Kind: KindGetSprintPlanning,
		GetSprintPlanning: &GetSprintPlanningRequest{
			BoardID: 100,
			Sprints: []jira.Sprint{{ID: 300}, {ID: 301}},
		},
	})

	if result.Err != nil {
		t.Fatalf("Err = %v", result.Err)
	}
	if result.GetSprintPlanning == nil || result.GetSprintPlanning.PointsField.ID != "customfield_10016" {
		t.Fatalf("planning = %#v", result.GetSprintPlanning)
	}
	if len(result.GetSprintPlanning.Issues[301]) != 1 {
		t.Fatalf("issues = %#v", result.GetSprintPlanning.Issues)
	}
	want := []string{"field:100", "issues:300:customfield_10016", "issues:301:customfield_10016"}
	if !reflect.DeepEqual(client.calls, want) {
		t.Fatalf("calls = %#v, want %#v", client.calls, want)
	}
}

func TestPoolSprintPlanningSkipsKnownFieldDiscovery(t *testing.T) {
	client := &fakeIssueSearcher{}
	result := runSprintRequest(t, client, Request{
		ID:   1,
		Kind: KindGetSprintPlanning,
		GetSprintPlanning: &GetSprintPlanningRequest{
			BoardID:          100,
			Sprints:          []jira.Sprint{{ID: 300}},
			PointsField:      jira.EstimationField{ID: "customfield_10016"},
			PointsFieldKnown: true,
		},
	})
	if result.Err != nil {
		t.Fatalf("Err = %v", result.Err)
	}
	if want := []string{"issues:300:customfield_10016"}; !reflect.DeepEqual(client.calls, want) {
		t.Fatalf("calls = %#v", client.calls)
	}
}

func TestPoolSprintCloseMovesIncompleteIssuesToNextSprintBeforeClosing(t *testing.T) {
	client := &fakeIssueSearcher{}
	result := runSprintRequest(t, client, Request{
		ID:   2,
		Kind: KindSprintWrite,
		SprintWrite: &SprintWriteRequest{
			Action:              SprintActionClose,
			BoardID:             100,
			Sprint:              jira.Sprint{ID: 300, Name: "Sprint 1", State: "active"},
			IncompleteIssueKeys: []string{"PROJ-1", "PROJ-2"},
			Destination:         SprintMoveToNextSprint,
			DestinationSprint:   jira.Sprint{ID: 301, Name: "Sprint 2"},
		},
	})
	if result.Err != nil {
		t.Fatalf("Err = %v", result.Err)
	}
	if client.moveSprintID != 301 || !reflect.DeepEqual(client.moveIssueKeys, []string{"PROJ-1", "PROJ-2"}) {
		t.Fatalf("move = sprint %d keys %#v", client.moveSprintID, client.moveIssueKeys)
	}
	if want := []string{"close:300"}; !reflect.DeepEqual(client.calls, want) {
		t.Fatalf("calls = %#v", client.calls)
	}
	write := result.SprintWrite
	if write == nil || !write.Closed || write.Sprint.State != "closed" || write.Sprint.Name != "Sprint 1" || len(write.MovedIssueKeys) != 2 {
		t.Fatalf("write = %#v", write)
	}
}

func TestPoolSprintCloseMovesIncompleteIssuesToBacklogInBatches(t *testing.T) {
	client := &fakeIssueSearcher{}
	keys := make([]string, 0, 60)
	for index := 1; index <= 60; index++ {
		keys = append(keys, fmt.Sprintf("PROJ-%d", index))
	}
	result := runSprintRequest(t, client, Request{
		ID:   3,
		Kind: KindSprintWrite,
		SprintWrite: &SprintWriteRequest{
			Action:              SprintActionClose,
			Sprint:              jira.Sprint{ID: 300},
			IncompleteIssueKeys: keys,
			Destination:         SprintMoveToBacklog,
		},
	})
	if result.Err != nil {
		t.Fatalf("Err = %v", result.Err)
	}
	if want := []string{"backlog:50", "backlog:10", "close:300"}; !reflect.DeepEqual(client.calls, want) {
		t.Fatalf("calls = %#v, want %#v", client.calls, want)
	}
	if len(result.SprintWrite.MovedIssueKeys) != 60 {
		t.Fatalf("moved = %d", len(result.SprintWrite.MovedIssueKeys))
	}
}

func TestPoolSprintCloseReportsMovedIssuesWhenCloseFails(t *testing.T) {
	client := &fakeIssueSearcher{}
	client.closeErr = errors.New("close failed")
	result := runSprintRequest(t, client, Request{
		ID:   4,
		Kind: KindSprintWrite,
		SprintWrite: &SprintWriteRequest{
			Action:              SprintActionClose,
			Sprint:              jira.Sprint{ID: 300},
			IncompleteIssueKeys: []string{"PROJ-1"},
			Destination:         SprintMoveToBacklog,
		},
	})
	if result.Err == nil {
		t.Fatal("expected close error")
	}
	if result.SprintWrite == nil || result.SprintWrite.Closed || len(result.SprintWrite.MovedIssueKeys) != 1 {
		t.Fatalf("partial write = %#v", result.SprintWrite)
	}
}

func TestPoolSprintCloseRejectsMissingDestination(t *testing.T) {
	client := &fakeIssueSearcher{}
	result := runSprintRequest(t, client, Request{
		ID:   5,
		Kind: KindSprintWrite,
		SprintWrite: &SprintWriteRequest{
			Action:              SprintActionClose,
			Sprint:              jira.Sprint{ID: 300},
			IncompleteIssueKeys: []string{"PROJ-1"},
			Destination:         SprintMoveToNextSprint,
		},
	})
	if !errors.Is(result.Err, ErrInvalidRequest) {
		t.Fatalf("Err = %v", result.Err)
	}
	if len(client.calls) != 0 || client.moveSprintID != 0 {
		t.Fatalf("expected no writes, calls = %#v", client.calls)
	}
}

func TestPoolSprintStartAndGoalWrites(t *testing.T) {
	client := &fakeIssueSearcher{}
	start := time.Date(2026, 9, 14, 9, 0, 0, 0, time.UTC)
	result := runSprintRequest(t, client, Request{
		ID:   6,
		Kind: KindSprintWrite,
		SprintWrite: &SprintWriteRequest{
			Action: SprintActionStart,
			Sprint: jira.Sprint{ID: 301, Name: "Sprint 2", State: "future"},
			Start:  jira.StartSprintRequest{Name: "Sprint 2", Goal: "Ship it", StartDate: start, EndDate: start.AddDate(0, 0, 14)},
		},
	})
	if result.Err != nil || result.SprintWrite == nil || result.SprintWrite.Sprint.State != "active" {
		t.Fatalf("start result = %#v err=%v", result.SprintWrite, result.Err)
	}
	if client.startRequest.Goal != "Ship it" || !client.startRequest.EndDate.Equal(start.AddDate(0, 0, 14)) {
		t.Fatalf("start request = %#v", client.startRequest)
	}

	result = runSprintRequest(t, client, Request{
		ID:          7,
		Kind:        KindSprintWrite,
		SprintWrite: &SprintWriteRequest{Action: SprintActionGoal, Sprint: jira.Sprint{ID: 302}, Goal: "New goal"},
	})
	if result.Err != nil || client.goal != "New goal" || result.SprintWrite.Sprint.Goal != "New goal" {
		t.Fatalf("goal result = %#v err=%v goal=%q", result.SprintWrite, result.Err, client.goal)
	}
}
