// Package standup turns active-sprint tickets into a daily standup report:
// what moved recently, grouped by assignee, with blocked and stale work
// flagged. Building the report is pure; Load is the only function that talks
// to Jira, and callers run it on a background worker.
package standup

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jcharette/jira-tui/internal/jira"
)

const (
	// DefaultWindow is how far back "moved" looks, counted in weekday time.
	DefaultWindow = 24 * time.Hour
	// DefaultStaleDays is how many weekdays an in-progress ticket may sit
	// after its last Jira update (its last field change, if that update was a
	// Rank reorder) before it is flagged stale.
	DefaultStaleDays = 2
	// DefaultMaxResults bounds one standup load.
	DefaultMaxResults = 200
	// UnassignedName is the group label for tickets without an assignee.
	UnassignedName = "Unassigned"
)

type Client interface {
	GetBoardSprints(ctx context.Context, boardID int, states []string, startAt, maxResults int) (jira.SprintPage, error)
	SearchStandupIssues(ctx context.Context, jql string, since time.Time, maxResults int) ([]jira.StandupIssue, error)
}

// LoadRequest names the sprint scope for one standup load.
type LoadRequest struct {
	BoardID     int
	ProjectKey  string
	TeamFieldID string
	TeamID      string
	TeamName    string
	Since       time.Time
	MaxResults  int
}

// Snapshot is the Jira data behind one standup report plus the scope that
// produced it, so the screen can say what it is showing.
type Snapshot struct {
	Sprint       jira.Sprint
	BoardID      int
	TeamFiltered bool
	TeamName     string
	JQL          string
	Issues       []jira.StandupIssue
}

// Load resolves the active sprint and fetches its tickets with changelog.
// With a board ID it uses that board's active sprint; without one it falls
// back to the project's open sprints. Without a configured team it returns
// the whole sprint and marks the snapshot as unfiltered.
func Load(ctx context.Context, client Client, request LoadRequest) (Snapshot, error) {
	snapshot := Snapshot{BoardID: request.BoardID}
	var clauses []string
	if request.BoardID > 0 {
		sprint, ok, err := activeSprint(ctx, client, request.BoardID)
		if err != nil {
			return Snapshot{}, err
		}
		if !ok {
			return Snapshot{}, fmt.Errorf("no active sprint found for board %d", request.BoardID)
		}
		snapshot.Sprint = sprint
		clauses = append(clauses, fmt.Sprintf("sprint = %d", sprint.ID))
	} else {
		if project := strings.TrimSpace(request.ProjectKey); project != "" {
			clauses = append(clauses, "project = "+quoteJQLValue(project))
		}
		clauses = append(clauses, "sprint in openSprints()")
	}
	if team := jira.TeamClauseJQL(request.TeamFieldID, request.TeamID); team != "" {
		clauses = append(clauses, team)
		snapshot.TeamFiltered = true
		snapshot.TeamName = strings.TrimSpace(request.TeamName)
		if snapshot.TeamName == "" {
			snapshot.TeamName = strings.TrimSpace(request.TeamID)
		}
	}
	snapshot.JQL = strings.Join(clauses, " AND ") + " ORDER BY assignee ASC, updated DESC"
	maxResults := request.MaxResults
	if maxResults <= 0 {
		maxResults = DefaultMaxResults
	}
	issues, err := client.SearchStandupIssues(ctx, snapshot.JQL, request.Since, maxResults)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Issues = issues
	return snapshot, nil
}

func activeSprint(ctx context.Context, client Client, boardID int) (jira.Sprint, bool, error) {
	page, err := client.GetBoardSprints(ctx, boardID, []string{"active"}, 0, 10)
	if err != nil {
		return jira.Sprint{}, false, fmt.Errorf("load active sprint for board %d: %w", boardID, err)
	}
	for _, sprint := range page.Sprints {
		if strings.EqualFold(sprint.State, "active") {
			if sprint.BoardID == 0 {
				sprint.BoardID = boardID
			}
			return sprint, true, nil
		}
	}
	return jira.Sprint{}, false, nil
}

func quoteJQLValue(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}

// Options controls report building. Zero values use the defaults.
type Options struct {
	Now       time.Time
	Window    time.Duration
	StaleDays int
}

