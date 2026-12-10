package tui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/cache"
	"github.com/jcharette/jira-tui/internal/config"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/worker"
)

func backlogTestDate(month time.Month, day int) time.Time {
	return time.Date(2026, month, day, 12, 0, 0, 0, time.UTC)
}

var (
	backlogActiveSprint = jira.Sprint{ID: 9, Name: "Team Bifrost - Sprint 2026-09", State: "active", Goal: "communications api is capable multi-pod", StartDate: backlogTestDate(time.December, 8), EndDate: backlogTestDate(time.December, 22)}
	backlogLaterSprint  = jira.Sprint{ID: 11, Name: "Team Bifrost - Later", State: "future", StartDate: time.Date(2027, time.January, 19, 12, 0, 0, 0, time.UTC)}
	backlogNextSprint   = jira.Sprint{ID: 12, Name: "Team Bifrost - The Return", State: "future", StartDate: time.Date(2027, time.January, 5, 12, 0, 0, 0, time.UTC), EndDate: time.Date(2027, time.January, 19, 12, 0, 0, 0, time.UTC)}
	backlogUndatedA     = jira.Sprint{ID: 14, Name: "Alpha undated", State: "future"}
	backlogUndatedB     = jira.Sprint{ID: 13, Name: "Beta undated", State: "future"}
	backlogClosedSprint = jira.Sprint{ID: 8, Name: "Team Bifrost - Sprint 2026-08", State: "closed"}
)

func points(value float64) *float64 {
	return &value
}

func backlogSectionKeys(sections []backlogSection) []string {
	keys := make([]string, 0, len(sections))
	for _, section := range sections {
		keys = append(keys, section.key)
	}
	return keys
}

func TestBuildBacklogSectionsOrdersActiveFutureThenBacklog(t *testing.T) {
	issues := []jira.Issue{
		{Key: "A-1", Sprints: []jira.Sprint{backlogUndatedB}},
		{Key: "A-2"},
		{Key: "A-3", Sprints: []jira.Sprint{backlogLaterSprint}},
		{Key: "A-4", Sprints: []jira.Sprint{backlogClosedSprint}},
		{Key: "A-5", Sprints: []jira.Sprint{backlogUndatedA}},
		{Key: "A-6", Sprints: []jira.Sprint{backlogNextSprint}},
		{Key: "A-7", Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "A-8", Sprints: []jira.Sprint{backlogActiveSprint}},
	}

	sections := buildBacklogSections(issues, nil, nil)

	want := []string{"sprint:9", "sprint:12", "sprint:11", "sprint:14", "sprint:13", "backlog"}
	if got := backlogSectionKeys(sections); !reflect.DeepEqual(got, want) {
		t.Fatalf("sections = %v, want active, future by start date with undated last by name, then backlog %v", got, want)
	}
	if got := sections[0].issues; !reflect.DeepEqual(got, []int{6, 7}) {
		t.Fatalf("active issues = %v, want view order", got)
	}
	if got := sections[len(sections)-1].issues; !reflect.DeepEqual(got, []int{1, 3}) {
		t.Fatalf("backlog issues = %v, want no-sprint and closed-sprint-only tickets", got)
	}
}

func TestBuildBacklogSectionsPlacesMultiSprintTickets(t *testing.T) {
	issues := []jira.Issue{
		{Key: "A-1", Sprints: []jira.Sprint{backlogClosedSprint, backlogLaterSprint, backlogActiveSprint}},
		{Key: "A-2", Sprints: []jira.Sprint{backlogLaterSprint, backlogClosedSprint, backlogNextSprint}},
	}

	sections := buildBacklogSections(issues, nil, nil)

	if got := backlogSectionKeys(sections); !reflect.DeepEqual(got, []string{"sprint:9", "sprint:12", "backlog"}) {
		t.Fatalf("sections = %v", got)
	}
	if !reflect.DeepEqual(sections[0].issues, []int{0}) || !reflect.DeepEqual(sections[1].issues, []int{1}) {
		t.Fatalf("an active sprint wins, else the earliest future sprint: %#v", sections)
	}
	if len(sections[2].issues) != 0 {
		t.Fatalf("backlog = %v, want empty but present", sections[2].issues)
	}
}

