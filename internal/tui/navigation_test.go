package tui

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jcharette/jira-tui/internal/config"
	"github.com/jcharette/jira-tui/internal/events"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/worker"
)

func issueKeysForTest(issues []jira.Issue) []string {
	keys := make([]string, 0, len(issues))
	for _, issue := range issues {
		keys = append(keys, issue.Key)
	}
	return keys
}

func expectNoEventsForTest(t *testing.T, received <-chan events.Event) {
	t.Helper()
	select {
	case event := <-received:
		t.Fatalf("published unexpected event: %#v", event)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSwitchingToFreshCachedViewDropsInFlightSearchFromPreviousView(t *testing.T) {
	now := time.Date(2026, 12, 10, 11, 21, 24, 0, time.UTC)
	stream := events.NewStream(events.WithNow(func() time.Time { return now }))
	defer func() { _ = stream.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received, err := stream.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	views := []config.IssueView{
		{Name: "Assigned in Current Sprint", JQL: "project = SERV AND assignee = currentUser() AND sprint in openSprints()"},
		{Name: "Epics", JQL: "project = SERV AND issuetype = Epic", IncludeChildren: true},
	}
	model := NewModel(
		&fakeIssueSearcher{},
		"",
		WithViews(views, "Assigned in Current Sprint"),
		WithEventStream(stream),
		WithNow(func() time.Time { return now }),
	)
	defer model.workers.Stop()
	mineJQL := model.jql
	mineIssues := []jira.Issue{{Key: "SERV-18729", Summary: "Mine"}}
	model.loading = false
	model.issues = mineIssues
	model.cacheActiveIssueView(mineJQL, mineIssues, now)

	model, _ = model.switchView(1)
	epicsRequest := model.activeRequestID
	epicsQuery := model.activeIssueSearchRequest()
	if !model.loading {
		t.Fatal("switching to the uncached Epics view should start a search")
	}

	model, _ = model.switchView(-1)
	if model.jql != mineJQL || model.loading || model.refreshing {
		t.Fatalf("jql = %q loading = %v refreshing = %v, want the fresh cached mine view", model.jql, model.loading, model.refreshing)
	}
	if model.activeRequestID == epicsRequest {
		t.Fatal("the Epics search is still the active request after switching to a fresh cached view")
	}

	updated, _ := model.Update(workerResultMsg{result: worker.Result{
		ID:   epicsRequest,
		Kind: worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{
			Query:    epicsQuery,
			Issues:   []jira.Issue{{Key: "SERV-18877"}, {Key: "SERV-5381"}, {Key: "OG-19933", ParentKey: "SERV-5381"}},
			SyncedAt: now.Add(4 * time.Second),
		},
	}})
	model = updated.(Model)

	if got := issueKeysForTest(model.issues); !reflect.DeepEqual(got, []string{"SERV-18729"}) {
		t.Fatalf("issues = %v, want the mine view's list", got)
	}
	record, ok := model.cachedActiveIssueView(mineJQL)
	if !ok {
		t.Fatal("mine view cache record missing")
	}
	if got := issueKeysForTest(record.Issues); !reflect.DeepEqual(got, []string{"SERV-18729"}) {
		t.Fatalf("cached mine issues = %v, want the mine view's list", got)
	}
	expectNoEventsForTest(t, received)
}

func TestSearchResultForAnotherQueryIsDropped(t *testing.T) {
	model := NewModel(&fakeIssueSearcher{}, "project = ABC")
	defer model.workers.Stop()
	model.loading = true
	model.activeRequestID = 7
	otherQuery := model.activeIssueSearchRequest()
	otherQuery.IncludeChildren = true

	updated, _ := model.Update(workerResultMsg{result: worker.Result{
		ID:   7,
		Kind: worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{
			Query:  otherQuery,
			Issues: []jira.Issue{{Key: "ABC-1"}},
		},
	}})
	model = updated.(Model)

	if len(model.issues) != 0 || model.loading {
		t.Fatalf("issues = %v loading = %v, want a result for another query dropped", issueKeysForTest(model.issues), model.loading)
	}
	if _, ok := model.cachedActiveIssueView(model.jql); ok {
		t.Fatal("a result for another query was cached under the active view")
	}
}
