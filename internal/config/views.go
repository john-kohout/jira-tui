package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// MyTeamViewName names the built-in view of the configured team's open
// tickets. It exists only when a team is configured.
const MyTeamViewName = "My Team"

const currentSprintViewName = "Current Sprint"

const currentSprintJQLSuffix = "sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC"

var customFieldIDPattern = regexp.MustCompile(`^customfield_(\d+)$`)

// ViewScope is what the built-in saved views are scoped by. Project is
// required. BoardFilterID is the saved filter behind the default board; it
// needs a Jira call to resolve, so it is zero wherever no client is at hand.
type ViewScope struct {
	Project       string
	BoardFilterID int
	TeamFieldID   string
	TeamID        string
}

// ViewScopeFromConfig is the scope the config alone can supply: the project
// and the team. The board's filter is left for a caller with a Jira client.
func ViewScopeFromConfig(cfg Config) ViewScope {
	return ViewScope{
		Project:     cfg.DefaultProject,
		TeamFieldID: cfg.DefaultTeamFieldID,
		TeamID:      cfg.DefaultTeamID,
	}
}

// TeamClauseJQL builds a JQL equality clause for a team custom field. A
// customfield_NNNNN ID becomes the cf[NNNNN] form JQL accepts. A numeric
// team ID is left bare; anything else is quoted. Empty inputs yield "".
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

// DefaultViews returns the built-in views scoped only by project, exactly as
// every earlier release wrote them into the config file.
func DefaultViews(project string) []IssueView {
	return BuiltInViews(ViewScope{Project: project})
}

// BuiltInViews returns the built-in saved views for a scope. Current Sprint
// uses the board's filter when it is known, else the team field, else the
// whole project. My Team is added only when a team is configured.
func BuiltInViews(scope ViewScope) []IssueView {
	project := strings.TrimSpace(scope.Project)
	if project == "" {
		return nil
	}
	team := TeamClauseJQL(scope.TeamFieldID, scope.TeamID)

	sprintScope := fmt.Sprintf("project = %s", project)
	switch {
	case scope.BoardFilterID > 0:
		sprintScope = fmt.Sprintf("filter = %d", scope.BoardFilterID)
	case team != "":
		sprintScope = fmt.Sprintf("project = %s AND %s", project, team)
	}

	views := []IssueView{
		{
			Name: "Assigned",
			JQL:  fmt.Sprintf("project = %s AND assignee = currentUser() AND resolution = Unresolved ORDER BY updated DESC", project),
		},
		{
			Name: "Created/Reported",
			JQL:  fmt.Sprintf("project = %s AND (creator = currentUser() OR reporter = currentUser()) AND resolution = Unresolved ORDER BY updated DESC", project),
		},
		{
			Name: "Project Open",
			JQL:  fmt.Sprintf("project = %s AND resolution = Unresolved ORDER BY updated DESC", project),
		},
		{
			Name: currentSprintViewName,
			JQL:  sprintScope + " AND " + currentSprintJQLSuffix,
		},
	}
	if team != "" {
		views = append(views, IssueView{
			Name: MyTeamViewName,
			JQL:  fmt.Sprintf("project = %s AND %s AND resolution = Unresolved ORDER BY updated DESC", project, team),
		})
	}
	return append(views,
		IssueView{
			Name: "Watching",
			JQL:  fmt.Sprintf("project = %s AND watcher = currentUser() AND resolution = Unresolved ORDER BY updated DESC", project),
		},
		IssueView{
			Name:            "Epics",
			JQL:             fmt.Sprintf("project = %s AND issuetype = Epic AND resolution = Unresolved ORDER BY updated DESC", project),
			IncludeChildren: true,
		},
	)
}

// BuiltInViewUpdate is an offer to bring saved views that still hold a
// built-in view's generated text up to date with the current scope.
type BuiltInViewUpdate struct {
	// Views is the full saved-view list with the update applied.
	Views []IssueView
	// Replaced names the saved views whose JQL changes.
	Replaced []string
	// Added names the built-in views the update adds.
	Added []string
}

