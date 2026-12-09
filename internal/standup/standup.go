// Package standup turns active-sprint tickets into a daily standup report:
// one swimlane per assignee, laid out by board column, with recent movement
// and blocked and stale work flagged. Building the report is pure; Load is the
// only function that talks to Jira, and callers run it on a background worker.
package standup

import (
	"context"
	"errors"
	"fmt"
	"math"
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
	// DefaultBacklogMaxResults bounds one backlog load. Only tickets touched
	// inside the window are fetched, so this is a safety cap, not a page size.
	DefaultBacklogMaxResults = 100
	// UnassignedName is the lane label for tickets without an assignee.
	UnassignedName = "Unassigned"
)

// categoryColumns is the layout used without board columns: one column per
// Jira status category, keyed by category key.
var categoryColumns = []struct{ name, category string }{
	{"To Do", "new"},
	{"In Progress", "indeterminate"},
	{"Done", "done"},
}

type Client interface {
	GetBoardSprints(ctx context.Context, boardID int, states []string, startAt, maxResults int) (jira.SprintPage, error)
	GetBoardColumns(ctx context.Context, boardID int) ([]jira.BoardColumn, error)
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
	// Now anchors the backlog query's relative "updated" bound; zero means
	// time.Now().
	Now        time.Time
	MaxResults int
}

// Snapshot is the Jira data behind one standup report plus the scope that
// produced it, so the screen can say what it is showing.
type Snapshot struct {
	Sprint       jira.Sprint
	BoardID      int
	Columns      []jira.BoardColumn
	TeamFiltered bool
	TeamName     string
	JQL          string
	Issues       []jira.StandupIssue
}

// Load resolves the active sprint and fetches its tickets with changelog.
// With a board ID it uses that board's active sprint and columns; without one
// it falls back to the project's open sprints and status-category columns.
// Without a configured team it returns the whole sprint and marks the
// snapshot as unfiltered.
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
		columns, err := client.GetBoardColumns(ctx, request.BoardID)
		if err != nil {
			return Snapshot{}, fmt.Errorf("load board %d columns: %w", request.BoardID, err)
		}
		snapshot.Columns = columns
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

// ErrNoBacklogScope means neither a team nor a project is configured, so a
// backlog query would search every project in Jira.
var ErrNoBacklogScope = errors.New("backlog needs a configured team or project to search")

// BacklogJQL builds the query for backlog tickets someone worked on: tickets
// in the team scope (or, without a team, the project) that are not in the
// sprint the standup shows and were updated since request.Since or are in
// progress now, however long ago they were last touched. With a
// sprint ID it excludes that sprint; without one it excludes active sprints
// while keeping future ones. The updated bound is relative ("-90m") so it
// does not depend on the Jira user's time zone. Newest updates come first so
// the DefaultBacklogMaxResults cap drops the oldest tickets. Build keeps only
// tickets that show dev work.
func BacklogJQL(request LoadRequest, sprintID int) (string, error) {
	var clauses []string
	if team := jira.TeamClauseJQL(request.TeamFieldID, request.TeamID); team != "" {
		clauses = append(clauses, team)
	} else if project := strings.TrimSpace(request.ProjectKey); project != "" {
		clauses = append(clauses, "project = "+quoteJQLValue(project))
	} else {
		return "", ErrNoBacklogScope
	}
	if sprintID > 0 {
		clauses = append(clauses, fmt.Sprintf("(sprint is EMPTY OR sprint not in (%d))", sprintID))
	} else {
		clauses = append(clauses, "(sprint is EMPTY OR sprint not in openSprints() OR sprint in futureSprints())")
	}
	now := request.Now
	if now.IsZero() {
		now = time.Now()
	}
	minutes := 1
	if !request.Since.IsZero() && now.After(request.Since) {
		minutes = max(1, int(math.Ceil(now.Sub(request.Since).Minutes())))
	}
	clauses = append(clauses, fmt.Sprintf(`(updated >= "-%dm" OR statusCategory = "In Progress")`, minutes))
	return strings.Join(clauses, " AND ") + " ORDER BY updated DESC", nil
}