// Change is one changelog entry inside the report window, rendered as text.
type Change struct {
	At     time.Time
	Author string
	Text   string
}

// Item is one ticket in the report with its standup flags.
type Item struct {
	Issue         jira.StandupIssue
	Changes       []Change
	Moved         bool
	InProgress    bool
	Blocked       bool
	BlockedReason string
	Stale         bool
	IdleDays      int
}

// Group is one assignee's standup: what moved, then what is still open.
type Group struct {
	Assignee string
	Moved    []Item
	Open     []Item
}

// Report is the whole standup screen's data.
type Report struct {
	WindowStart time.Time
	Groups      []Group
	Moved       int
	InProgress  int
	Blocked     int
	Stale       int
}

// Items returns every report item in display order: groups in order, each
// group's moved tickets before its open tickets.
func (r Report) Items() []Item {
	var items []Item
	for _, group := range r.Groups {
		items = append(items, group.Moved...)
		items = append(items, group.Open...)
	}
	return items
}

// Build groups tickets by assignee and flags movement, blockers, and stale
// work. A ticket "moved" when it has non-Rank changelog entries, or a Jira
// update not explained by a Rank change, inside the window. Open tickets are
// the ones still in progress, plus any unfinished ticket that is blocked;
// finished or not-started tickets that did not move are left out.
func Build(issues []jira.StandupIssue, opts Options) Report {
	opts = withDefaults(opts)
	report := Report{WindowStart: WindowStart(opts.Now, opts.Window)}
	staleAfter := time.Duration(opts.StaleDays) * 24 * time.Hour
	groups := map[string]*Group{}
	for _, issue := range issues {
		item := buildItem(issue, report.WindowStart, opts.Now, staleAfter)
		done := strings.EqualFold(issue.StatusCategory, "done")
		if !item.Moved && (done || (!item.InProgress && !item.Blocked)) {
			continue
		}
		name := assigneeName(issue.Assignee)
		group, ok := groups[name]
		if !ok {
			group = &Group{Assignee: name}
			groups[name] = group
		}
		if item.Moved {
			group.Moved = append(group.Moved, item)
			report.Moved++
		} else {
			group.Open = append(group.Open, item)
		}
		if item.InProgress {
			report.InProgress++
		}
		if item.Blocked {
			report.Blocked++
		}
		if item.Stale {
			report.Stale++
		}
	}
	for _, group := range groups {
		sortMoved(group.Moved)
		sortOpen(group.Open)
		report.Groups = append(report.Groups, *group)
	}
	sort.SliceStable(report.Groups, func(i, j int) bool {
		left, right := report.Groups[i].Assignee, report.Groups[j].Assignee
		if (left == UnassignedName) != (right == UnassignedName) {
			return right == UnassignedName
		}
		return strings.ToLower(left) < strings.ToLower(right)
	})
	return report
}

func withDefaults(opts Options) Options {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if opts.Window <= 0 {
		opts.Window = DefaultWindow
	}
	if opts.StaleDays <= 0 {
		opts.StaleDays = DefaultStaleDays
	}
	return opts
}

func buildItem(issue jira.StandupIssue, windowStart time.Time, now time.Time, staleAfter time.Duration) Item {
	item := Item{
		Issue:      issue,
		InProgress: strings.EqualFold(issue.StatusCategory, "indeterminate"),
	}
	var lastChange, lastRank time.Time
	for _, history := range issue.History {
		if history.Created.After(now) {
			continue
		}
		text := changeText(history.Items)
		if text == "" {
			if rankOnly(history.Items) && history.Created.After(lastRank) {
				lastRank = history.Created
			}
			continue
		}
		if history.Created.After(lastChange) {
			lastChange = history.Created
		}
		if !history.Created.Before(windowStart) {
			item.Changes = append(item.Changes, Change{At: history.Created, Author: history.Author, Text: text})
		}
	}
	sort.SliceStable(item.Changes, func(i, j int) bool { return item.Changes[i].At.After(item.Changes[j].At) })
	lastActivity := issue.Updated
	if !lastRank.IsZero() && !issue.Updated.After(lastRank.Add(time.Second)) {
		lastActivity = lastChange
	}
	if len(item.Changes) == 0 && !lastActivity.IsZero() && !lastActivity.Before(windowStart) {
		item.Changes = []Change{{At: lastActivity, Text: "updated (comment or other activity)"}}
	}
	item.Moved = len(item.Changes) > 0

	var reasons []string
	if issue.Flagged {
		reasons = append(reasons, "flagged")
	}
	if len(issue.BlockedBy) > 0 {
		reasons = append(reasons, "blocked by "+strings.Join(issue.BlockedBy, ", "))
	}
	item.Blocked = len(reasons) > 0
	item.BlockedReason = strings.Join(reasons, "; ")

	if lastActivity.IsZero() {
		lastActivity = issue.Updated
	}
	if !lastActivity.IsZero() {
		idle := BusinessDuration(lastActivity, now)
		item.IdleDays = int(idle / (24 * time.Hour))
		item.Stale = item.InProgress && idle >= staleAfter
	}
	return item
}