// Pending reports whether the update would change anything.
func (u BuiltInViewUpdate) Pending() bool {
	return len(u.Replaced) > 0
}

// MatchesBuiltInView reports whether a saved view still holds, unedited, the
// name and JQL some built-in generation wrote for this project and team: the
// project-only form every earlier release wrote, the team form, or the board
// form of Current Sprint for any board filter.
func MatchesBuiltInView(view IssueView, scope ViewScope) bool {
	if isBoardSprintView(view) {
		return true
	}
	for _, generated := range generatedViewForms(scope) {
		if view.Name == generated.Name && view.JQL == generated.JQL && view.IncludeChildren == generated.IncludeChildren {
			return true
		}
	}
	return false
}

// PlanBuiltInViewUpdate works out which saved views can move to the
// built-in text for scope. Only a view whose name, JQL and children flag
// exactly match a generated built-in is touched; anything the user edited
// is left alone, and a board-scoped Current Sprint only moves to another
// board's filter. When at least one view is replaced and a team is set, a
// missing My Team view is added after Current Sprint. The input is not
// modified.
func PlanBuiltInViewUpdate(views []IssueView, scope ViewScope) BuiltInViewUpdate {
	targets := BuiltInViews(scope)
	update := BuiltInViewUpdate{Views: append([]IssueView(nil), views...)}
	if len(targets) == 0 {
		return update
	}
	for i, view := range update.Views {
		target, ok := findIssueView(targets, view.Name)
		if !ok || target.JQL == view.JQL || !MatchesBuiltInView(view, scope) || (scope.BoardFilterID <= 0 && isBoardSprintView(view)) {
			continue
		}
		update.Views[i].JQL = target.JQL
		update.Replaced = append(update.Replaced, view.Name)
	}
	if !update.Pending() {
		return update
	}
	if myTeam, ok := findIssueView(targets, MyTeamViewName); ok && !hasIssueViewNamed(update.Views, MyTeamViewName) {
		insertAt := len(update.Views)
		for i, view := range update.Views {
			if strings.EqualFold(view.Name, currentSprintViewName) {
				insertAt = i + 1
				break
			}
		}
		update.Views = append(update.Views[:insertAt], append([]IssueView{myTeam}, update.Views[insertAt:]...)...)
		update.Added = append(update.Added, myTeam.Name)
	}
	return update
}

// generatedViewForms lists every view text a built-in generation could have
// written for this project and team, without the board's filter.
func generatedViewForms(scope ViewScope) []IssueView {
	forms := DefaultViews(scope.Project)
	if TeamClauseJQL(scope.TeamFieldID, scope.TeamID) != "" {
		teamScope := scope
		teamScope.BoardFilterID = 0
		forms = append(forms, BuiltInViews(teamScope)...)
	}
	return forms
}

// isBoardSprintView reports whether a view is the unedited Current Sprint
// built-in scoped by some board's filter.
func isBoardSprintView(view IssueView) bool {
	if view.Name != currentSprintViewName || view.IncludeChildren {
		return false
	}
	rest, ok := strings.CutPrefix(view.JQL, "filter = ")
	if !ok {
		return false
	}
	id, rest, ok := strings.Cut(rest, " AND ")
	if !ok || rest != currentSprintJQLSuffix {
		return false
	}
	n, err := strconv.Atoi(id)
	return err == nil && n > 0 && strconv.Itoa(n) == id
}

func findIssueView(views []IssueView, name string) (IssueView, bool) {
	for _, view := range views {
		if view.Name == name {
			return view, true
		}
	}
	return IssueView{}, false
}

func hasIssueViewNamed(views []IssueView, name string) bool {
	for _, view := range views {
		if strings.EqualFold(strings.TrimSpace(view.Name), name) {
			return true
		}
	}
	return false
}
