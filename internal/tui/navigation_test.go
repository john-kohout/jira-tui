package tui

import (
	"context"
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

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

func cachedIssueKeysForTest(t *testing.T, model Model, viewKey string) []string {
	t.Helper()
	item := model.activeViewCache.Get(viewKey)
	if item == nil {
		t.Fatalf("no cache record for %q", viewKey)
	}
	return issueKeysForTest(item.Value().Issues)
}

func expectNoEventsForTest(t *testing.T, received <-chan events.Event) {
	t.Helper()
	select {
	case event := <-received:
		t.Fatalf("published unexpected event: %#v", event)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSwitchingToFreshCachedViewKeepsInFlightSearchWithItsOwnView(t *testing.T) {
	const namespace = "https://example.atlassian.net"
	now := time.Date(2026, 12, 10, 11, 21, 24, 0, time.UTC)
	stream := events.NewStream(events.WithNow(func() time.Time { return now }))
	defer func() { _ = stream.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received, err := stream.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	store := newFakeActiveViewStore()
	views := []config.IssueView{
		{Name: "Assigned in Current Sprint", JQL: "project = SERV AND assignee = currentUser() AND sprint in openSprints()"},
		{Name: "Epics", JQL: "project = SERV AND issuetype = Epic", IncludeChildren: true},
	}
	model := NewModel(
		&fakeIssueSearcher{},
		"",
		WithViews(views, "Assigned in Current Sprint"),
		WithActiveViewStore(store, namespace),
		WithEventStream(stream),
		WithNow(func() time.Time { return now }),
	)
	defer model.workers.Stop()
	mineKey := model.activeIssueViewCacheKey(model.jql)
	mineIssues := []jira.Issue{{Key: "SERV-18729", Summary: "Mine"}}
	model.loading = false
	model.issues = mineIssues
	model.cacheActiveIssueView(model.jql, mineIssues, now)

	model, _ = model.switchView(1)
	epicsKey := model.activeIssueViewCacheKey(model.jql)
	epicsRequest := model.nextRequestID
	if !model.loading || model.issueSearches[epicsRequest] != epicsKey {
		t.Fatalf("loading = %v owner = %q, want an Epics search in flight", model.loading, model.issueSearches[epicsRequest])
	}

	model, _ = model.switchView(-1)
	if model.activeIssueViewCacheKey(model.jql) != mineKey || model.loading || model.refreshing {
		t.Fatalf("loading = %v refreshing = %v, want the fresh cached mine view", model.loading, model.refreshing)
	}

	epicsIssues := []jira.Issue{{Key: "SERV-18877"}, {Key: "SERV-5381"}, {Key: "OG-19933", ParentKey: "SERV-5381"}}
	updated, _ := model.Update(workerResultMsg{result: worker.Result{
		ID:   epicsRequest,
		Kind: worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{
			Issues:   epicsIssues,
			SyncedAt: now.Add(4 * time.Second),
		},
	}})
	model = updated.(Model)

	if got := issueKeysForTest(model.issues); !reflect.DeepEqual(got, []string{"SERV-18729"}) {
		t.Fatalf("issues = %v, want the mine view's list", got)
	}
	if got := cachedIssueKeysForTest(t, model, mineKey); !reflect.DeepEqual(got, []string{"SERV-18729"}) {
		t.Fatalf("cached mine issues = %v, want the mine view's list", got)
	}
	if got := cachedIssueKeysForTest(t, model, epicsKey); !reflect.DeepEqual(got, issueKeysForTest(epicsIssues)) {
		t.Fatalf("cached Epics issues = %v, want the late Epics result", got)
	}
	if store.put.CacheKey != epicsKey || !reflect.DeepEqual(issueKeysForTest(store.put.Issues), issueKeysForTest(epicsIssues)) {
		t.Fatalf("persisted %q with %v, want the Epics result under the Epics key", store.put.CacheKey, issueKeysForTest(store.put.Issues))
	}
	expectNoEventsForTest(t, received)

	searches := len(model.issueSearches)
	model, _ = model.switchView(1)
	if got := issueKeysForTest(model.issues); !reflect.DeepEqual(got, issueKeysForTest(epicsIssues)) {
		t.Fatalf("issues after switching back = %v, want the stored Epics result", got)
	}
	if len(model.issueSearches) != searches || model.loading || model.refreshing {
		t.Fatalf("searches = %d (was %d) loading = %v refreshing = %v, want the Epics list shown without a new search", len(model.issueSearches), searches, model.loading, model.refreshing)
	}
}

func TestSearchErrorForAnotherViewDoesNotReachTheActiveView(t *testing.T) {
	now := time.Date(2026, 12, 10, 11, 21, 24, 0, time.UTC)
	views := []config.IssueView{
		{Name: "Mine", JQL: "project = SERV AND assignee = currentUser()"},
		{Name: "Epics", JQL: "project = SERV AND issuetype = Epic", IncludeChildren: true},
	}
	model := NewModel(&fakeIssueSearcher{}, "", WithViews(views, "Mine"), WithNow(func() time.Time { return now }))
	defer model.workers.Stop()
	model.loading = false
	model.issues = []jira.Issue{{Key: "SERV-1"}}
	model.cacheActiveIssueView(model.jql, model.issues, now)
	model, _ = model.switchView(1)
	epicsRequest := model.nextRequestID
	model, _ = model.switchView(-1)

	updated, _ := model.Update(workerResultMsg{result: worker.Result{
		ID:   epicsRequest,
		Kind: worker.KindSearchIssues,
		Err:  worker.ErrQueueFull,
	}})
	model = updated.(Model)

	if model.err != nil || model.viewStale {
		t.Fatalf("err = %v viewStale = %v, want the Epics error kept off the Mine view", model.err, model.viewStale)
	}
}

func TestTogglingChildrenOnActiveViewWithSearchInFlightSearchesTheNewView(t *testing.T) {
	now := time.Date(2026, 12, 10, 11, 21, 24, 0, time.UTC)
	views := []config.IssueView{
		{Name: "Mine", JQL: "project = SERV AND assignee = currentUser()"},
		{Name: "Epics", JQL: "project = SERV AND issuetype = Epic", IncludeChildren: true},
	}
	model := NewModel(
		&fakeIssueSearcher{},
		"",
		WithViews(views, "Epics"),
		WithSavedViewsWriter(func([]config.IssueView, string) error { return nil }),
		WithNow(func() time.Time { return now }),
	)
	defer model.workers.Stop()
	model, _ = model.startRefresh()
	oldRequest := model.nextRequestID
	if !model.loading {
		t.Fatal("want an Epics search in flight")
	}

	model.startQueryModal()
	model.queryMode = queryModeViews
	model.queryViewSelected = model.view
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Text: "i", Code: 'i'}))
	model = updated.(Model)
	if model.views[1].IncludeChildren {
		t.Fatal("include_children was not toggled on the active view")
	}
	newRequest := model.nextRequestID
	if cmd == nil || newRequest == oldRequest || model.issueSearches[newRequest] != model.activeIssueViewCacheKey(model.jql) {
		t.Fatalf("cmd = %v request = %d, want a new search owned by the toggled view", cmd != nil, newRequest)
	}

	updated, _ = model.Update(workerResultMsg{result: worker.Result{
		ID:           oldRequest,
		Kind:         worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{Issues: []jira.Issue{{Key: "SERV-1"}, {Key: "OG-2", ParentKey: "SERV-1"}}, SyncedAt: now},
	}})
	model = updated.(Model)
	if len(model.issues) != 0 || !model.loading {
		t.Fatalf("issues = %v loading = %v, want the old-key result kept off screen", issueKeysForTest(model.issues), model.loading)
	}

	updated, _ = model.Update(workerResultMsg{result: worker.Result{
		ID:           newRequest,
		Kind:         worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{Issues: []jira.Issue{{Key: "SERV-1"}}, SyncedAt: now},
	}})
	model = updated.(Model)
	if model.loading || model.refreshing || !reflect.DeepEqual(issueKeysForTest(model.issues), []string{"SERV-1"}) {
		t.Fatalf("loading = %v refreshing = %v issues = %v, want the toggled view's result shown", model.loading, model.refreshing, issueKeysForTest(model.issues))
	}
}
