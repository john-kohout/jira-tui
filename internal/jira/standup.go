package jira

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	model "github.com/ctreminiom/go-atlassian/v2/pkg/infra/models"
)

// standupMaxPages bounds the paged standup search so a misconfigured JQL
// cannot turn one standup load into an unbounded crawl.
const standupMaxPages = 10

// changelogTailPageSize is how many of the newest changelog entries are
// fetched when a search result's embedded changelog was truncated.
const changelogTailPageSize = 100

var customFieldIDPattern = regexp.MustCompile(`^customfield_(\d+)$`)

// StandupIssue is an active-sprint ticket with the extra signals the standup
// screen needs: status ID and category, last update, Flagged state, open
// blockers, and its recent changelog.
type StandupIssue struct {
	Issue
	StatusID       string
	StatusCategory string
	Updated        time.Time
	Flagged        bool
	BlockedBy      []string
	History        []ChangeHistory
}

// ChangeHistory is one changelog entry: one author changing one or more fields
// at the same time.
type ChangeHistory struct {
	Author  string
	Created time.Time
	Items   []ChangeItem
}

type ChangeItem struct {
	Field string
	From  string
	To    string
}

// BoardColumn is one agile board column and the status IDs mapped to it.
type BoardColumn struct {
	Name      string
	StatusIDs []string
}

type boardConfigurationResponse struct {
	ColumnConfig struct {
		Columns []struct {
			Name     string `json:"name"`
			Statuses []struct {
				ID string `json:"id"`
			} `json:"statuses"`
		} `json:"columns"`
	} `json:"columnConfig"`
}

type standupSearchResponse struct {
	Issues        []issueDetailResponse `json:"issues"`
	NextPageToken string                `json:"nextPageToken"`
	IsLast        bool                  `json:"isLast"`
}

type jiraFieldResponse struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Custom bool   `json:"custom"`
	Schema struct {
		Custom string `json:"custom"`
	} `json:"schema"`
}

type changelogPageResponse struct {
	StartAt    int                                  `json:"startAt"`
	MaxResults int                                  `json:"maxResults"`
	Total      int                                  `json:"total"`
	IsLast     bool                                 `json:"isLast"`
	Values     []*model.IssueChangelogHistoryScheme `json:"values"`
}

// TeamClauseJQL builds the JQL clause that limits a search to one team value
// of a custom field. Numeric IDs (select-list option IDs) are compared
// unquoted; anything else (such as Atlassian Team UUIDs) is quoted.
func TeamClauseJQL(fieldID string, teamID string) string {
	fieldID = strings.TrimSpace(fieldID)
	teamID = strings.TrimSpace(teamID)
	if fieldID == "" || teamID == "" {
		return ""
	}
	field := fieldID
	if match := customFieldIDPattern.FindStringSubmatch(fieldID); match != nil {
		field = "cf[" + match[1] + "]"
	}
	if _, err := strconv.Atoi(teamID); err == nil {
		return field + " = " + teamID
	}
	return field + ` = "` + strings.ReplaceAll(teamID, `"`, `\"`) + `"`
}

