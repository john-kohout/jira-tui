package jira

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const sprintFieldsJSON = `[
	{"id": "summary", "name": "Summary", "custom": false},
	{"id": "customfield_10020", "name": "Sprint", "custom": true, "schema": {"type": "array", "items": "json", "custom": "com.pyxis.greenhopper.jira:gh-sprint"}},
	{"id": "customfield_10021", "name": "Flagged", "custom": true}
]`

func TestGetIssueRequestsResolvedSprintFieldAndTeam(t *testing.T) {
	rest := &routedRESTConnector{routes: []restRoute{
		{match: "rest/api/3/field", body: sprintFieldsJSON},
		{match: "rest/api/3/issue/ABC-1", body: `{"key": "ABC-1", "fields": {
			"summary": "x",
			"customfield_10020": [
				{"id": 6, "name": "Sprint 23", "state": "closed", "completeDate": "2026-11-20T00:00:00.000Z"},
				{"id": 7, "name": "Sprint 24", "state": "active"}
			],
			"customfield_10104": {"id": "10500", "value": "Platform"}
		}}`},
	}}
	client := &Client{rest: rest, teamFieldID: "customfield_10104"}

	detail, err := client.GetIssue(context.Background(), "ABC-1")
	if err != nil {
		t.Fatalf("GetIssue() error = %v", err)
	}
	if !detail.SprintKnown || detail.Sprint != (IssueSprint{ID: 7, Name: "Sprint 24", State: "active"}) {
		t.Fatalf("sprint = %#v known=%v, want active Sprint 24", detail.Sprint, detail.SprintKnown)
	}
	if detail.TeamID != "10500" || detail.TeamName != "Platform" {
		t.Fatalf("team = %q/%q, want single-select option value", detail.TeamID, detail.TeamName)
	}
	issueCalls := rest.callsContaining("rest/api/3/issue/ABC-1")
	if len(issueCalls) != 1 {
		t.Fatalf("issue calls = %v", rest.calls)
	}
	fields := strings.Split(strings.SplitN(issueCalls[0], "fields=", 2)[1], "%2C")
	for _, want := range []string{"customfield_10020", "customfield_10104"} {
		if !containsString(fields, want) {
			t.Fatalf("issue fetch fields %v missing %s", fields, want)
		}
	}

	if _, err := client.GetIssue(context.Background(), "ABC-1"); err != nil {
		t.Fatalf("second GetIssue() error = %v", err)
	}
	if calls := rest.callsContaining("rest/api/3/field"); len(calls) != 1 {
		t.Fatalf("field metadata calls = %d, want the Sprint field cached after the first lookup", len(calls))
	}
}

func TestGetIssueWithoutSprintField(t *testing.T) {
	rest := &routedRESTConnector{routes: []restRoute{
		{match: "rest/api/3/field", body: `[{"id": "summary", "name": "Summary"}]`},
		{match: "rest/api/3/issue/ABC-1", body: `{"key": "ABC-1", "fields": {"summary": "x"}}`},
	}}
	client := &Client{rest: rest}

	detail, err := client.GetIssue(context.Background(), "ABC-1")
	if err != nil {
		t.Fatalf("GetIssue() error = %v", err)
	}
	if !detail.SprintKnown || detail.Sprint != (IssueSprint{}) {
		t.Fatalf("sprint = %#v known=%v, want known and empty", detail.Sprint, detail.SprintKnown)
	}
	if strings.Contains(rest.callsContaining("rest/api/3/issue/")[0], "customfield") {
		t.Fatalf("issue fetch should not request custom fields the site lacks: %v", rest.calls)
	}
}

func TestGetIssueFieldLookupFailureHidesSprint(t *testing.T) {
	rest := &routedRESTConnector{routes: []restRoute{
		{match: "rest/api/3/issue/ABC-1", body: `{"key": "ABC-1", "fields": {"summary": "x"}}`},
	}}
	client := &Client{rest: rest}

	detail, err := client.GetIssue(context.Background(), "ABC-1")
	if err != nil {
		t.Fatalf("GetIssue() error = %v, want the ticket to load without its sprint", err)
	}
	if detail.SprintKnown {
		t.Fatalf("sprint should be unknown when field metadata fails: %#v", detail.Sprint)
	}
}

func TestParseIssueSprint(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want IssueSprint
	}{
		{name: "null", raw: `null`, want: IssueSprint{}},
		{name: "empty", raw: `[]`, want: IssueSprint{}},
		{name: "malformed", raw: `"not a list"`, want: IssueSprint{}},
		{
			name: "active beats future and closed",
			raw:  `[{"id":1,"name":"Old","state":"closed"},{"id":3,"name":"Next","state":"future"},{"id":2,"name":"Now","state":"ACTIVE"}]`,
			want: IssueSprint{ID: 2, Name: "Now", State: "active"},
		},
		{
			name: "earliest future sprint",
			raw:  `[{"id":4,"name":"Later","state":"future","startDate":"2027-01-10T00:00:00Z"},{"id":3,"name":"Sooner","state":"future","startDate":"2026-12-20T00:00:00Z"}]`,
			want: IssueSprint{ID: 3, Name: "Sooner", State: "future"},
		},
		{
			name: "latest closed sprint",
			raw:  `[{"id":2,"name":"Second","state":"closed","completeDate":"2026-11-20T00:00:00Z"},{"id":1,"name":"First","state":"closed","completeDate":"2026-11-01T00:00:00Z"}]`,
			want: IssueSprint{ID: 2, Name: "Second", State: "closed"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseIssueSprint(json.RawMessage(tc.raw)); got != tc.want {
				t.Fatalf("parseIssueSprint() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestMoveIssuesToBacklogPostsIssueKeys(t *testing.T) {
	rest := &fakeRESTConnector{}
	client := &Client{rest: rest}

	if err := client.MoveIssuesToBacklog(context.Background(), []string{" abc-1 ", "ABC-1"}); err != nil {
		t.Fatalf("MoveIssuesToBacklog() error = %v", err)
	}
	if rest.method != http.MethodPost || rest.endpoint != "rest/agile/1.0/backlog/issue" {
		t.Fatalf("request = %s %s, want POST to the Jira Agile backlog endpoint", rest.method, rest.endpoint)
	}
	body, ok := rest.body.(map[string][]string)
	if !ok || !reflect.DeepEqual(body["issues"], []string{"ABC-1"}) {
		t.Fatalf("body = %#v", rest.body)
	}
	if err := client.MoveIssuesToBacklog(context.Background(), nil); err == nil {
		t.Fatal("MoveIssuesToBacklog() with no keys should fail")
	}
}
