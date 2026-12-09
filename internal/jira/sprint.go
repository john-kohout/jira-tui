package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	model "github.com/ctreminiom/go-atlassian/v2/pkg/infra/models"
	"github.com/tidwall/gjson"
)

// Jira Agile endpoints accept at most 50 issues per sprint/backlog move request.
const MaxAgileIssueMoveBatch = 50

const sprintIssuePageSize = 50
const sprintIssueMaxPages = 10

// ErrSprintPermission marks Jira rejecting a sprint read or write because the user lacks the
// board/project permission (usually "Manage sprints"). Callers surface it as a permission problem
// instead of a generic failure.
var ErrSprintPermission = errors.New("jira sprint permission denied (forbidden)")

// EstimationField is the Jira field a board uses for story point estimates. It is discovered from
// Jira metadata (board estimation configuration, then the field list) instead of hard-coded.
type EstimationField struct {
	ID   string
	Name string
}

// SprintIssue is the planning view of one issue in a sprint.
type SprintIssue struct {
	Key            string
	Summary        string
	Status         string
	StatusCategory string
	Subtask        bool
	AssigneeID     string
	AssigneeName   string
	Points         float64
	Estimated      bool
}

// Done reports whether Jira puts the issue's status in the done category.
func (i SprintIssue) Done() bool {
	return strings.EqualFold(strings.TrimSpace(i.StatusCategory), "done")
}

// StartSprintRequest carries the values written when a future sprint is started.
type StartSprintRequest struct {
	Name      string
	Goal      string
	StartDate time.Time
	EndDate   time.Time
}

// GetStoryPointsField discovers the story point estimate field. It prefers the board's own
// estimation configuration and falls back to the Jira field list. An empty field with a nil error
// means Jira exposes no story point field, and callers should show issue counts only.
func (c *Client) GetStoryPointsField(ctx context.Context, boardID int) (EstimationField, error) {
	if c.requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
		defer cancel()
	}
	if c.rest == nil {
		return EstimationField{}, fmt.Errorf("get story points field: REST service unavailable")
	}
	if boardID > 0 {
		var raw json.RawMessage
		endpoint := fmt.Sprintf("rest/agile/1.0/board/%d/configuration", boardID)
		if _, err := c.restCallWithRetry(ctx, http.MethodGet, endpoint, "", nil, &raw); err == nil {
			if field, ok := parseBoardEstimationField(raw); ok {
				return field, nil
			}
		}
	}
	var raw json.RawMessage
	resp, err := c.restCallWithRetry(ctx, http.MethodGet, "rest/api/3/field", "", nil, &raw)
	if err != nil {
		return EstimationField{}, agileError("get story points field", resp, err)
	}
	field, _ := parseStoryPointsField(raw)
	return field, nil
}

// GetSprintIssues lists a sprint's issues with status, assignee, and story points. Results are
// bounded to sprintIssueMaxPages pages so a huge sprint cannot stall a worker indefinitely.
func (c *Client) GetSprintIssues(ctx context.Context, sprintID int, pointsFieldID string) ([]SprintIssue, error) {
	if sprintID <= 0 {
		return nil, fmt.Errorf("get jira sprint issues: missing sprint ID")
	}
	if c.requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
		defer cancel()
	}
	if c.rest == nil {
		return nil, fmt.Errorf("get jira sprint issues %d: REST service unavailable", sprintID)
	}
	pointsFieldID = strings.TrimSpace(pointsFieldID)
	fields := []string{"summary", "status", "assignee", "issuetype"}
	if pointsFieldID != "" {
		fields = append(fields, pointsFieldID)
	}
	var issues []SprintIssue
	startAt := 0
	for range sprintIssueMaxPages {
		query := url.Values{}
		query.Set("startAt", strconv.Itoa(startAt))
		query.Set("maxResults", strconv.Itoa(sprintIssuePageSize))
		query.Set("fields", strings.Join(fields, ","))
		endpoint := fmt.Sprintf("rest/agile/1.0/sprint/%d/issue?%s", sprintID, query.Encode())
		var raw json.RawMessage
		resp, err := c.restCallWithRetry(ctx, http.MethodGet, endpoint, "", nil, &raw)
		if err != nil {
			return nil, agileError(fmt.Sprintf("get jira sprint issues %d", sprintID), resp, err)
		}
		parsed := gjson.ParseBytes(raw)
		values := parsed.Get("issues").Array()
		for _, item := range values {
			issues = append(issues, parseSprintIssue(item, pointsFieldID))
		}
		startAt += len(values)
		total := int(parsed.Get("total").Int())
		if len(values) == 0 || startAt >= total {
			break
		}
	}
	return issues, nil
}

