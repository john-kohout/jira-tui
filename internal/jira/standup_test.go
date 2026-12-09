package jira

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	model "github.com/ctreminiom/go-atlassian/v2/pkg/infra/models"
)

// routedRESTConnector answers REST calls from canned JSON keyed by the first
// matching endpoint substring, in route order.
type routedRESTConnector struct {
	routes  []restRoute
	pending string
	calls   []string
}

type restRoute struct {
	match string
	body  string
}

func (r *routedRESTConnector) NewRequest(_ context.Context, _ string, endpoint string, _ string, _ interface{}) (*http.Request, error) {
	r.pending = endpoint
	return &http.Request{}, nil
}

func (r *routedRESTConnector) Call(_ *http.Request, v interface{}) (*model.ResponseScheme, error) {
	endpoint := r.pending
	r.calls = append(r.calls, endpoint)
	for _, route := range r.routes {
		if strings.Contains(endpoint, route.match) {
			if err := json.Unmarshal([]byte(route.body), v); err != nil {
				return nil, fmt.Errorf("decode %s: %w", endpoint, err)
			}
			return &model.ResponseScheme{}, nil
		}
	}
	return nil, fmt.Errorf("unexpected endpoint %s", endpoint)
}

func (r *routedRESTConnector) callsContaining(fragment string) []string {
	var matches []string
	for _, call := range r.calls {
		if strings.Contains(call, fragment) {
			matches = append(matches, call)
		}
	}
	return matches
}

const standupFieldsJSON = `[
	{"id": "summary", "name": "Summary", "custom": false},
	{"id": "customfield_10021", "name": "Flagged", "custom": true},
	{"id": "customfield_10001", "name": "Team", "custom": true}
]`

const standupPageOneJSON = `{
	"nextPageToken": "page-2",
	"isLast": false,
	"issues": [
		{
			"key": "PROJ-1",
			"fields": {
				"summary": "Flagged and blocked",
				"status": {"id": "3", "name": "In Progress", "statusCategory": {"key": "indeterminate"}},
				"assignee": {"displayName": "Ann Example"},
				"issuetype": {"name": "Story"},
				"updated": "2026-12-08T09:30:00.000-0500",
				"customfield_10021": [{"value": "Impediment"}],
				"issuelinks": [
					{"type": {"name": "Blocks", "inward": "is blocked by", "outward": "blocks"},
					 "inwardIssue": {"key": "PROJ-9", "fields": {"status": {"name": "In Progress", "statusCategory": {"key": "indeterminate"}}}}},
					{"type": {"name": "Blocks", "inward": "is blocked by", "outward": "blocks"},
					 "inwardIssue": {"key": "PROJ-8", "fields": {"status": {"name": "Done", "statusCategory": {"key": "done"}}}}},
					{"type": {"name": "Blocks", "inward": "is blocked by", "outward": "blocks"},
					 "outwardIssue": {"key": "PROJ-7", "fields": {"status": {"name": "To Do", "statusCategory": {"key": "new"}}}}}
				]
			},
			"changelog": {"startAt": 0, "maxResults": 1, "total": 1, "histories": [
				{"author": {"displayName": "Ann Example"}, "created": "2026-12-08T09:30:00.000-0500",
				 "items": [{"field": "status", "fromString": "To Do", "toString": "In Progress"}]}
			]}
		},
		{
			"key": "PROJ-2",
			"fields": {
				"summary": "Long history",
				"status": {"name": "In Review", "statusCategory": {"key": "indeterminate"}},
				"assignee": {"displayName": "Bob Example"},
				"updated": "2026-12-08T08:00:00.000-0500",
				"customfield_10021": null
			},
			"changelog": {"startAt": 0, "maxResults": 1, "total": 150, "histories": [
				{"created": "2026-01-02T09:00:00.000-0500", "items": [{"field": "summary"}]}
			]}
		}
	]
}`

const standupPageTwoJSON = `{
	"isLast": true,
	"issues": [
		{
			"key": "PROJ-3",
			"fields": {
				"summary": "Old long history",
				"status": {"name": "To Do", "statusCategory": {"key": "new"}},
				"updated": "2026-11-01T08:00:00.000-0500"
			},
			"changelog": {"startAt": 0, "maxResults": 1, "total": 300, "histories": []}
		},
		{
			"key": "PROJ-4",
			"fields": {
				"summary": "Stuck with long history",
				"status": {"name": "In Progress", "statusCategory": {"key": "indeterminate"}},
				"updated": "2026-11-20T08:00:00.000-0500"
			},
			"changelog": {"startAt": 0, "maxResults": 1, "total": 120, "histories": [
				{"created": "2026-01-02T09:00:00.000-0500", "items": [{"field": "summary"}]}
			]}
		}
	]
}`