func TestBacklogFiltersCombineOrWithinAndAcrossFilters(t *testing.T) {
	issues := map[string]jira.Issue{
		"ann-api":   {Assignee: "Ann", Labels: []string{"api"}},
		"ann-ui":    {Assignee: "Ann", Labels: []string{"ui"}},
		"bob-api":   {Assignee: "Bob", Labels: []string{"api", "infra"}},
		"cid-api":   {Assignee: "Cid", Labels: []string{"api"}},
		"none-ops":  {Assignee: "", Labels: []string{"ops"}},
		"ann-blank": {Assignee: "Ann"},
	}
	tests := []struct {
		name    string
		filters backlogFilters
		want    []string
	}{
		{name: "none", filters: backlogFilters{}, want: []string{"ann-api", "ann-blank", "ann-ui", "bob-api", "cid-api", "none-ops"}},
		{name: "assignees or", filters: backlogFilters{assignees: map[string]bool{"Ann": true, "Bob": true}}, want: []string{"ann-api", "ann-blank", "ann-ui", "bob-api"}},
		{name: "unassigned", filters: backlogFilters{assignees: map[string]bool{backlogUnassignedLabel: true}}, want: []string{"none-ops"}},
		{name: "labels or", filters: backlogFilters{labels: map[string]bool{"ui": true, "infra": true}}, want: []string{"ann-ui", "bob-api"}},
		{name: "and across", filters: backlogFilters{assignees: map[string]bool{"Ann": true, "Cid": true}, labels: map[string]bool{"api": true}}, want: []string{"ann-api", "cid-api"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got []string
			for _, name := range []string{"ann-api", "ann-blank", "ann-ui", "bob-api", "cid-api", "none-ops"} {
				if test.filters.matches(issues[name]) {
					got = append(got, name)
				}
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("matches = %v, want %v", got, test.want)
			}
		})
	}
}

func newBacklogTestModel(t *testing.T) Model {
	t.Helper()
	model := NewModel(&fakeIssueSearcher{}, "filter = 12345", WithDisplay(config.Display{SymbolMode: "symbols"}))
	t.Cleanup(model.workers.Stop)
	model.loading = false
	model.width = 140
	model.height = 40
	model.issueLayout = issueLayoutBacklog
	model.issues = []jira.Issue{
		{Key: "SERV-18731", Summary: "cpx: trace run command", Status: "In Progress", Priority: "Medium", IssueType: "Story", Assignee: "Jon K.", ParentSummary: "BB advisor critical path", Labels: []string{"cpx"}, StoryPoints: points(3), Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "SERV-18033", Summary: "cpx: integrations plan tab changed layout", Status: "Closed", StatusDone: true, Priority: "Medium", IssueType: "Story", Assignee: "Jon K.", ParentSummary: "CPX support", Labels: []string{"cpx", "support"}, StoryPoints: points(2), Sprints: []jira.Sprint{backlogClosedSprint, backlogActiveSprint}},
		{Key: "SERV-18740", Summary: "Rates journey copy review", Status: "New", Priority: "Low", IssueType: "Story", Assignee: "Rae S.", Labels: []string{"copy"}, Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "SERV-18800", Summary: "Plan the return", Status: "New", Priority: "Medium", IssueType: "Task", Assignee: "Rae S.", Sprints: []jira.Sprint{backlogNextSprint}},
		{Key: "SERV-18725", Summary: "Investigate Aggregate IDs with Mixed Event Types", Status: "In Progress", Priority: "Medium", IssueType: "Task", Assignee: "Jon K."},
		{Key: "SERV-18733", Summary: "cpx: observed vs mapped routes per critical flow", Status: "New", Priority: "Medium", IssueType: "Story", Assignee: "", ParentSummary: "BB advisor critical path", Labels: []string{"cpx"}},
	}
	return model
}