// changeText summarizes one changelog entry: status moves are spelled out,
// other fields are listed by name so long values such as descriptions do not
// flood the screen. Rank changes are board reordering, not movement.
func changeText(items []jira.ChangeItem) string {
	var status string
	var fields []string
	seen := map[string]bool{}
	for _, item := range items {
		field := strings.TrimSpace(item.Field)
		if field == "" || isRank(field) {
			continue
		}
		if strings.EqualFold(field, "status") {
			status = fmt.Sprintf("%s → %s", valueOrNone(item.From), valueOrNone(item.To))
			continue
		}
		key := strings.ToLower(field)
		if seen[key] {
			continue
		}
		seen[key] = true
		fields = append(fields, field)
	}
	var parts []string
	if status != "" {
		parts = append(parts, status)
	}
	if len(fields) > 0 {
		parts = append(parts, "updated "+strings.Join(fields, ", "))
	}
	return strings.Join(parts, "; ")
}

func isRank(field string) bool {
	return strings.EqualFold(strings.TrimSpace(field), "rank")
}

func rankOnly(items []jira.ChangeItem) bool {
	for _, item := range items {
		if !isRank(item.Field) {
			return false
		}
	}
	return len(items) > 0
}

func valueOrNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "none"
	}
	return value
}

func assigneeName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || strings.EqualFold(name, UnassignedName) {
		return UnassignedName
	}
	return name
}

func sortMoved(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		return latestChange(items[i]).After(latestChange(items[j]))
	})
}

func latestChange(item Item) time.Time {
	if len(item.Changes) == 0 {
		return time.Time{}
	}
	return item.Changes[0].At
}

func sortOpen(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if left.Blocked != right.Blocked {
			return left.Blocked
		}
		if left.Stale != right.Stale {
			return left.Stale
		}
		return left.Issue.Updated.Before(right.Issue.Updated)
	})
}

// WindowStart returns the start of a look-back window of `window` weekday
// time ending at now. Weekend hours do not count, so a Monday-morning
// standup with a 24h window still covers Friday morning onward.
func WindowStart(now time.Time, window time.Duration) time.Time {
	remaining := window
	cursor := now
	for guard := 0; remaining > 0 && guard < 3660; guard++ {
		dayStart := startOfDay(cursor)
		if cursor.Equal(dayStart) {
			dayStart = startOfDay(dayStart.Add(-time.Hour))
		}
		if isWeekend(dayStart) {
			cursor = dayStart
			continue
		}
		available := cursor.Sub(dayStart)
		if available >= remaining {
			return cursor.Add(-remaining)
		}
		remaining -= available
		cursor = dayStart
	}
	return cursor
}

// BusinessDuration is the time between from and to that falls on weekdays,
// in to's location.
func BusinessDuration(from time.Time, to time.Time) time.Duration {
	if !to.After(from) {
		return 0
	}
	from = from.In(to.Location())
	var total time.Duration
	cursor := from
	for guard := 0; cursor.Before(to) && guard < 3660; guard++ {
		next := startOfDay(cursor).AddDate(0, 0, 1)
		if next.After(to) {
			next = to
		}
		if !isWeekend(cursor) {
			total += next.Sub(cursor)
		}
		cursor = next
	}
	return total
}

func startOfDay(value time.Time) time.Time {
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, value.Location())
}

func isWeekend(value time.Time) bool {
	weekday := value.Weekday()
	return weekday == time.Saturday || weekday == time.Sunday
}