// LoadBacklog fetches backlog tickets updated inside the window, with
// changelog, for the sprint with sprintID (0 when the standup has no board).
func LoadBacklog(ctx context.Context, client Client, request LoadRequest, sprintID int) ([]jira.StandupIssue, string, error) {
	jql, err := BacklogJQL(request, sprintID)
	if err != nil {
		return nil, "", err
	}
	issues, err := client.SearchStandupIssues(ctx, jql, request.Since, DefaultBacklogMaxResults)
	if err != nil {
		return nil, jql, err
	}
	return issues, jql, nil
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

// Options controls report building. Zero values use the defaults; without
// Columns the report uses one column per status category.
type Options struct {
	Now       time.Time
	Window    time.Duration
	StaleDays int
	Columns   []jira.BoardColumn
	// Backlog holds tickets outside the sprint. Build adds the ones devs
	// worked on, marked as backlog: in progress now, or with a status change
	// inside the window. Tickets already in the sprint and epics are skipped.
	Backlog []jira.StandupIssue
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
	// Backlog marks a ticket that is not in the sprint.
	Backlog bool
}

// Lane is one assignee's sprint: their tickets per report column, in the same
// order as Report.Columns.
type Lane struct {
	Assignee string
	Columns  [][]Item
	Total    int
	Moved    int
	Blocked  int
	Stale    int
	Backlog  int
}

// Report is the whole standup screen's data.
type Report struct {
	WindowStart time.Time
	Columns     []string
	Lanes       []Lane
	Moved       int
	InProgress  int
	Blocked     int
	Stale       int
	Backlog     int
}

// Lane returns the named assignee's lane.
func (r Report) Lane(assignee string) (Lane, bool) {
	for _, lane := range r.Lanes {
		if lane.Assignee == assignee {
			return lane, true
		}
	}
	return Lane{}, false
}

// Build puts every ticket in its assignee's lane under its board column and
// flags movement, blockers, and stale work. Backlog tickets from opts are
// added only when they are in progress or changed status inside the window;
// refinement edits alone do not count. A ticket "moved" when it has
// non-Rank changelog entries, or a Jira update not explained by a Rank
// change, inside the window. Lanes are sorted by name with Unassigned last.
func Build(issues []jira.StandupIssue, opts Options) Report {
	opts = withDefaults(opts)
	layout := newColumnLayout(opts.Columns)
	report := Report{WindowStart: WindowStart(opts.Now, opts.Window), Columns: layout.names}
	staleAfter := time.Duration(opts.StaleDays) * 24 * time.Hour
	lanes := map[string]*Lane{}
	add := func(item Item) {
		name := assigneeName(item.Issue.Assignee)
		lane, ok := lanes[name]
		if !ok {
			lane = &Lane{Assignee: name, Columns: make([][]Item, len(layout.names))}
			lanes[name] = lane
		}
		column := layout.column(item.Issue)
		lane.Columns[column] = append(lane.Columns[column], item)
		lane.Total++
		if item.Moved {
			lane.Moved++
			report.Moved++
		}
		if item.InProgress {
			report.InProgress++
		}
		if item.Blocked {
			lane.Blocked++
			report.Blocked++
		}
		if item.Stale {
			lane.Stale++
			report.Stale++
		}
		if item.Backlog {
			lane.Backlog++
			report.Backlog++
		}
	}
	inSprint := map[string]bool{}
	for _, issue := range issues {
		inSprint[issue.Key] = true
		add(buildItem(issue, report.WindowStart, opts.Now, staleAfter))
	}
	for _, issue := range opts.Backlog {
		if inSprint[issue.Key] || strings.EqualFold(strings.TrimSpace(issue.IssueType), "epic") {
			continue
		}
		inSprint[issue.Key] = true
		item := buildItem(issue, report.WindowStart, opts.Now, staleAfter)
		if !item.InProgress && !statusChangedSince(issue, report.WindowStart, opts.Now) {
			continue
		}
		item.Backlog = true
		add(item)
	}
	for _, lane := range lanes {
		for _, items := range lane.Columns {
			sortCards(items)
		}
		report.Lanes = append(report.Lanes, *lane)
	}
	sort.SliceStable(report.Lanes, func(i, j int) bool {
		return laneLess(report.Lanes[i].Assignee, report.Lanes[j].Assignee)
	})
	return report
}

func laneLess(left string, right string) bool {
	if (left == UnassignedName) != (right == UnassignedName) {
		return right == UnassignedName
	}
	return strings.ToLower(left) < strings.ToLower(right)
}

// columnLayout maps a ticket to a report column: by status ID when board
// columns are known, otherwise by status category.
type columnLayout struct {
	names    []string
	byStatus map[string]int
}

func newColumnLayout(columns []jira.BoardColumn) columnLayout {
	layout := columnLayout{byStatus: map[string]int{}}
	for _, column := range columns {
		layout.names = append(layout.names, column.Name)
		for _, id := range column.StatusIDs {
			layout.byStatus[id] = len(layout.names) - 1
		}
	}
	if len(layout.names) == 0 {
		for _, column := range categoryColumns {
			layout.names = append(layout.names, column.name)
		}
	}
	return layout
}

// column places a ticket. A status missing from the board (or an unknown
// category) falls back by category: not started goes first, done goes last,
// anything else goes to the second column.
func (l columnLayout) column(issue jira.StandupIssue) int {
	if index, ok := l.byStatus[strings.TrimSpace(issue.StatusID)]; ok {
		return index
	}
	last := len(l.names) - 1
	switch strings.ToLower(strings.TrimSpace(issue.StatusCategory)) {
	case "new":
		return 0
	case "done":
		return last
	case "indeterminate":
		return min(1, last)
	default:
		return 0
	}
}

// sortCards puts the cards worth talking about first: blocked, then stale,
// then recently moved (newest first); the rest keep Jira's order.
func sortCards(items []Item) {
	rank := func(item Item) int {
		switch {
		case item.Blocked:
			return 0
		case item.Stale:
			return 1
		case item.Moved:
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := rank(items[i]), rank(items[j])
		if left != right {
			return left < right
		}
		if left == 2 {
			return latestChange(items[i]).After(latestChange(items[j]))
		}
		return false
	})
}

// LaneOrder returns the order to walk lanes in: names from previous that still
// have a lane keep their place, new lanes follow in report order, and
// Unassigned always comes last.
func LaneOrder(report Report, previous []string) []string {
	present := map[string]bool{}
	for _, lane := range report.Lanes {
		present[lane.Assignee] = true
	}
	order := make([]string, 0, len(report.Lanes))
	seen := map[string]bool{}
	for _, name := range previous {
		if present[name] && !seen[name] && name != UnassignedName {
			order = append(order, name)
			seen[name] = true
		}
	}
	for _, lane := range report.Lanes {
		if !seen[lane.Assignee] && lane.Assignee != UnassignedName {
			order = append(order, lane.Assignee)
			seen[lane.Assignee] = true
		}
	}
	if present[UnassignedName] {
		order = append(order, UnassignedName)
	}
	return order
}

// Shuffle reorders people with perm (such as rand.Perm), keeping Unassigned
// last.
func Shuffle(order []string, perm func(n int) []int) []string {
	var people []string
	unassigned := false
	for _, name := range order {
		if name == UnassignedName {
			unassigned = true
			continue
		}
		people = append(people, name)
	}
	shuffled := make([]string, 0, len(order))
	for _, index := range perm(len(people)) {
		shuffled = append(shuffled, people[index])
	}
	if unassigned {
		shuffled = append(shuffled, UnassignedName)
	}
	return shuffled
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

// statusChangedSince reports whether the ticket changed status inside
// [windowStart, now].
func statusChangedSince(issue jira.StandupIssue, windowStart time.Time, now time.Time) bool {
	for _, history := range issue.History {
		if history.Created.Before(windowStart) || history.Created.After(now) {
			continue
		}
		for _, item := range history.Items {
			if strings.EqualFold(strings.TrimSpace(item.Field), "status") {
				return true
			}
		}
	}
	return false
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

func latestChange(item Item) time.Time {
	if len(item.Changes) == 0 {
		return time.Time{}
	}
	return item.Changes[0].At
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