func pressBacklogKey(t *testing.T, model Model, text string) Model {
	t.Helper()
	var key tea.Key
	switch text {
	case "esc":
		key = tea.Key{Code: tea.KeyEscape}
	case "space":
		key = tea.Key{Code: tea.KeySpace, Text: " "}
	default:
		key = tea.Key{Text: text, Code: []rune(text)[0]}
	}
	updated, _ := model.Update(tea.KeyPressMsg(key))
	return updated.(Model)
}

func TestBacklogLayoutGoldenSnapshot(t *testing.T) {
	model := newBacklogTestModel(t)
	model.backlogFilters = backlogFilters{assignees: map[string]bool{"Jon K.": true}}

	assertGoldenSnapshot(t, "backlog_filtered.golden", model.renderIssueWorkspace(model.browserLayout(model.width)))
}

func TestBacklogLayoutNavigatesAcrossSections(t *testing.T) {
	model := newBacklogTestModel(t)

	visible := model.currentVisibleIssueIndexes(model.browserLayout(model.width))
	if !reflect.DeepEqual(visible, []int{0, 1, 2, 3, 4, 5}) {
		t.Fatalf("visible = %v, want sprint order", visible)
	}
	model.selected = 2
	model = pressBacklogKey(t, model, "j")
	if model.selected != 3 {
		t.Fatalf("selected = %d, want the next section's first issue", model.selected)
	}
}

func TestBacklogFilterPickerTogglesValuesAndClears(t *testing.T) {
	model := newBacklogTestModel(t)

	model = pressBacklogKey(t, model, "@")
	if !model.backlogPicker.open || model.backlogPicker.kind != backlogFilterAssignee {
		t.Fatalf("picker = %#v", model.backlogPicker)
	}
	if got := model.backlogFilterOptions(backlogFilterAssignee); !reflect.DeepEqual(got, []string{"Jon K.", "Rae S.", backlogUnassignedLabel}) {
		t.Fatalf("assignee options = %v", got)
	}
	model = pressBacklogKey(t, model, "j")
	model = pressBacklogKey(t, model, "space")
	if !reflect.DeepEqual(model.backlogFilters.assignees, map[string]bool{"Rae S.": true}) {
		t.Fatalf("assignees = %v", model.backlogFilters.assignees)
	}
	if model.selected != 2 {
		t.Fatalf("selected = %d, want the first visible issue after filtering", model.selected)
	}
	if activeKeyContext(model) != keyContextBacklogFilter {
		t.Fatalf("context = %v", activeKeyContext(model))
	}

	model = pressBacklogKey(t, model, "#")
	if got := model.backlogFilterOptions(backlogFilterLabel); !reflect.DeepEqual(got, []string{"copy", "cpx", "support"}) {
		t.Fatalf("label options = %v", got)
	}
	model = pressBacklogKey(t, model, "j")
	model = pressBacklogKey(t, model, "space")
	sections := model.backlogSections()
	if len(sections[0].visible) != 0 || len(sections[1].visible) != 0 {
		t.Fatalf("Rae with cpx should match nothing: %#v", sections)
	}
	rendered := normalizeRenderedSnapshotForTest(model.renderIssueWorkspace(model.browserLayout(model.width)))
	for _, want := range []string{"0 of 3 visible", "Nothing matches the filter.", "[x] cpx", "@ Assignee Rae S."} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered backlog missing %q:\n%s", want, rendered)
		}
	}

	model = pressBacklogKey(t, model, "esc")
	if model.backlogPicker.open {
		t.Fatal("esc should close the picker")
	}
	model = pressBacklogKey(t, model, "F")
	if model.backlogFilters.active() {
		t.Fatalf("F should clear filters: %#v", model.backlogFilters)
	}
}