// SearchStandupIssues runs one paged JQL search with the changelog expanded
// so a whole sprint's recent movement arrives in a few requests instead of one
// request per ticket. Only tickets whose embedded changelog was truncated and
// that were updated since `since` or are in progress get a follow-up request
// for their newest changelog page.
func (c *Client) SearchStandupIssues(ctx context.Context, jql string, since time.Time, maxResults int) ([]StandupIssue, error) {
	jql = strings.TrimSpace(jql)
	if jql == "" {
		return nil, fmt.Errorf("search standup issues: empty JQL")
	}
	if maxResults <= 0 {
		maxResults = 200
	}
	// Each HTTP request is bounded by the client's request timeout; the
	// caller's context (the worker request timeout) bounds the whole load.
	if c.rest == nil {
		return nil, fmt.Errorf("search standup issues: REST service unavailable")
	}

	flaggedFieldID, err := c.flaggedFieldID(ctx)
	if err != nil {
		return nil, fmt.Errorf("search standup issues: %w", err)
	}
	fields := []string{"summary", "status", "assignee", "issuetype", "parent", "updated", "issuelinks"}
	if flaggedFieldID != "" {
		fields = append(fields, flaggedFieldID)
	}

	var issues []StandupIssue
	nextPageToken := ""
	for page := 0; page < standupMaxPages && len(issues) < maxResults; page++ {
		values := url.Values{}
		values.Set("jql", jql)
		values.Set("fields", strings.Join(fields, ","))
		values.Set("expand", "changelog")
		values.Set("maxResults", strconv.Itoa(min(100, maxResults-len(issues))))
		if nextPageToken != "" {
			values.Set("nextPageToken", nextPageToken)
		}
		var response standupSearchResponse
		if _, err := c.restCallWithRetry(ctx, http.MethodGet, "rest/api/3/search/jql?"+values.Encode(), "", nil, &response); err != nil {
			return nil, fmt.Errorf("search standup issues: %w", err)
		}
		for index := range response.Issues {
			raw := response.Issues[index]
			issue := c.parseStandupIssue(&raw.IssueScheme, raw.RawFields, flaggedFieldID)
			inProgress := strings.EqualFold(issue.StatusCategory, "indeterminate")
			if changelogTruncated(raw.Changelog) && (inProgress || !issue.Updated.Before(since)) {
				history, err := c.changelogTail(ctx, issue.Key)
				if err != nil {
					return nil, fmt.Errorf("search standup issues: %w", err)
				}
				issue.History = history
			}
			issues = append(issues, issue)
		}
		nextPageToken = strings.TrimSpace(response.NextPageToken)
		if response.IsLast || nextPageToken == "" || len(response.Issues) == 0 {
			break
		}
	}
	if len(issues) > maxResults {
		issues = issues[:maxResults]
	}
	return issues, nil
}

// GetBoardColumns returns a board's columns in display order. Columns with no
// mapped status hold no tickets and are left out.
func (c *Client) GetBoardColumns(ctx context.Context, boardID int) ([]BoardColumn, error) {
	if boardID <= 0 {
		return nil, fmt.Errorf("get jira board columns: missing board ID")
	}
	if c.requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
		defer cancel()
	}
	if c.rest == nil {
		return nil, fmt.Errorf("get jira board columns %d: REST service unavailable", boardID)
	}
	var response boardConfigurationResponse
	endpoint := fmt.Sprintf("rest/agile/1.0/board/%d/configuration", boardID)
	if _, err := c.restCallWithRetry(ctx, http.MethodGet, endpoint, "", nil, &response); err != nil {
		return nil, fmt.Errorf("get jira board columns %d: %w", boardID, err)
	}
	var columns []BoardColumn
	for _, raw := range response.ColumnConfig.Columns {
		column := BoardColumn{Name: strings.TrimSpace(raw.Name)}
		for _, status := range raw.Statuses {
			if id := strings.TrimSpace(status.ID); id != "" {
				column.StatusIDs = append(column.StatusIDs, id)
			}
		}
		if column.Name != "" && len(column.StatusIDs) > 0 {
			columns = append(columns, column)
		}
	}
	return columns, nil
}

// flaggedFieldID finds Jira's "Flagged" (impediment) custom field from field
// metadata instead of assuming one site's customfield ID. An empty ID with a
// nil error means the site has no Flagged field.
func (c *Client) flaggedFieldID(ctx context.Context) (string, error) {
	if err := c.loadFieldIDs(ctx); err != nil {
		return "", err
	}
	c.fieldMu.Lock()
	defer c.fieldMu.Unlock()
	return c.flaggedField, nil
}

// sprintFieldID finds Jira Software's Sprint custom field from field metadata
// (schema custom type gh-sprint) instead of assuming one site's customfield
// ID. An empty ID with a nil error means the site has no Sprint field.
func (c *Client) sprintFieldID(ctx context.Context) (string, error) {
	if err := c.loadFieldIDs(ctx); err != nil {
		return "", err
	}
	c.fieldMu.Lock()
	defer c.fieldMu.Unlock()
	return c.sprintField, nil
}

// loadFieldIDs reads the site's field list once per client and caches the
// custom field IDs the TUI needs. A failed load is not cached, so the next
// caller retries.
func (c *Client) loadFieldIDs(ctx context.Context) error {
	c.fieldMu.Lock()
	defer c.fieldMu.Unlock()
	if c.fieldIDsKnown {
		return nil
	}
	var fields []jiraFieldResponse
	if _, err := c.restCallWithRetry(ctx, http.MethodGet, "rest/api/3/field", "", nil, &fields); err != nil {
		return fmt.Errorf("load jira fields: %w", err)
	}
	c.flaggedField = ""
	c.sprintField = ""
	for _, field := range fields {
		if !field.Custom {
			continue
		}
		id := strings.TrimSpace(field.ID)
		if c.flaggedField == "" && strings.EqualFold(strings.TrimSpace(field.Name), "Flagged") {
			c.flaggedField = id
		}
		if c.sprintField == "" && strings.Contains(field.Schema.Custom, "gh-sprint") {
			c.sprintField = id
		}
	}
	c.fieldIDsKnown = true
	return nil
}