func standupConnector() *routedRESTConnector {
	return &routedRESTConnector{routes: []restRoute{
		{match: "rest/api/3/field", body: standupFieldsJSON},
		{match: "nextPageToken=page-2", body: standupPageTwoJSON},
		{match: "rest/api/3/search/jql?", body: standupPageOneJSON},
		{match: "issue/PROJ-2/changelog?maxResults=1", body: `{"startAt": 0, "maxResults": 1, "total": 150, "values": []}`},
		{match: "issue/PROJ-2/changelog?startAt=50&maxResults=100", body: `{"startAt": 50, "maxResults": 100, "total": 150, "isLast": true, "values": [
			{"author": {"displayName": "Bob Example"}, "created": "2026-12-08T08:00:00.000-0500",
			 "items": [{"field": "status", "fromString": "In Progress", "toString": "In Review"}]}
		]}`},
		{match: "issue/PROJ-4/changelog?maxResults=1", body: `{"startAt": 0, "maxResults": 1, "total": 120, "values": []}`},
		{match: "issue/PROJ-4/changelog?startAt=20&maxResults=100", body: `{"startAt": 20, "maxResults": 100, "total": 120, "isLast": true, "values": [
			{"created": "2026-11-20T08:00:00.000-0500", "items": [{"field": "status", "fromString": "To Do", "toString": "In Progress"}]}
		]}`},
	}}
}

func TestSearchStandupIssuesExpandsChangelogAndFlags(t *testing.T) {
	rest := standupConnector()
	client := &Client{rest: rest, baseURL: "https://example.atlassian.net"}
	since := time.Date(2026, time.December, 7, 9, 0, 0, 0, time.FixedZone("UTC-5", -5*60*60))

	issues, err := client.SearchStandupIssues(context.Background(), "sprint = 42", since, 0)
	if err != nil {
		t.Fatalf("SearchStandupIssues() error = %v", err)
	}

	searches := rest.callsContaining("rest/api/3/search/jql?")
	if len(searches) != 2 {
		t.Fatalf("search calls = %v, want two pages", searches)
	}
	for _, want := range []string{"expand=changelog", "jql=sprint+%3D+42", "customfield_10021", "issuelinks", "updated"} {
		if !strings.Contains(searches[0], want) {
			t.Fatalf("first search %q missing %q", searches[0], want)
		}
	}
	if !strings.Contains(searches[1], "nextPageToken=page-2") {
		t.Fatalf("second search %q should continue from the page token", searches[1])
	}

	if len(issues) != 4 {
		t.Fatalf("issues = %#v", issues)
	}
	if got := []string{issues[0].Key, issues[1].Key, issues[2].Key, issues[3].Key}; !reflect.DeepEqual(got, []string{"PROJ-1", "PROJ-2", "PROJ-3", "PROJ-4"}) {
		t.Fatalf("issues = %#v", issues)
	}
	first := issues[0]
	if !first.Flagged || first.StatusID != "3" || first.StatusCategory != "indeterminate" || first.Assignee != "Ann Example" {
		t.Fatalf("first issue = %#v", first)
	}
	if !reflect.DeepEqual(first.BlockedBy, []string{"PROJ-9"}) {
		t.Fatalf("blocked by = %v, want only the open inward blocker", first.BlockedBy)
	}
	if len(first.History) != 1 || first.History[0].Items[0] != (ChangeItem{Field: "status", From: "To Do", To: "In Progress"}) || first.History[0].Author != "Ann Example" {
		t.Fatalf("first history = %#v", first.History)
	}
	if first.Updated.IsZero() || !first.History[0].Created.Equal(first.Updated) {
		t.Fatalf("times: updated %s history %s", first.Updated, first.History[0].Created)
	}

	second := issues[1]
	if second.Flagged {
		t.Fatal("null Flagged value must not flag the ticket")
	}
	if len(second.History) != 1 || second.History[0].Items[0].To != "In Review" {
		t.Fatalf("truncated changelog should be replaced by its newest page: %#v", second.History)
	}
	if calls := rest.callsContaining("issue/PROJ-3/changelog"); len(calls) != 0 {
		t.Fatalf("PROJ-3 was not updated since the window and must not fetch its changelog: %v", calls)
	}
	stuck := issues[3]
	if calls := rest.callsContaining("issue/PROJ-4/changelog?startAt=20"); len(calls) != 1 {
		t.Fatalf("in-progress PROJ-4 needs its newest changelog page for the stale clock even when not updated since the window: %v", rest.calls)
	}
	if len(stuck.History) != 1 || stuck.History[0].Items[0].To != "In Progress" {
		t.Fatalf("PROJ-4 truncated changelog should be replaced by its newest page: %#v", stuck.History)
	}

	if _, err := client.SearchStandupIssues(context.Background(), "sprint = 42", since, 0); err != nil {
		t.Fatalf("second SearchStandupIssues() error = %v", err)
	}
	if calls := rest.callsContaining("rest/api/3/field"); len(calls) != 1 {
		t.Fatalf("field metadata calls = %d, want the Flagged field cached after the first lookup", len(calls))
	}
}