func TestBacklogSectionCollapseKeepsHeaderSelectable(t *testing.T) {
	model := newBacklogTestModel(t)
	model.selected = 2

	model = pressBacklogKey(t, model, "Z")
	if !model.backlogSectionCollapsed("sprint:9") || model.selected != 0 {
		t.Fatalf("collapsed=%v selected=%d, want the active sprint collapsed onto its header", model.backlogCollapsed, model.selected)
	}
	lines := model.currentIssueRenderLines(model.browserLayout(model.width))
	if lines[0].issueIndex != 0 || !strings.Contains(lines[0].text, "Sprint 2026-09") {
		t.Fatalf("collapsed header = %#v", lines[0])
	}
	if visible := model.currentVisibleIssueIndexes(model.browserLayout(model.width)); !reflect.DeepEqual(visible, []int{0, 3, 4, 5}) {
		t.Fatalf("visible = %v, want hidden sprint rows skipped", visible)
	}
	model = pressBacklogKey(t, model, "Z")
	if model.backlogSectionCollapsed("sprint:9") {
		t.Fatal("Z on the collapsed header should expand the section")
	}
}

func TestBacklogKeysNeedBacklogLayout(t *testing.T) {
	model := newBacklogTestModel(t)
	model.issueLayout = issueLayoutTable

	model = pressBacklogKey(t, model, "@")
	if model.backlogPicker.open || !strings.Contains(model.detailNotice, "Backlog layout") {
		t.Fatalf("picker=%v notice=%q", model.backlogPicker.open, model.detailNotice)
	}
}

func TestBacklogLayoutNotesTheIssueCeiling(t *testing.T) {
	model := newBacklogTestModel(t)
	model.issuesCappedAt = backlogMaxIssues

	rendered := normalizeRenderedSnapshotForTest(model.renderIssueWorkspace(model.browserLayout(model.width)))
	header := strings.Split(rendered, "\n")[2]
	if !strings.Contains(header, "6 issues  showing first 500") {
		t.Fatalf("header %q should say the view stopped at 500 issues", header)
	}
	if got := model.backlogSectionCount(model.backlogSections()[0]); got != "3 issues (showing first 500)" {
		t.Fatalf("section count = %q", got)
	}

	model.issuesCappedAt = 0
	if got := model.backlogSectionCount(model.backlogSections()[0]); got != "3 issues" {
		t.Fatalf("uncapped section count = %q", got)
	}
}

func TestSwitchingToBacklogReloadsAViewCappedAtTheListLimit(t *testing.T) {
	model := newBacklogTestModel(t)
	model.issueLayout = issueLayoutPlanning
	if model.activeIssueSearchLimit() != maxIssues {
		t.Fatalf("planning limit = %d, want the list cap", model.activeIssueSearchLimit())
	}
	model.issuesCappedAt = maxIssues
	before := model.activeRequestID

	model = pressBacklogKey(t, model, "L")
	if model.issueLayout != issueLayoutBacklog || model.activeIssueSearchLimit() != backlogMaxIssues {
		t.Fatalf("layout = %v limit = %d", model.issueLayout, model.activeIssueSearchLimit())
	}
	if model.activeRequestID == before || !model.refreshing {
		t.Fatalf("activeRequestID = %d (was %d) refreshing = %v, want a reload", model.activeRequestID, before, model.refreshing)
	}
	if model.activeIssueViewCacheKey(model.jql) == activeIssueViewCacheKey(model.jql, false) {
		t.Fatal("the 500-issue load must not share the 50-issue cache entry")
	}
}

func TestSwitchingToBacklogAfterRestartReloadsTheDiskCachedListView(t *testing.T) {
	const namespace = "https://example.atlassian.net"
	now := time.Now()
	store := newFakeActiveViewStore()
	store.record = cache.ActiveViewRecord{
		Namespace: namespace,
		CacheKey:  activeIssueViewCacheKey("project = ABC", false),
		Issues:    []jira.Issue{{Key: "ABC-1"}},
		SyncedAt:  now,
		FreshTill: now.Add(time.Minute),
		CappedAt:  maxIssues,
	}
	model := NewModel(&fakeIssueSearcher{}, "project = ABC", WithActiveViewStore(store, namespace))
	t.Cleanup(model.workers.Stop)
	if len(model.issues) != 1 || model.refreshing {
		t.Fatalf("issues = %d refreshing = %v, want the fresh disk record hydrated", len(model.issues), model.refreshing)
	}
	before := model.activeRequestID

	model = pressBacklogKey(t, model, "L")
	model = pressBacklogKey(t, model, "L")
	if model.issueLayout != issueLayoutBacklog {
		t.Fatalf("layout = %v", model.issueLayout)
	}
	if model.activeRequestID == before {
		t.Fatal("entering Backlog must load the 500-issue view, not reuse the 50-issue record")
	}
}

