package config

import (
	"reflect"
	"testing"
)

const legacyCurrentSprintJQL = "project = ABC AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC"

func TestBuiltInViewsWithNeitherBoardNorTeamKeepProjectScope(t *testing.T) {
	views := BuiltInViews(ViewScope{Project: "ABC"})

	sprint, ok := findView(views, "Current Sprint")
	if !ok || sprint.JQL != legacyCurrentSprintJQL {
		t.Fatalf("Current Sprint = %#v, want %q", sprint, legacyCurrentSprintJQL)
	}
	if hasView(views, MyTeamViewName) {
		t.Fatalf("My Team needs a team, got %#v", views)
	}
	if !reflect.DeepEqual(views, DefaultViews("ABC")) {
		t.Fatalf("project-only scope must keep the views earlier releases wrote")
	}
}

func TestBuiltInViewsWithTeamFilterSprintAndAddMyTeam(t *testing.T) {
	views := BuiltInViews(ViewScope{Project: "ABC", TeamFieldID: "customfield_10001", TeamID: "team-uuid"})

	sprint, _ := findView(views, "Current Sprint")
	want := `project = ABC AND cf[10001] = "team-uuid" AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC`
	if sprint.JQL != want {
		t.Fatalf("Current Sprint JQL = %q, want %q", sprint.JQL, want)
	}
	myTeam, ok := findView(views, MyTeamViewName)
	if !ok {
		t.Fatalf("missing My Team in %#v", views)
	}
	if want := `project = ABC AND cf[10001] = "team-uuid" AND resolution = Unresolved ORDER BY updated DESC`; myTeam.JQL != want {
		t.Fatalf("My Team JQL = %q, want %q", myTeam.JQL, want)
	}
	if views[4].Name != MyTeamViewName {
		t.Fatalf("My Team should follow Current Sprint, got %#v", views)
	}
	assigned, _ := findView(views, "Assigned")
	if assigned.JQL != DefaultViews("ABC")[0].JQL {
		t.Fatalf("a team must not change other views, Assigned = %q", assigned.JQL)
	}
}

func TestBuiltInViewsWithBoardUseBoardFilter(t *testing.T) {
	views := BuiltInViews(ViewScope{Project: "ABC", BoardFilterID: 4242, TeamFieldID: "customfield_10001", TeamID: "17"})

	sprint, _ := findView(views, "Current Sprint")
	want := "filter = 4242 AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC"
	if sprint.JQL != want {
		t.Fatalf("Current Sprint JQL = %q, want %q", sprint.JQL, want)
	}
	myTeam, _ := findView(views, MyTeamViewName)
	if want := "project = ABC AND cf[10001] = 17 AND resolution = Unresolved ORDER BY updated DESC"; myTeam.JQL != want {
		t.Fatalf("My Team JQL = %q, want %q", myTeam.JQL, want)
	}

	boardOnly := BuiltInViews(ViewScope{Project: "ABC", BoardFilterID: 4242})
	sprint, _ = findView(boardOnly, "Current Sprint")
	if sprint.JQL != want {
		t.Fatalf("board-only Current Sprint JQL = %q, want %q", sprint.JQL, want)
	}
	if hasView(boardOnly, MyTeamViewName) {
		t.Fatalf("My Team needs a team, got %#v", boardOnly)
	}
}

func TestEnsureViewsScopesGeneratedViewsByTeam(t *testing.T) {
	cfg := Config{DefaultProject: "ABC", DefaultTeamFieldID: "customfield_10001", DefaultTeamID: "17"}
	ensureViews(&cfg)

	if !hasView(cfg.Views, MyTeamViewName) {
		t.Fatalf("generated views = %#v, want My Team", cfg.Views)
	}
}

func TestPlanBuiltInViewUpdateReplacesOnlyUneditedBuiltIns(t *testing.T) {
	legacy := DefaultViews("ABC")
	views := append([]IssueView(nil), legacy...)
	views[0].JQL += " " // Assigned: edited by one character.
	views = append(views, IssueView{Name: "Mine", JQL: "assignee = currentUser()"})
	before := append([]IssueView(nil), views...)
	scope := ViewScope{Project: "ABC", BoardFilterID: 4242, TeamFieldID: "customfield_10001", TeamID: "17"}

	update := PlanBuiltInViewUpdate(views, scope)

	if !reflect.DeepEqual(views, before) {
		t.Fatal("planning an update must not modify the saved views")
	}
	if !reflect.DeepEqual(update.Replaced, []string{"Current Sprint"}) {
		t.Fatalf("Replaced = %#v, want only Current Sprint", update.Replaced)
	}
	if !reflect.DeepEqual(update.Added, []string{MyTeamViewName}) {
		t.Fatalf("Added = %#v, want My Team", update.Added)
	}
	sprint, _ := findView(update.Views, "Current Sprint")
	if sprint.JQL != "filter = 4242 AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC" {
		t.Fatalf("updated Current Sprint = %q", sprint.JQL)
	}
	if update.Views[0] != views[0] {
		t.Fatalf("edited Assigned view changed to %#v", update.Views[0])
	}
	if update.Views[4].Name != MyTeamViewName {
		t.Fatalf("My Team should be inserted after Current Sprint, got %#v", update.Views)
	}
	if last := update.Views[len(update.Views)-1]; last.Name != "Mine" {
		t.Fatalf("custom view moved or changed: %#v", update.Views)
	}
}