// StartSprint moves a future sprint to active with the given name, dates, and goal.
func (c *Client) StartSprint(ctx context.Context, sprintID int, request StartSprintRequest) (Sprint, error) {
	if request.StartDate.IsZero() || request.EndDate.IsZero() {
		return Sprint{}, fmt.Errorf("start jira sprint %d: start and end dates are required", sprintID)
	}
	if !request.EndDate.After(request.StartDate) {
		return Sprint{}, fmt.Errorf("start jira sprint %d: end date must be after start date", sprintID)
	}
	payload := map[string]any{
		"state":     "active",
		"startDate": formatAgileTime(request.StartDate),
		"endDate":   formatAgileTime(request.EndDate),
		"goal":      request.Goal,
	}
	if name := strings.TrimSpace(request.Name); name != "" {
		payload["name"] = name
	}
	return c.updateSprint(ctx, "start jira sprint", sprintID, payload)
}

// CloseSprint marks an active sprint closed. Move incomplete issues first; Jira only records the
// sprint as complete.
func (c *Client) CloseSprint(ctx context.Context, sprintID int) (Sprint, error) {
	return c.updateSprint(ctx, "close jira sprint", sprintID, map[string]any{"state": "closed"})
}

// UpdateSprintGoal replaces a sprint's goal.
func (c *Client) UpdateSprintGoal(ctx context.Context, sprintID int, goal string) (Sprint, error) {
	return c.updateSprint(ctx, "update jira sprint goal", sprintID, map[string]any{"goal": goal})
}

// MoveIssuesToBacklog removes issues from their sprints by moving them to the board backlog.
func (c *Client) MoveIssuesToBacklog(ctx context.Context, issueKeys []string) error {
	keys := normalizedIssueKeys(issueKeys)
	if len(keys) == 0 {
		return fmt.Errorf("move jira issues to backlog: no issue keys")
	}
	if len(keys) > MaxAgileIssueMoveBatch {
		return fmt.Errorf("move jira issues to backlog: Jira allows at most %d issues per request", MaxAgileIssueMoveBatch)
	}
	if c.requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
		defer cancel()
	}
	if c.rest == nil {
		return fmt.Errorf("move jira issues to backlog: REST service unavailable")
	}
	payload := map[string][]string{"issues": keys}
	resp, err := c.restCallWithRetry(ctx, http.MethodPost, "rest/agile/1.0/backlog/issue", "", payload, nil)
	if err != nil {
		return agileError("move jira issues to backlog", resp, err)
	}
	return nil
}

func (c *Client) updateSprint(ctx context.Context, operation string, sprintID int, payload map[string]any) (Sprint, error) {
	if sprintID <= 0 {
		return Sprint{}, fmt.Errorf("%s: missing sprint ID", operation)
	}
	if c.requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
		defer cancel()
	}
	if c.rest == nil {
		return Sprint{}, fmt.Errorf("%s %d: REST service unavailable", operation, sprintID)
	}
	endpoint := fmt.Sprintf("rest/agile/1.0/sprint/%d", sprintID)
	var raw json.RawMessage
	resp, err := c.restCallWithRetry(ctx, http.MethodPost, endpoint, "", payload, &raw)
	if err != nil {
		return Sprint{}, agileError(fmt.Sprintf("%s %d", operation, sprintID), resp, err)
	}
	sprint := parseAgileSprint(gjson.ParseBytes(raw))
	if sprint.ID == 0 {
		sprint.ID = sprintID
	}
	return sprint, nil
}

