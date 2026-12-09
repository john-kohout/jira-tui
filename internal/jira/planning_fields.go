package jira

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	model "github.com/ctreminiom/go-atlassian/v2/pkg/infra/models"
)

const sprintFieldSchema = "com.pyxis.greenhopper.jira:gh-sprint"

// storyPointFieldNames are the names Jira Cloud gives its estimate fields:
// company-managed projects have used both over time, so a site can carry
// both and fill either.
var storyPointFieldNames = []string{"Story point estimate", "Story Points"}

// siteFieldIDs holds the custom field IDs this client reads by meaning
// rather than by one site's customfield number.
type siteFieldIDs struct {
	flagged     string
	sprint      string
	storyPoints []string
}

// loadSiteFieldIDs reads the site's field metadata once per client. A failed
// lookup is not cached so the next caller retries it.
func (c *Client) loadSiteFieldIDs(ctx context.Context) (siteFieldIDs, error) {
	c.fieldMu.Lock()
	defer c.fieldMu.Unlock()
	if c.siteFieldsKnown {
		return c.siteFields, nil
	}
	var fields []jiraFieldResponse
	if _, err := c.restCallWithRetry(ctx, http.MethodGet, "rest/api/3/field", "", nil, &fields); err != nil {
		return siteFieldIDs{}, fmt.Errorf("load jira fields: %w", err)
	}
	c.siteFields = parseSiteFieldIDs(fields)
	c.siteFieldsKnown = true
	return c.siteFields, nil
}

func parseSiteFieldIDs(fields []jiraFieldResponse) siteFieldIDs {
	var ids siteFieldIDs
	storyPoints := make(map[string]string)
	for _, field := range fields {
		if !field.Custom {
			continue
		}
		id := strings.TrimSpace(field.ID)
		name := strings.TrimSpace(field.Name)
		if id == "" {
			continue
		}
		if ids.flagged == "" && strings.EqualFold(name, "Flagged") {
			ids.flagged = id
		}
		if ids.sprint == "" && strings.EqualFold(strings.TrimSpace(field.Schema.Custom), sprintFieldSchema) {
			ids.sprint = id
		}
		for _, candidate := range storyPointFieldNames {
			if strings.EqualFold(name, candidate) && storyPoints[candidate] == "" {
				storyPoints[candidate] = id
			}
		}
	}
	for _, candidate := range storyPointFieldNames {
		if id := storyPoints[candidate]; id != "" {
			ids.storyPoints = append(ids.storyPoints, id)
		}
	}
	return ids
}

// planningFields are the custom fields the issue list reads for sprint
// grouping and estimates.
type planningFields struct {
	sprint      string
	storyPoints []string
}

// planningFieldIDs is best effort: without field metadata the list still
// loads, it just has no sprint or estimate data.
func (c *Client) planningFieldIDs(ctx context.Context) planningFields {
	if c.rest == nil {
		return planningFields{}
	}
	fields, err := c.loadSiteFieldIDs(ctx)
	if err != nil {
		return planningFields{}
	}
	return planningFields{sprint: fields.sprint, storyPoints: fields.storyPoints}
}

func (p planningFields) fieldList() []string {
	var fields []string
	if p.sprint != "" {
		fields = append(fields, p.sprint)
	}
	return append(fields, p.storyPoints...)
}

func (p planningFields) apply(issue *Issue, rawFields map[string]json.RawMessage) {
	if issue == nil || len(rawFields) == 0 {
		return
	}
	if p.sprint != "" {
		issue.Sprints = parseIssueSprints(rawFields[p.sprint])
	}
	for _, fieldID := range p.storyPoints {
		if points, ok := parseStoryPoints(rawFields[fieldID]); ok {
			issue.StoryPoints = &points
			break
		}
	}
}

type issueSprintResponse struct {
	ID           int       `json:"id"`
	BoardID      int       `json:"boardId"`
	Name         string    `json:"name"`
	State        string    `json:"state"`
	Goal         string    `json:"goal"`
	StartDate    time.Time `json:"startDate"`
	EndDate      time.Time `json:"endDate"`
	CompleteDate time.Time `json:"completeDate"`
}

func parseIssueSprints(raw json.RawMessage) []Sprint {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var values []issueSprintResponse
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil
	}
	sprints := make([]Sprint, 0, len(values))
	for _, value := range values {
		if value.ID == 0 && strings.TrimSpace(value.Name) == "" {
			continue
		}
		sprints = append(sprints, Sprint{
			ID:           value.ID,
			BoardID:      value.BoardID,
			Name:         strings.TrimSpace(value.Name),
			State:        strings.ToLower(strings.TrimSpace(value.State)),
			Goal:         strings.TrimSpace(value.Goal),
			StartDate:    value.StartDate,
			EndDate:      value.EndDate,
			CompleteDate: value.CompleteDate,
		})
	}
	if len(sprints) == 0 {
		return nil
	}
	return sprints
}

func parseStoryPoints(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	var points float64
	if err := json.Unmarshal(raw, &points); err != nil {
		return 0, false
	}
	return points, true
}

func searchRawFieldsByKey(response *model.ResponseScheme) map[string]map[string]json.RawMessage {
	if response == nil || response.Bytes.Len() == 0 {
		return nil
	}
	var body struct {
		Issues []struct {
			Key    string                     `json:"key"`
			Fields map[string]json.RawMessage `json:"fields"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(response.Bytes.Bytes(), &body); err != nil {
		return nil
	}
	byKey := make(map[string]map[string]json.RawMessage, len(body.Issues))
	for _, issue := range body.Issues {
		if key := strings.TrimSpace(issue.Key); key != "" {
			byKey[key] = issue.Fields
		}
	}
	return byKey
}