func TestSwitchingToBacklogRestoresTheCeilingNoteFromDisk(t *testing.T) {
	const namespace = "https://example.atlassian.net"
	now := time.Now()
	store := newFakeActiveViewStore()
	store.record = cache.ActiveViewRecord{
		Namespace: namespace,
		CacheKey:  activeIssueViewCacheKey("project = ABC", false) + "\x00limit=500",
		Issues:    []jira.Issue{{Key: "ABC-1"}, {Key: "ABC-2"}},
		SyncedAt:  now,
		FreshTill: now.Add(time.Minute),
		CappedAt:  backlogMaxIssues,
	}
	model := NewModel(&fakeIssueSearcher{}, "project = ABC", WithActiveViewStore(store, namespace))
	t.Cleanup(model.workers.Stop)
	model.loading = false
	model.issueLayout = issueLayoutPlanning

	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Text: "L", Code: 'L'}))
	model = updated.(Model)
	if cmd != nil {
		t.Fatal("L returned a command, want the fresh Backlog record reused without a search")
	}
	if len(model.issues) != 2 || model.backlogCapNote() != "showing first 500" {
		t.Fatalf("issues = %d note = %q", len(model.issues), model.backlogCapNote())
	}
}

func TestBacklogSubtaskWithoutSprintFollowsItsParent(t *testing.T) {
	issues := []jira.Issue{
		{Key: "SERV-1", Summary: "Story", Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "SERV-9", Summary: "Unplanned"},
		{Key: "SERV-2", Summary: "Closed subtask", IsSubtask: true, ParentKey: "SERV-1"},
		{Key: "SERV-3", Summary: "Orphan subtask", IsSubtask: true, ParentKey: "SERV-404"},
	}

	sections := buildBacklogSections(issues, nil, nil)
	if len(sections) != 2 {
		t.Fatalf("sections = %v", backlogSectionKeys(sections))
	}
	if !reflect.DeepEqual(sections[0].issues, []int{0, 2}) {
		t.Fatalf("active sprint issues = %v, want the story and its subtask", sections[0].issues)
	}
	if !reflect.DeepEqual(sections[1].issues, []int{1, 3}) {
		t.Fatalf("backlog issues = %v, want only issues without a sprint or a loaded parent", sections[1].issues)
	}
}

