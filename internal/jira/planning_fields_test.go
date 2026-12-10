package jira

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	model "github.com/ctreminiom/go-atlassian/v2/pkg/infra/models"
)

const planningFieldMetadata = `[
	{"id": "summary", "name": "Summary"},
	{"id": "customfield_10020", "name": "Sprint", "custom": true, "schema": {"custom": "com.pyxis.greenhopper.jira:gh-sprint"}},
	{"id": "customfield_10026", "name": "Story Points", "custom": true},
	{"id": "customfield_10016", "name": "Story point estimate", "custom": true},
	{"id": "customfield_10021", "name": "Flagged", "custom": true}
]`

func TestSearchIssuesReadsSprintsStoryPointsLabelsAndDoneCategory(t *testing.T) {
	var body bytes.Buffer
	body.WriteString(`{"issues": [
		{"key": "SERV-1", "fields": {
			"customfield_10020": [
				{"id": 7, "boardId": 2905, "name": "Sprint 08", "state": "closed"},
				{"id": 9, "boardId": 2905, "name": "Sprint 09", "state": "active", "goal": "ship it",
				 "startDate": "2026-12-08T14:00:00.000Z", "endDate": "2026-12-22T14:00:00.000Z"}
			],
			"customfield_10016": null,
			"customfield_10026": 3
		}},
		{"key": "SERV-2", "fields": {"customfield_10020": null, "customfield_10016": 0.5}}
	]}`)
	search := &fakeSearchService{
		response: &model.IssueSearchJQLScheme{Issues: []*model.IssueScheme{
			{Key: "SERV-1", Fields: &model.IssueFieldsScheme{
				Summary: "One",
				Labels:  []string{"cpx", "journey"},
				Status:  &model.StatusScheme{Name: "Closed", StatusCategory: &model.StatusCategoryScheme{Key: "done"}},
			}},
			{Key: "SERV-2", Fields: &model.IssueFieldsScheme{
				Summary: "Two",
				Status:  &model.StatusScheme{Name: "New", StatusCategory: &model.StatusCategoryScheme{Key: "new"}},
			}},
		}},
		raw: &model.ResponseScheme{Bytes: body},
	}
	rest := &routedRESTConnector{routes: []restRoute{{match: "rest/api/3/field", body: planningFieldMetadata}}}
	client := &Client{baseURL: "https://example.atlassian.net", search: search, rest: rest}

	issues, err := client.SearchIssues(context.Background(), "filter = 1", 10)
	if err != nil {
		t.Fatalf("SearchIssues() error = %v", err)
	}
	wantFields := []string{"summary", "status", "assignee", "priority", "issuetype", "parent", "subtasks", "labels", "customfield_10020", "customfield_10016", "customfield_10026"}
	if !reflect.DeepEqual(search.fields, wantFields) {
		t.Fatalf("fields = %#v, want %#v", search.fields, wantFields)
	}
	first := issues[0]
	if !first.StatusDone || !reflect.DeepEqual(first.Labels, []string{"cpx", "journey"}) {
		t.Fatalf("first = %#v", first)
	}
	if first.StoryPoints == nil || *first.StoryPoints != 3 {
		t.Fatalf("story points should fall back to the Story Points field when the estimate is null: %v", first.StoryPoints)
	}
	if len(first.Sprints) != 2 {
		t.Fatalf("sprints = %#v", first.Sprints)
	}
	active := first.Sprints[1]
	wantStart := time.Date(2026, time.December, 8, 14, 0, 0, 0, time.UTC)
	if active.ID != 9 || active.State != "active" || active.Goal != "ship it" || active.BoardID != 2905 || !active.StartDate.Equal(wantStart) {
		t.Fatalf("active sprint = %#v", active)
	}
	second := issues[1]
	if second.StatusDone || second.Sprints != nil || second.StoryPoints == nil || *second.StoryPoints != 0.5 {
		t.Fatalf("second = %#v", second)
	}

	if _, err := client.SearchIssues(context.Background(), "filter = 1", 10); err != nil {
		t.Fatalf("second SearchIssues() error = %v", err)
	}
	if calls := rest.callsContaining("rest/api/3/field"); len(calls) != 1 {
		t.Fatalf("field metadata calls = %d, want one cached lookup", len(calls))
	}
}

func TestSearchIssuesLoadsWithoutFieldMetadata(t *testing.T) {
	search := &fakeSearchService{response: &model.IssueSearchJQLScheme{Issues: []*model.IssueScheme{{Key: "SERV-1"}}}}
	rest := &routedRESTConnector{}
	client := &Client{search: search, rest: rest}

	issues, err := client.SearchIssues(context.Background(), "filter = 1", 10)
	if err != nil || len(issues) != 1 {
		t.Fatalf("SearchIssues() = %#v, %v; a failed field lookup must not fail the list", issues, err)
	}
	for _, field := range search.fields {
		if strings.HasPrefix(field, "customfield_") {
			t.Fatalf("fields = %v, want no custom fields without metadata", search.fields)
		}
	}
	if _, err := client.SearchIssues(context.Background(), "filter = 1", 10); err != nil {
		t.Fatal(err)
	}
	if calls := rest.callsContaining("rest/api/3/field"); len(calls) != 2 {
		t.Fatalf("field metadata calls = %d, want a retry after a failed lookup", len(calls))
	}
}

func TestGetIssueReadsSprintsAndStoryPoints(t *testing.T) {
	rest := &routedRESTConnector{routes: []restRoute{
		{match: "rest/api/3/field", body: planningFieldMetadata},
		{match: "rest/api/3/issue/SERV-1", body: `{"key": "SERV-1", "fields": {
			"summary": "Parent story",
			"customfield_10020": [{"id": 9, "name": "Sprint 09", "state": "active"}],
			"customfield_10016": 5
		}}`},
	}}
	client := &Client{baseURL: "https://example.atlassian.net", rest: rest}

	detail, err := client.GetIssue(context.Background(), "SERV-1")
	if err != nil {
		t.Fatalf("GetIssue() error = %v", err)
	}
	if len(detail.Sprints) != 1 || detail.Sprints[0].ID != 9 || detail.Sprints[0].State != "active" {
		t.Fatalf("sprints = %#v", detail.Sprints)
	}
	if detail.StoryPoints == nil || *detail.StoryPoints != 5 {
		t.Fatalf("story points = %v", detail.StoryPoints)
	}
	calls := rest.callsContaining("rest/api/3/issue/SERV-1")
	if len(calls) != 1 || !strings.Contains(calls[0], "customfield_10020") {
		t.Fatalf("issue calls = %v, want the sprint field requested", calls)
	}
}