func TestSearchStandupIssuesWithoutFlaggedField(t *testing.T) {
	rest := &routedRESTConnector{routes: []restRoute{
		{match: "rest/api/3/field", body: `[{"id": "summary", "name": "Summary"}]`},
		{match: "rest/api/3/search/jql?", body: `{"isLast": true, "issues": [{"key": "PROJ-1", "fields": {"summary": "x"}}]}`},
	}}
	client := &Client{rest: rest}

	issues, err := client.SearchStandupIssues(context.Background(), "sprint = 1", time.Time{}, 10)
	if err != nil {
		t.Fatalf("SearchStandupIssues() error = %v", err)
	}
	if len(issues) != 1 || issues[0].Flagged {
		t.Fatalf("issues = %#v", issues)
	}
	if strings.Contains(rest.callsContaining("search/jql")[0], "customfield") {
		t.Fatalf("search should not request a Flagged field the site does not have: %s", rest.calls[1])
	}
}

func TestTeamClauseJQL(t *testing.T) {
	tests := []struct {
		field, team, want string
	}{
		{"customfield_10001", "10010", "cf[10001] = 10010"},
		{"customfield_10001", "36885b3c-1bf0-4f85-a357-c5b858c31de4", `cf[10001] = "36885b3c-1bf0-4f85-a357-c5b858c31de4"`},
		{"Team", `odd "name"`, `Team = "odd \"name\""`},
		{"customfield_10001", "", ""},
		{"", "10010", ""},
	}
	for _, test := range tests {
		if got := TeamClauseJQL(test.field, test.team); got != test.want {
			t.Fatalf("TeamClauseJQL(%q, %q) = %q, want %q", test.field, test.team, got, test.want)
		}
	}
}

func TestGetBoardColumnsKeepsBoardOrderAndMappedStatuses(t *testing.T) {
	rest := &routedRESTConnector{routes: []restRoute{
		{match: "rest/agile/1.0/board/100/configuration", body: `{"columnConfig": {"columns": [
			{"name": "Backlog", "statuses": []},
			{"name": "To Do", "statuses": [{"id": "1"}]},
			{"name": "In Progress", "statuses": [{"id": "3"}, {"id": "4"}]},
			{"name": "Review", "statuses": [{"id": "10002"}]},
			{"name": "Done", "statuses": [{"id": "10003"}]}
		]}}`},
	}}
	client := &Client{rest: rest}

	columns, err := client.GetBoardColumns(context.Background(), 100)
	if err != nil {
		t.Fatalf("GetBoardColumns() error = %v", err)
	}
	want := []BoardColumn{
		{Name: "To Do", StatusIDs: []string{"1"}},
		{Name: "In Progress", StatusIDs: []string{"3", "4"}},
		{Name: "Review", StatusIDs: []string{"10002"}},
		{Name: "Done", StatusIDs: []string{"10003"}},
	}
	if !reflect.DeepEqual(columns, want) {
		t.Fatalf("columns = %#v, want %#v (an empty Backlog column holds no tickets)", columns, want)
	}
	if _, err := client.GetBoardColumns(context.Background(), 0); err == nil {
		t.Fatal("a missing board ID should fail without calling Jira")
	}
}

func TestGetBoardFilterIDReadsBoardConfiguration(t *testing.T) {
	rest := &routedRESTConnector{routes: []restRoute{
		{match: "rest/agile/1.0/board/100/configuration", body: `{"id": 100, "filter": {"id": "4242", "self": "x"}}`},
		{match: "rest/agile/1.0/board/200/configuration", body: `{"id": 200}`},
	}}
	client := &Client{rest: rest}

	filterID, err := client.GetBoardFilterID(context.Background(), 100)
	if err != nil || filterID != 4242 {
		t.Fatalf("GetBoardFilterID() = %d, %v; want 4242", filterID, err)
	}
	if _, err := client.GetBoardFilterID(context.Background(), 200); err == nil {
		t.Fatal("a board configuration without a filter should fail")
	}
	if _, err := client.GetBoardFilterID(context.Background(), 0); err == nil {
		t.Fatal("a missing board ID should fail without calling Jira")
	}
}