// agileError wraps an Agile API failure with the HTTP status and Jira's own error message so the
// TUI can explain permission problems and validation errors instead of a bare "failed".
func agileError(operation string, resp *model.ResponseScheme, err error) error {
	code := 0
	message := ""
	if resp != nil {
		code = resp.Code
		message = jiraErrorMessage(resp.Bytes.Bytes())
	}
	if code == http.StatusForbidden || code == http.StatusUnauthorized || errors.Is(err, model.ErrUnauthorized) {
		if code == 0 {
			code = http.StatusUnauthorized
		}
		if message != "" {
			return fmt.Errorf("%s: %w (HTTP %d): %s", operation, ErrSprintPermission, code, message)
		}
		return fmt.Errorf("%s: %w (HTTP %d)", operation, ErrSprintPermission, code)
	}
	if code > 0 && message != "" {
		return fmt.Errorf("%s: HTTP %d: %s: %w", operation, code, message, err)
	}
	if code > 0 {
		return fmt.Errorf("%s: HTTP %d: %w", operation, code, err)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func jiraErrorMessage(body []byte) string {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return ""
	}
	parsed := gjson.ParseBytes(body)
	var messages []string
	for _, item := range parsed.Get("errorMessages").Array() {
		if text := strings.TrimSpace(item.String()); text != "" {
			messages = append(messages, text)
		}
	}
	parsed.Get("errors").ForEach(func(key, value gjson.Result) bool {
		if text := strings.TrimSpace(value.String()); text != "" {
			messages = append(messages, key.String()+": "+text)
		}
		return true
	})
	if text := strings.TrimSpace(parsed.Get("message").String()); text != "" && len(messages) == 0 {
		messages = append(messages, text)
	}
	message := strings.Join(messages, "; ")
	if len(message) > 240 {
		message = message[:240] + "..."
	}
	return message
}

func formatAgileTime(value time.Time) string {
	return value.Format("2006-01-02T15:04:05.000Z07:00")
}

func parseBoardEstimationField(raw json.RawMessage) (EstimationField, bool) {
	if len(raw) == 0 || !gjson.ValidBytes(raw) {
		return EstimationField{}, false
	}
	estimation := gjson.GetBytes(raw, "estimation")
	if !strings.EqualFold(estimation.Get("type").String(), "field") {
		return EstimationField{}, false
	}
	id := strings.TrimSpace(estimation.Get("field.fieldId").String())
	if id == "" || timeTrackingFieldIDs[strings.ToLower(id)] {
		return EstimationField{}, false
	}
	return EstimationField{ID: id, Name: strings.TrimSpace(estimation.Get("field.displayName").String())}, true
}

var timeTrackingFieldIDs = map[string]bool{
	"timeoriginalestimate":          true,
	"timeestimate":                  true,
	"aggregatetimeoriginalestimate": true,
	"aggregatetimeestimate":         true,
	"timespent":                     true,
	"aggregatetimespent":            true,
}

var storyPointFieldNames = []string{"story points", "story point estimate"}

func parseStoryPointsField(raw json.RawMessage) (EstimationField, bool) {
	if len(raw) == 0 || !gjson.ValidBytes(raw) {
		return EstimationField{}, false
	}
	fields := gjson.ParseBytes(raw).Array()
	for _, wanted := range storyPointFieldNames {
		for _, field := range fields {
			name := strings.TrimSpace(field.Get("name").String())
			id := strings.TrimSpace(field.Get("id").String())
			if id == "" || !strings.EqualFold(name, wanted) {
				continue
			}
			if schemaType := field.Get("schema.type").String(); schemaType != "" && schemaType != "number" {
				continue
			}
			return EstimationField{ID: id, Name: name}, true
		}
	}
	return EstimationField{}, false
}

func parseSprintIssue(item gjson.Result, pointsFieldID string) SprintIssue {
	fields := item.Get("fields")
	issue := SprintIssue{
		Key:            strings.TrimSpace(item.Get("key").String()),
		Summary:        fields.Get("summary").String(),
		Status:         fields.Get("status.name").String(),
		StatusCategory: fields.Get("status.statusCategory.key").String(),
		Subtask:        fields.Get("issuetype.subtask").Bool(),
	}
	if assignee := fields.Get("assignee"); assignee.Exists() && assignee.Type != gjson.Null {
		issue.AssigneeID = assignee.Get("accountId").String()
		issue.AssigneeName = firstNonEmpty(assignee.Get("displayName").String(), assignee.Get("emailAddress").String())
	}
	if pointsFieldID != "" {
		value := fields.Get(gjsonEscapeKey(pointsFieldID))
		switch value.Type {
		case gjson.Number:
			issue.Points = value.Float()
			issue.Estimated = true
		case gjson.String:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value.String()), 64); err == nil {
				issue.Points = parsed
				issue.Estimated = true
			}
		}
	}
	return issue
}

func parseAgileSprint(raw gjson.Result) Sprint {
	sprint := Sprint{
		ID:      int(raw.Get("id").Int()),
		BoardID: int(raw.Get("originBoardId").Int()),
		Name:    raw.Get("name").String(),
		State:   raw.Get("state").String(),
		Goal:    raw.Get("goal").String(),
	}
	sprint.StartDate = parseAgileTime(raw.Get("startDate").String())
	sprint.EndDate = parseAgileTime(raw.Get("endDate").String())
	sprint.CompleteDate = parseAgileTime(raw.Get("completeDate").String())
	return sprint
}

func parseAgileTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z0700", "2006-01-02T15:04:05.000-07:00"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func gjsonEscapeKey(key string) string {
	replacer := strings.NewReplacer(".", `\.`, "*", `\*`, "?", `\?`, "|", `\|`, "#", `\#`, "@", `\@`)
	return replacer.Replace(key)
}