func (c *Client) changelogTail(ctx context.Context, key string) ([]ChangeHistory, error) {
	endpoint := "rest/api/3/issue/" + url.PathEscape(key) + "/changelog"
	var first changelogPageResponse
	if _, err := c.restCallWithRetry(ctx, http.MethodGet, endpoint+"?maxResults=1", "", nil, &first); err != nil {
		return nil, fmt.Errorf("load changelog for %s: %w", key, err)
	}
	startAt := max(0, first.Total-changelogTailPageSize)
	var page changelogPageResponse
	query := "?startAt=" + strconv.Itoa(startAt) + "&maxResults=" + strconv.Itoa(changelogTailPageSize)
	if _, err := c.restCallWithRetry(ctx, http.MethodGet, endpoint+query, "", nil, &page); err != nil {
		return nil, fmt.Errorf("load changelog for %s: %w", key, err)
	}
	return parseChangeHistories(page.Values), nil
}

func changelogTruncated(changelog *model.IssueChangelogScheme) bool {
	if changelog == nil {
		return false
	}
	return changelog.Total > len(changelog.Histories)
}

func (c *Client) parseStandupIssue(raw *model.IssueScheme, rawFields map[string]json.RawMessage, flaggedFieldID string) StandupIssue {
	issue := StandupIssue{Issue: c.parseIssue(raw)}
	if raw == nil {
		return issue
	}
	if fields := raw.Fields; fields != nil {
		if fields.Status != nil {
			issue.StatusID = strings.TrimSpace(fields.Status.ID)
			if fields.Status.StatusCategory != nil {
				issue.StatusCategory = strings.TrimSpace(fields.Status.StatusCategory.Key)
			}
		}
		if fields.Updated != nil {
			issue.Updated = time.Time(*fields.Updated)
		}
		issue.BlockedBy = openBlockers(fields.IssueLinks)
	}
	if flaggedFieldID != "" {
		issue.Flagged = flaggedValueSet(rawFields[flaggedFieldID])
	}
	if raw.Changelog != nil {
		issue.History = parseChangeHistories(raw.Changelog.Histories)
	}
	return issue
}

// openBlockers returns keys of linked issues this ticket "is blocked by" that
// are not yet done. Jira puts the blocking issue in inwardIssue when the
// current issue is the blocked side of a Blocks link.
func openBlockers(links []*model.IssueLinkScheme) []string {
	var blockers []string
	for _, link := range links {
		if link == nil || link.Type == nil || link.InwardIssue == nil {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(link.Type.Inward), "is blocked by") {
			continue
		}
		blocker := link.InwardIssue
		if blocker.Fields != nil && blocker.Fields.Status != nil && blocker.Fields.Status.StatusCategory != nil &&
			strings.EqualFold(blocker.Fields.Status.StatusCategory.Key, "done") {
			continue
		}
		if key := strings.TrimSpace(blocker.Key); key != "" {
			blockers = append(blockers, key)
		}
	}
	return blockers
}

// flaggedValueSet reports whether a Flagged checkbox field has any value.
// Jira stores it as an array of options such as [{"value":"Impediment"}].
func flaggedValueSet(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "[]" {
		return false
	}
	var options []json.RawMessage
	if err := json.Unmarshal(raw, &options); err == nil {
		return len(options) > 0
	}
	return true
}

func parseChangeHistories(histories []*model.IssueChangelogHistoryScheme) []ChangeHistory {
	parsed := make([]ChangeHistory, 0, len(histories))
	for _, history := range histories {
		if history == nil {
			continue
		}
		entry := ChangeHistory{Created: parseJiraCommentTime(history.Created)}
		if history.Author != nil {
			entry.Author = strings.TrimSpace(history.Author.DisplayName)
		}
		for _, item := range history.Items {
			if item == nil {
				continue
			}
			entry.Items = append(entry.Items, ChangeItem{
				Field: strings.TrimSpace(item.Field),
				From:  strings.TrimSpace(item.FromString),
				To:    strings.TrimSpace(item.ToString),
			})
		}
		parsed = append(parsed, entry)
	}
	return parsed
}