func TestPlanBuiltInViewUpdateLeavesRenamedOrEditedSprintAlone(t *testing.T) {
	scope := ViewScope{Project: "ABC", TeamFieldID: "customfield_10001", TeamID: "17"}
	for _, view := range []IssueView{
		{Name: "Sprint", JQL: legacyCurrentSprintJQL},
		{Name: "Current Sprint", JQL: legacyCurrentSprintJQL + " "},
		{Name: "current sprint", JQL: legacyCurrentSprintJQL},
		{Name: "Current Sprint", JQL: legacyCurrentSprintJQL, IncludeChildren: true},
	} {
		update := PlanBuiltInViewUpdate([]IssueView{view}, scope)
		if update.Pending() || len(update.Added) > 0 {
			t.Fatalf("view %#v was offered an update: %#v", view, update)
		}
	}
}

func TestPlanBuiltInViewUpdateMovesTeamFormToBoardForm(t *testing.T) {
	teamScope := ViewScope{Project: "ABC", TeamFieldID: "customfield_10001", TeamID: "17"}
	views := BuiltInViews(teamScope)

	if update := PlanBuiltInViewUpdate(views, teamScope); update.Pending() {
		t.Fatalf("views already in the team form need no update: %#v", update.Replaced)
	}

	boardScope := teamScope
	boardScope.BoardFilterID = 4242
	update := PlanBuiltInViewUpdate(views, boardScope)
	if !reflect.DeepEqual(update.Replaced, []string{"Current Sprint"}) || len(update.Added) != 0 {
		t.Fatalf("update = %#v, want Current Sprint replaced and nothing added", update)
	}
}

func TestPlanBuiltInViewUpdateWithoutBoardOrTeamOffersNothing(t *testing.T) {
	update := PlanBuiltInViewUpdate(DefaultViews("ABC"), ViewScope{Project: "ABC"})
	if update.Pending() {
		t.Fatalf("project-only scope should offer nothing, got %#v", update.Replaced)
	}
}

func TestPlanBuiltInViewUpdateDoesNotReAddDeletedMyTeamAlone(t *testing.T) {
	scope := ViewScope{Project: "ABC", TeamFieldID: "customfield_10001", TeamID: "17"}
	var views []IssueView
	for _, view := range BuiltInViews(scope) {
		if view.Name != MyTeamViewName {
			views = append(views, view)
		}
	}
	if update := PlanBuiltInViewUpdate(views, scope); update.Pending() || len(update.Added) > 0 {
		t.Fatalf("a deleted My Team alone should not trigger an offer: %#v", update)
	}
}

func TestTeamClauseJQL(t *testing.T) {
	for _, test := range []struct{ field, team, want string }{
		{"customfield_10001", "17", "cf[10001] = 17"},
		{"customfield_10001", `a"b`, `cf[10001] = "a\"b"`},
		{"Team", "x", `Team = "x"`},
		{"", "17", ""},
		{"customfield_10001", " ", ""},
	} {
		if got := TeamClauseJQL(test.field, test.team); got != test.want {
			t.Fatalf("TeamClauseJQL(%q, %q) = %q, want %q", test.field, test.team, got, test.want)
		}
	}
}

func TestPlanBuiltInViewUpdateKeepsBoardFormWithoutABoard(t *testing.T) {
	boardJQL := "filter = 4242 AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC"
	teamScope := ViewScope{Project: "ABC", TeamFieldID: "customfield_10001", TeamID: "17"}
	views := []IssueView{{Name: "Current Sprint", JQL: boardJQL}}

	if !MatchesBuiltInView(views[0], teamScope) {
		t.Fatalf("board-form Current Sprint should count as a built-in")
	}
	if update := PlanBuiltInViewUpdate(views, teamScope); update.Pending() {
		t.Fatalf("board form must not fall back to the team form: %#v", update.Replaced)
	}

	otherBoard := teamScope
	otherBoard.BoardFilterID = 77
	update := PlanBuiltInViewUpdate(views, otherBoard)
	if !reflect.DeepEqual(update.Replaced, []string{"Current Sprint"}) ||
		update.Views[0].JQL != "filter = 77 AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC" {
		t.Fatalf("update = %#v, want Current Sprint moved to board 77", update)
	}

	edited := IssueView{Name: "Current Sprint", JQL: "filter = 4242 AND sprint in openSprints() AND assignee = currentUser()"}
	if MatchesBuiltInView(edited, teamScope) {
		t.Fatalf("an edited board-form view must not count as a built-in")
	}
}
