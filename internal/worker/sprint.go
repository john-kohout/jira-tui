package worker

import (
	"context"
	"time"

	"github.com/jcharette/jira-tui/internal/jira"
)

// SprintAction names a confirmed sprint write.
type SprintAction string

const (
	SprintActionClose SprintAction = "close"
	SprintActionStart SprintAction = "start"
	SprintActionGoal  SprintAction = "goal"
)

// SprintMoveDestination is where a sprint close moves incomplete issues.
type SprintMoveDestination string

const (
	SprintMoveToBacklog    SprintMoveDestination = "backlog"
	SprintMoveToNextSprint SprintMoveDestination = "sprint"
)

// GetSprintPlanningRequest loads story points and issue status for a board's open sprints.
// PointsFieldKnown skips field discovery when an earlier load already resolved it (including
// resolving that the site has no story point field).
type GetSprintPlanningRequest struct {
	BoardID          int
	Sprints          []jira.Sprint
	PointsField      jira.EstimationField
	PointsFieldKnown bool
}

type GetSprintPlanningResult struct {
	BoardID     int
	PointsField jira.EstimationField
	Issues      map[int][]jira.SprintIssue
	SyncedAt    time.Time
}

// SprintWriteRequest is one user-confirmed sprint write. The TUI only submits it after the
// review screen is accepted.
type SprintWriteRequest struct {
	Action              SprintAction
	BoardID             int
	Sprint              jira.Sprint
	Start               jira.StartSprintRequest
	Goal                string
	IncompleteIssueKeys []string
	Destination         SprintMoveDestination
	DestinationSprint   jira.Sprint
}

// SprintWriteResult reports what was written. On a close that fails after moving some issues,
// the result is returned alongside the error so the TUI can say exactly what changed.
type SprintWriteResult struct {
	Action            SprintAction
	BoardID           int
	Sprint            jira.Sprint
	MovedIssueKeys    []string
	Destination       SprintMoveDestination
	DestinationSprint jira.Sprint
	Closed            bool
	SyncedAt          time.Time
}

func (p *Pool) handleGetSprintPlanning(request Request) Result {
	if request.GetSprintPlanning == nil || request.GetSprintPlanning.BoardID <= 0 {
		return Result{ID: request.ID, Kind: request.Kind, Err: ErrInvalidRequest}
	}
	ctx := context.Background()
	if request.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, request.Timeout)
		defer cancel()
	}
	planning := request.GetSprintPlanning
	field := planning.PointsField
	if !planning.PointsFieldKnown {
		discovered, err := p.client.GetStoryPointsField(ctx, planning.BoardID)
		if err != nil {
			return Result{ID: request.ID, Kind: request.Kind, Err: err}
		}
		field = discovered
	}
	issues := make(map[int][]jira.SprintIssue, len(planning.Sprints))
	for _, sprint := range planning.Sprints {
		if sprint.ID <= 0 {
			continue
		}
		sprintIssues, err := p.client.GetSprintIssues(ctx, sprint.ID, field.ID)
		if err != nil {
			return Result{ID: request.ID, Kind: request.Kind, Err: err}
		}
		issues[sprint.ID] = sprintIssues
	}
	return Result{
		ID:   request.ID,
		Kind: request.Kind,
		GetSprintPlanning: &GetSprintPlanningResult{
			BoardID:     planning.BoardID,
			PointsField: field,
			Issues:      issues,
			SyncedAt:    time.Now(),
		},
	}
}

func (p *Pool) handleSprintWrite(request Request) Result {
	write := request.SprintWrite
	if write == nil || write.Sprint.ID <= 0 {
		return Result{ID: request.ID, Kind: request.Kind, Err: ErrInvalidRequest}
	}
	ctx := context.Background()
	if request.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, request.Timeout)
		defer cancel()
	}
	outcome := &SprintWriteResult{
		Action:            write.Action,
		BoardID:           write.BoardID,
		Sprint:            write.Sprint,
		Destination:       write.Destination,
		DestinationSprint: write.DestinationSprint,
	}
	fail := func(err error) Result {
		outcome.SyncedAt = time.Now()
		return Result{ID: request.ID, Kind: request.Kind, Err: err, SprintWrite: outcome}
	}
	switch write.Action {
	case SprintActionClose:
		keys := append([]string{}, write.IncompleteIssueKeys...)
		if len(keys) > 0 {
			switch write.Destination {
			case SprintMoveToBacklog:
			case SprintMoveToNextSprint:
				if write.DestinationSprint.ID <= 0 {
					return Result{ID: request.ID, Kind: request.Kind, Err: ErrInvalidRequest}
				}
			default:
				return Result{ID: request.ID, Kind: request.Kind, Err: ErrInvalidRequest}
			}
		}
		for start := 0; start < len(keys); start += jira.MaxAgileIssueMoveBatch {
			batch := keys[start:min(len(keys), start+jira.MaxAgileIssueMoveBatch)]
			var err error
			if write.Destination == SprintMoveToNextSprint {
				err = p.client.MoveIssuesToSprint(ctx, write.DestinationSprint.ID, batch)
			} else {
				err = p.client.MoveIssuesToBacklog(ctx, batch)
			}
			if err != nil {
				return fail(err)
			}
			outcome.MovedIssueKeys = append(outcome.MovedIssueKeys, batch...)
		}
		closed, err := p.client.CloseSprint(ctx, write.Sprint.ID)
		if err != nil {
			return fail(err)
		}
		outcome.Sprint = mergeSprint(write.Sprint, closed)
		outcome.Closed = true
	case SprintActionStart:
		started, err := p.client.StartSprint(ctx, write.Sprint.ID, write.Start)
		if err != nil {
			return fail(err)
		}
		outcome.Sprint = mergeSprint(write.Sprint, started)
	case SprintActionGoal:
		updated, err := p.client.UpdateSprintGoal(ctx, write.Sprint.ID, write.Goal)
		if err != nil {
			return fail(err)
		}
		outcome.Sprint = mergeSprint(write.Sprint, updated)
	default:
		return Result{ID: request.ID, Kind: request.Kind, Err: ErrInvalidRequest}
	}
	outcome.SyncedAt = time.Now()
	return Result{ID: request.ID, Kind: request.Kind, SprintWrite: outcome}
}

func mergeSprint(base jira.Sprint, updated jira.Sprint) jira.Sprint {
	if updated.ID == 0 {
		return base
	}
	if updated.BoardID == 0 {
		updated.BoardID = base.BoardID
	}
	if updated.Name == "" {
		updated.Name = base.Name
	}
	return updated
}