func TestBacklogFilterPickerQuitsOnCtrlC(t *testing.T) {
	model := newBacklogTestModel(t)
	model = pressBacklogKey(t, model, "@")

	_, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if cmd == nil {
		t.Fatal("ctrl+c in the picker should quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("ctrl+c in the picker should return tea.Quit")
	}
}

func TestBacklogActiveFilterHidesDoneCategoryStatuses(t *testing.T) {
	model := newBacklogTestModel(t)
	model.issues[0].Status = "Deployed"
	model.issues[0].StatusDone = true
	model.statusFilter = issueStatusFilterActive

	if got := model.backlogSectionCount(model.backlogSections()[0]); got != "1 of 3 visible" {
		t.Fatalf("active sprint count = %q, want Deployed and Closed hidden", got)
	}
}

func TestBacklogLayoutLeavesEpicsOut(t *testing.T) {
	model := newBacklogTestModel(t)
	model.issues = append(model.issues, jira.Issue{
		Key: "SERV-17000", Summary: "BB advisor critical path", Status: "Done", StatusDone: true,
		IssueType: "Epic", HierarchyLevel: 1, Assignee: "Epic Owner", Labels: []string{"roadmap"}, StoryPoints: points(40),
	})
	epic := len(model.issues) - 1

	sections := model.backlogSections()
	for _, section := range sections {
		if containsIndex(section.issues, epic) {
			t.Fatalf("epic listed in section %q", section.key)
		}
	}
	backlog := sections[len(sections)-1]
	if got := model.backlogSectionCount(backlog); got != "2 issues" {
		t.Fatalf("backlog count = %q, want the two non-epic backlog issues", got)
	}
	if _, ok := model.backlogSectionPoints(backlog); ok {
		t.Fatal("the epic's 40 points must not count toward the Backlog section")
	}
	for _, kind := range []backlogFilterKind{backlogFilterAssignee, backlogFilterLabel} {
		for _, option := range model.backlogFilterOptions(kind) {
			if option == "Epic Owner" || option == "roadmap" {
				t.Fatalf("filter options offer the epic's %q", option)
			}
		}
	}
	rendered := model.renderIssueWorkspace(model.browserLayout(model.width))
	if strings.Contains(rendered, "SERV-17000") {
		t.Fatal("rendered Backlog layout lists the epic")
	}
}

func backlogIssueByKey(t *testing.T, issues []jira.Issue, key string) jira.Issue {
	t.Helper()
	for _, issue := range issues {
		if issue.Key == key {
			return issue
		}
	}
	t.Fatalf("issue %s not found", key)
	return jira.Issue{}
}

func TestStatusTransitionUpdatesTheDoneFlagUsedByTheActiveFilter(t *testing.T) {
	model := newBacklogTestModel(t)
	model.statusFilter = issueStatusFilterActive
	model.cacheActiveIssueView(model.jql, model.issues, time.Now())
	if model.backlogIssueVisible(backlogIssueByKey(t, model.issues, "SERV-18033")) {
		t.Fatal("closed SERV-18033 should start hidden under the Active filter")
	}

	model.updateIssueStatus("SERV-18033", "In Progress")
	model.updateIssueStatus("SERV-18740", "Done")

	reopened := backlogIssueByKey(t, model.issues, "SERV-18033")
	if reopened.StatusDone || !model.backlogIssueVisible(reopened) {
		t.Fatalf("reopened issue should be active and visible: %#v", reopened)
	}
	finished := backlogIssueByKey(t, model.issues, "SERV-18740")
	if !finished.StatusDone || model.backlogIssueVisible(finished) {
		t.Fatalf("issue moved to Done should be hidden under the Active filter: %#v", finished)
	}
	record, ok := model.cachedActiveIssueView(model.jql)
	if !ok {
		t.Fatal("expected the cached Backlog view")
	}
	if backlogIssueByKey(t, record.Issues, "SERV-18033").StatusDone || !backlogIssueByKey(t, record.Issues, "SERV-18740").StatusDone {
		t.Fatalf("cached view kept the old done flags: %#v", record.Issues)
	}
}

func TestLabelEditReachesTheCachedBacklogViewFromAnotherLayout(t *testing.T) {
	model := newBacklogTestModel(t)
	now := time.Now()
	model.cacheActiveIssueView(model.jql, model.issues, now)
	model.issueLayout = issueLayoutTable
	model.cacheActiveIssueView(model.jql, model.issues, now)

	model.updateIssueLabels("SERV-18740", []string{"rates"})

	tableRecord, ok := model.cachedActiveIssueView(model.jql)
	if !ok || !reflect.DeepEqual(backlogIssueByKey(t, tableRecord.Issues, "SERV-18740").Labels, []string{"rates"}) {
		t.Fatalf("table view labels not patched: ok=%v %#v", ok, tableRecord.Issues)
	}
	model = pressBacklogKey(t, model, "L")
	model = pressBacklogKey(t, model, "L")
	model = pressBacklogKey(t, model, "L")
	model = pressBacklogKey(t, model, "L")
	if model.issueLayout != issueLayoutBacklog {
		t.Fatalf("layout = %v", model.issueLayout)
	}
	if got := backlogIssueByKey(t, model.issues, "SERV-18740").Labels; !reflect.DeepEqual(got, []string{"rates"}) {
		t.Fatalf("Backlog reused stale labels %v", got)
	}
}

func TestListSearchInFlightDoesNotReplaceTheBacklogView(t *testing.T) {
	model := newBacklogTestModel(t)
	backlogIssues := append([]jira.Issue(nil), model.issues...)
	model.cacheActiveIssueView(model.jql, backlogIssues, time.Now())
	model.issueLayout = issueLayoutPlanning
	model, _ = model.startRefresh()
	listRequest := model.activeRequestID

	model = pressBacklogKey(t, model, "L")
	if model.issueLayout != issueLayoutBacklog || len(model.issues) != len(backlogIssues) {
		t.Fatalf("layout = %v issues = %d, want the cached Backlog view", model.issueLayout, len(model.issues))
	}
	updated, _ := model.Update(workerResultMsg{result: worker.Result{
		ID:   listRequest,
		Kind: worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{
			Query:    model.activeIssueSearchRequest(),
			Issues:   []jira.Issue{{Key: "SERV-1", Summary: "From the 50-issue search"}},
			SyncedAt: time.Now(),
			CappedAt: maxIssues,
		},
	}})
	model = updated.(Model)

	if len(model.issues) != len(backlogIssues) || model.issuesCappedAt == maxIssues {
		t.Fatalf("50-issue result replaced the Backlog view: issues=%d cappedAt=%d", len(model.issues), model.issuesCappedAt)
	}
	record, ok := model.cachedActiveIssueView(model.jql)
	if !ok || len(record.Issues) != len(backlogIssues) {
		t.Fatalf("50-issue result overwrote the Backlog cache entry: ok=%v issues=%d", ok, len(record.Issues))
	}
}

func TestBacklogSearchInFlightIsReissuedWhenLeavingBacklog(t *testing.T) {
	model := newBacklogTestModel(t)
	model, _ = model.startRefresh()
	backlogRequest := model.activeRequestID

	model = pressBacklogKey(t, model, "L")
	if model.issueLayout != issueLayoutTable {
		t.Fatalf("layout = %v", model.issueLayout)
	}
	if model.activeRequestID == backlogRequest || !model.refreshing {
		t.Fatalf("activeRequestID = %d (was %d) refreshing = %v, want a list-limit search", model.activeRequestID, backlogRequest, model.refreshing)
	}
	updated, _ := model.Update(workerResultMsg{result: worker.Result{
		ID:   backlogRequest,
		Kind: worker.KindSearchIssues,
		SearchIssues: &worker.SearchIssuesResult{
			Query:    model.activeIssueSearchRequest(),
			Issues:   []jira.Issue{{Key: "SERV-1"}},
			SyncedAt: time.Now(),
			CappedAt: backlogMaxIssues,
		},
	}})
	model = updated.(Model)
	if len(model.issues) == 1 || model.issuesCappedAt == backlogMaxIssues {
		t.Fatalf("500-issue result landed in Table: issues=%d cappedAt=%d", len(model.issues), model.issuesCappedAt)
	}
}

func TestBacklogSectionKeepsSearchRankOrderAcrossSharedEpics(t *testing.T) {
	model := newBacklogTestModel(t)
	// Rank order as Jira's backlog page shows it: the epic first, then
	// stories of two epics interleaved.
	model.replaceIssues([]jira.Issue{
		{Key: "SERV-1", IssueType: "Epic", HierarchyLevel: 1},
		{Key: "SERV-101", ParentKey: "SERV-1", Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "SERV-102", Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "SERV-103", Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "SERV-104", ParentKey: "SERV-1", Sprints: []jira.Sprint{backlogActiveSprint}},
		{Key: "SERV-105"},
		{Key: "SERV-106", ParentKey: "SERV-1"},
	})

	sections := model.backlogSections()
	keys := func(section backlogSection) []string {
		var got []string
		for _, index := range section.issues {
			got = append(got, model.issues[index].Key)
		}
		return got
	}
	if got, want := keys(sections[0]), []string{"SERV-101", "SERV-102", "SERV-103", "SERV-104"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("active sprint = %v, want search rank order %v", got, want)
	}
	if got, want := keys(sections[len(sections)-1]), []string{"SERV-105", "SERV-106"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("backlog = %v, want search rank order %v", got, want)
	}
}
