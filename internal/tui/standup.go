package tui

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/lipgloss"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/standup"
	"github.com/jcharette/jira-tui/internal/worker"
)

// standupLoadTimeoutFactor scales the per-request timeout to bound one whole
// standup load: an active-sprint lookup, board columns, field metadata, a few
// changelog-expanded search pages, and occasional changelog tail reads.
const standupLoadTimeoutFactor = 4

// standupState is the read-only standup screen: one swimlane per person for
// the active sprint, walked one person at a time. The lane order (shuffled or
// not) lasts for the session.
type standupState struct {
	standupOpen           bool
	standupLoading        bool
	standupErr            error
	standupLoaded         bool
	standupSnapshot       standup.Snapshot
	standupReport         standup.Report
	standupSyncedAt       time.Time
	standupOrder          []string
	standupLane           int
	standupColumn         int
	standupRow            int
	standupPerm           func(n int) []int
	standupStaleDays      int
	activeStandupReqID    int
	standupResume         bool
	standupResumeSelected int
	standupAppendedKey    string

	// Backlog tickets worked on but not in an active sprint. Shown by
	// default and fetched right after the sprint loads; b hides or shows
	// them for the session.
	standupBacklogShown       bool
	standupBacklogLoading     bool
	standupBacklogLoaded      bool
	standupBacklogErr         error
	standupBacklog            []jira.StandupIssue
	activeStandupBacklogReqID int
}

// WithStandupStaleDays sets how many weekdays without non-Rank Jira activity
// flag an in-progress ticket stale.
func WithStandupStaleDays(days int) Option {
	return func(m *Model) {
		if days > 0 {
			m.standupStaleDays = days
		}
	}
}

// WithStandupOnStart opens the standup screen as soon as the program starts,
// for `jira standup`. The issue list still loads behind it so esc returns to
// a populated list.
func WithStandupOnStart() Option {
	return func(m *Model) {
		m.nextRequestID++
		m.activeStandupReqID = m.nextRequestID
		m.standupOpen = true
		m.standupLoading = true
	}
}

func (m Model) openStandup() (Model, tea.Cmd) {
	m.standupOpen = true
	return m.startStandupLoad()
}

func (m Model) startStandupLoad() (Model, tea.Cmd) {
	m.nextRequestID++
	m.activeStandupReqID = m.nextRequestID
	m.standupLoading = true
	m.standupErr = nil
	return m, m.submitStandupLoad(m.activeStandupReqID)
}

func (m Model) standupLoadRequest() standup.LoadRequest {
	return standup.LoadRequest{
		BoardID:     m.defaultBoardID,
		ProjectKey:  m.planningProjectKey,
		TeamFieldID: m.defaultTeamFieldID,
		TeamID:      m.defaultTeamID,
		TeamName:    m.defaultTeamName,
		Since:       standup.WindowStart(m.now(), standup.DefaultWindow),
		Now:         m.now(),
		MaxResults:  standup.DefaultMaxResults,
	}
}

func (m Model) submitStandupLoad(requestID int) tea.Cmd {
	request := m.standupLoadRequest()
	return func() tea.Msg {
		err := m.workers.Submit(worker.Request{
			ID:          requestID,
			Kind:        worker.KindGetStandup,
			Timeout:     m.requestTimeout * standupLoadTimeoutFactor,
			Priority:    worker.PriorityForeground,
			CoalesceKey: "standup",
			GetStandup:  &worker.GetStandupRequest{Load: request},
		})
		if err != nil {
			return workerResultMsg{result: worker.Result{ID: requestID, Kind: worker.KindGetStandup, Err: err}}
		}
		return workSubmittedMsg{kind: worker.KindGetStandup, id: requestID, key: "standup"}
	}
}

func (m Model) handleStandupResult(result worker.Result) (Model, tea.Cmd) {
	if result.ID == m.activeStandupBacklogReqID && result.ID != 0 {
		return m.handleStandupBacklogResult(result)
	}
	if result.ID != m.activeStandupReqID {
		return m, nil
	}
	m.standupLoading = false
	if result.Err != nil {
		m.standupErr = result.Err
		return m, nil
	}
	if result.GetStandup == nil {
		m.standupErr = fmt.Errorf("standup load returned no data")
		return m, nil
	}
	m.standupErr = nil
	m.standupLoaded = true
	m.standupSnapshot = result.GetStandup.Snapshot
	m.standupSyncedAt = result.GetStandup.SyncedAt
	m.rebuildStandupReport()
	if m.standupBacklogShown {
		// Refresh the backlog with the sprint; the previous backlog stays on
		// screen until the new one arrives.
		return m.startStandupBacklogLoad()
	}
	// A hidden backlog is refetched on the next b press.
	m.standupBacklogLoaded = false
	m.standupBacklog = nil
	m.standupBacklogErr = nil
	return m, nil
}

// rebuildStandupReport rebuilds the report from the loaded sprint, plus the
// backlog while it is shown, keeping focus on the same person.
func (m *Model) rebuildStandupReport() {
	focused := m.standupFocusedName()
	options := standup.Options{
		Now:       m.now(),
		StaleDays: m.standupStaleDays,
		Columns:   m.standupSnapshot.Columns,
	}
	if m.standupBacklogShown && m.standupBacklogLoaded {
		options.Backlog = m.standupBacklog
	}
	m.standupReport = standup.Build(m.standupSnapshot.Issues, options)
	m.standupOrder = standup.LaneOrder(m.standupReport, m.standupOrder)
	m.standupLane = clamp(m.standupLane, 0, max(0, len(m.standupOrder)-1))
	for index, name := range m.standupOrder {
		if name == focused {
			m.standupLane = index
		}
	}
	m.clampStandupCard()
}

// toggleStandupBacklog shows or hides backlog tickets, fetching them the first
// time they are shown. Before the sprint has loaded it only records the
// choice; the sprint result starts the backlog load.
func (m Model) toggleStandupBacklog() (Model, tea.Cmd) {
	m.standupBacklogShown = !m.standupBacklogShown
	if !m.standupLoaded {
		return m, nil
	}
	m.rebuildStandupReport()
	if m.standupBacklogShown && !m.standupBacklogLoaded && !m.standupBacklogLoading {
		return m.startStandupBacklogLoad()
	}
	return m, nil
}

func (m Model) startStandupBacklogLoad() (Model, tea.Cmd) {
	m.nextRequestID++
	m.activeStandupBacklogReqID = m.nextRequestID
	m.standupBacklogLoading = true
	m.standupBacklogErr = nil
	return m, m.submitStandupBacklogLoad(m.activeStandupBacklogReqID)
}

func (m Model) submitStandupBacklogLoad(requestID int) tea.Cmd {
	request := m.standupLoadRequest()
	return func() tea.Msg {
		err := m.workers.Submit(worker.Request{
			ID:          requestID,
			Kind:        worker.KindGetStandup,
			Timeout:     m.requestTimeout * standupLoadTimeoutFactor,
			Priority:    worker.PriorityForeground,
			CoalesceKey: "standup-backlog",
			GetStandup:  &worker.GetStandupRequest{Load: request, Backlog: true},
		})
		if err != nil {
			return workerResultMsg{result: worker.Result{ID: requestID, Kind: worker.KindGetStandup, Err: err}}
		}
		return workSubmittedMsg{kind: worker.KindGetStandup, id: requestID, key: "standup-backlog"}
	}
}

func (m Model) handleStandupBacklogResult(result worker.Result) (Model, tea.Cmd) {
	m.standupBacklogLoading = false
	if result.Err != nil {
		m.standupBacklogErr = result.Err
		return m, nil
	}
	if result.GetStandup == nil {
		m.standupBacklogErr = fmt.Errorf("backlog load returned no data")
		return m, nil
	}
	m.standupBacklogErr = nil
	m.standupBacklogLoaded = true
	m.standupBacklog = result.GetStandup.Backlog
	if m.standupLoaded {
		m.rebuildStandupReport()
	}
	return m, nil
}

// standupBacklogStatus is the backlog line under the summary. The count is
// team-wide; the people row and lane title carry each person's share. It is
// "" only when a shown backlog failed before loading, since the error line
// takes its place.
func (m Model) standupBacklogStatus() string {
	if !m.standupBacklogShown {
		return "Backlog: hidden"
	}
	switch {
	case m.standupBacklogLoading && !m.standupBacklogLoaded:
		return "Backlog: loading..."
	case m.standupBacklogErr != nil && !m.standupBacklogLoaded:
		return ""
	}
	status := fmt.Sprintf("Backlog: shown · %d across team", m.standupReport.Backlog)
	if len(m.standupBacklog) >= standup.DefaultBacklogMaxResults {
		status += fmt.Sprintf(" · truncated to %d newest", standup.DefaultBacklogMaxResults)
	}
	if m.standupBacklogLoading {
		status += " · refreshing"
	}
	return status
}

// standupFocusedName is the assignee whose lane has focus, or "" before load.
func (m Model) standupFocusedName() string {
	if m.standupLane < 0 || m.standupLane >= len(m.standupOrder) {
		return ""
	}
	return m.standupOrder[m.standupLane]
}

func (m Model) standupFocusedLane() (standup.Lane, bool) {
	return m.standupReport.Lane(m.standupFocusedName())
}

// focusStandupLane moves to another person and selects their first card.
func (m *Model) focusStandupLane(index int) {
	m.standupLane = clamp(index, 0, max(0, len(m.standupOrder)-1))
	m.standupColumn = 0
	m.standupRow = 0
	if lane, ok := m.standupFocusedLane(); ok && len(lane.Columns) > 0 && len(lane.Columns[0]) == 0 {
		m.moveStandupColumn(1)
	}
}

// moveStandupColumn steps to the next column in direction that has cards.
func (m *Model) moveStandupColumn(direction int) {
	lane, ok := m.standupFocusedLane()
	if !ok {
		return
	}
	for column := m.standupColumn + direction; column >= 0 && column < len(lane.Columns); column += direction {
		if len(lane.Columns[column]) > 0 {
			m.standupColumn = column
			m.standupRow = clamp(m.standupRow, 0, len(lane.Columns[column])-1)
			return
		}
	}
}

func (m *Model) clampStandupCard() {
	lane, ok := m.standupFocusedLane()
	if !ok || len(lane.Columns) == 0 {
		m.standupColumn, m.standupRow = 0, 0
		return
	}
	m.standupColumn = clamp(m.standupColumn, 0, len(lane.Columns)-1)
	if len(lane.Columns[m.standupColumn]) == 0 {
		m.standupRow = 0
		m.moveStandupColumn(1)
		m.moveStandupColumn(-1)
		return
	}
	m.standupRow = clamp(m.standupRow, 0, len(lane.Columns[m.standupColumn])-1)
}

// standupSelectedItem is the card under the cursor in the focused lane.
func (m Model) standupSelectedItem() (standup.Item, bool) {
	lane, ok := m.standupFocusedLane()
	if !ok || m.standupColumn >= len(lane.Columns) {
		return standup.Item{}, false
	}
	items := lane.Columns[m.standupColumn]
	if m.standupRow < 0 || m.standupRow >= len(items) {
		return standup.Item{}, false
	}
	return items[m.standupRow], true
}

func (m Model) shuffleStandup() Model {
	perm := m.standupPerm
	if perm == nil {
		perm = rand.Perm
	}
	m.standupOrder = standup.Shuffle(m.standupOrder, perm)
	m.focusStandupLane(0)
	return m
}

func (m Model) updateStandup(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		m.workers.Stop()
		return m, tea.Quit
	case "esc":
		m.standupOpen = false
		return m, nil
	case "tab":
		m.focusStandupLane(m.standupLane + 1)
	case "shift+tab", "backtab":
		m.focusStandupLane(m.standupLane - 1)
	case "s":
		return m.shuffleStandup(), nil
	case "l", "right":
		m.moveStandupColumn(1)
	case "h", "left":
		m.moveStandupColumn(-1)
	case "j", "down":
		m.standupRow++
		m.clampStandupCard()
	case "k", "up":
		m.standupRow = max(0, m.standupRow-1)
		m.clampStandupCard()
	case "r":
		return m.startStandupLoad()
	case "b":
		return m.toggleStandupBacklog()
	case "enter":
		return m.openSelectedStandupIssue()
	case "ctrl+o":
		item, ok := m.standupSelectedItem()
		if !ok {
			return m, nil
		}
		return m.copyIssueURL(item.Issue.Issue)
	}
	return m, nil
}

// openSelectedStandupIssue opens the existing ticket detail for the selected
// standup row. A ticket that is not in the current issue list is added for
// the duration of the visit and removed again when esc returns to standup.
func (m Model) openSelectedStandupIssue() (tea.Model, tea.Cmd) {
	item, ok := m.standupSelectedItem()
	if !ok {
		return m, nil
	}
	m.standupResume = true
	m.standupResumeSelected = m.selected
	m.standupAppendedKey = ""
	m.standupOpen = false
	found := false
	for index, issue := range m.issues {
		if issue.Key == item.Issue.Key {
			m.selected = index
			found = true
			break
		}
	}
	if !found {
		m.issues = append(m.issues, item.Issue.Issue)
		m.selected = len(m.issues) - 1
		m.standupAppendedKey = item.Issue.Key
	}
	m.mode = modeDetail
	m.resetDetailScroll()
	m.detailFocus = 0
	m.detailBackStack = nil
	m.linkFocus = false
	m.detailNotice = ""
	return m.startDetailRequestForSelected()
}

// resumeStandup returns from a ticket detail opened from standup.
func (m *Model) resumeStandup() {
	if !m.standupResume {
		return
	}
	m.endStandupVisit()
	m.standupOpen = true
	m.selected = clamp(m.standupResumeSelected, 0, max(0, len(m.issues)-1))
}

// endStandupVisit drops the ticket appended for a standup visit and forgets
// the visit, without reopening the standup screen.
func (m *Model) endStandupVisit() {
	m.standupResume = false
	if index := issueIndexByKey(m.issues, m.standupAppendedKey); m.standupAppendedKey != "" && index >= 0 {
		m.issues = append(m.issues[:index:index], m.issues[index+1:]...)
	}
	m.standupAppendedKey = ""
}

func (m Model) renderStandup(layout browserLayout) string {
	width := layout.contentWidth
	bodyWidth := max(32, width-4)
	var b strings.Builder
	b.WriteString(m.detailSectionHeader("standup", "Standup", m.standupScopeLabel(), bodyWidth))
	b.WriteString("\n")
	for _, line := range m.standupNotices() {
		b.WriteString(m.theme.Warning.Render(wrapText(line, bodyWidth)))
		b.WriteString("\n")
	}
	switch {
	case m.standupLoading && !m.standupLoaded:
		b.WriteString("\n")
		b.WriteString(m.theme.Muted.Render("Loading standup..."))
		return m.theme.ActivePane.Width(width).Render(b.String())
	case m.standupErr != nil && !m.standupLoaded:
		b.WriteString("\n")
		b.WriteString(m.theme.Error.Render(truncate("Standup failed: "+m.standupErr.Error(), bodyWidth)))
		b.WriteString("\n")
		b.WriteString(m.theme.Muted.Render("r retry  esc back"))
		return m.theme.ActivePane.Width(width).Render(b.String())
	}
	b.WriteString(m.theme.Text.Render(truncate(m.standupSummaryLine(), bodyWidth)))
	b.WriteString("\n")
	if m.standupErr != nil {
		b.WriteString(m.theme.Error.Render(truncate("Last refresh failed: "+m.standupErr.Error(), bodyWidth)))
		b.WriteString("\n")
	}
	extraRows := 0
	if status := m.standupBacklogStatus(); status != "" {
		b.WriteString(m.theme.Muted.Render(truncate(status, bodyWidth)))
		b.WriteString("\n")
		extraRows++
	}
	if m.standupBacklogShown && m.standupBacklogErr != nil {
		if errors.Is(m.standupBacklogErr, standup.ErrNoBacklogScope) {
			// Expected without a team or project: a note, not a failure.
			b.WriteString(m.theme.Muted.Render(truncate("Backlog: unavailable, "+m.standupBacklogErr.Error()+" (b hides this line)", bodyWidth)))
		} else {
			b.WriteString(m.theme.Error.Render(truncate("Backlog failed: "+m.standupBacklogErr.Error()+" (b to hide, r to retry)", bodyWidth)))
		}
		b.WriteString("\n")
		extraRows++
	}
	lane, ok := m.standupFocusedLane()
	if !ok {
		b.WriteString("\n")
		empty := "No tickets in the sprint."
		if m.standupBacklogShown && m.standupBacklogLoaded {
			empty = "No tickets in the sprint or worked on in the backlog."
		}
		b.WriteString(m.detailEmptyState(empty, bodyWidth))
		return m.theme.ActivePane.Width(width).Render(b.String())
	}
	b.WriteString(m.standupPeopleLine(bodyWidth))
	b.WriteString("\n\n")
	b.WriteString(m.standupLaneTitle(lane, bodyWidth))
	b.WriteString("\n")
	detail := m.standupCardDetail(bodyWidth)
	rows := max(4, m.boundedPanelBodyRows(7+extraRows+m.standupNoticeRows(bodyWidth)+len(detail)))
	b.WriteString(strings.Join(m.standupLaneLines(lane, bodyWidth, rows), "\n"))
	if len(detail) > 0 {
		b.WriteString("\n\n")
		b.WriteString(strings.Join(detail, "\n"))
	}
	return m.theme.ActivePane.Width(width).Render(strings.TrimRight(b.String(), "\n"))
}

// standupPeopleLine lists everyone in walking order with the focused person
// highlighted, so the next speaker is always visible. People with backlog
// tickets on screen carry their count ("Ann +1") so every backlog ticket
// counted in the header can be found.
func (m Model) standupPeopleLine(width int) string {
	var parts []string
	used := 0
	for index, name := range m.standupOrder {
		label := name
		if lane, ok := m.standupReport.Lane(name); ok && lane.Backlog > 0 {
			label += fmt.Sprintf(" +%d", lane.Backlog)
		}
		if used+len([]rune(label))+2 > width {
			parts = append(parts, m.theme.Muted.Render("..."))
			break
		}
		used += len([]rune(label)) + 2
		if index == m.standupLane {
			parts = append(parts, m.theme.Selected.Render(label))
		} else {
			parts = append(parts, m.theme.Muted.Render(label))
		}
	}
	return strings.Join(parts, "  ")
}

func (m Model) standupLaneTitle(lane standup.Lane, width int) string {
	counts := fmt.Sprintf("%d/%d   %d tickets   %d moved   %d blocked   %d stale",
		m.standupLane+1, len(m.standupOrder), lane.Total, lane.Moved, lane.Blocked, lane.Stale)
	if lane.Backlog > 0 {
		counts += fmt.Sprintf("   %d backlog", lane.Backlog)
	}
	return m.theme.PaneTitle.Render(fitLeft(lane.Assignee, max(12, width-len(counts)-2))) + "  " + m.theme.Muted.Render(counts)
}

// standupLaneLines draws the focused lane as side-by-side board columns, two
// lines per card, scrolled so the selected card stays in view.
func (m Model) standupLaneLines(lane standup.Lane, width int, rows int) []string {
	columns := m.standupReport.Columns
	if len(columns) == 0 {
		return nil
	}
	gap := 2
	cellWidth := max(10, (width-gap*(len(columns)-1))/len(columns))
	cardRows := max(1, (rows-2)/2)
	cells := make([][]string, len(columns))
	for index, name := range columns {
		items := lane.Columns[index]
		header := fitLeft(fmt.Sprintf("%s (%d)", name, len(items)), cellWidth)
		cells[index] = append(cells[index], m.theme.FieldLabel.Render(padRight(header, cellWidth)))
		cells[index] = append(cells[index], m.theme.Muted.Render(strings.Repeat("─", cellWidth)))
		start := 0
		if index == m.standupColumn {
			start = clamp(m.standupRow-cardRows+1, 0, max(0, len(items)-cardRows))
		}
		end := min(len(items), start+cardRows)
		for row := start; row < end; row++ {
			selected := index == m.standupColumn && row == m.standupRow
			cells[index] = append(cells[index], m.standupCardLines(items[row], selected, cellWidth)...)
		}
		if hidden := len(items) - (end - start); hidden > 0 {
			cells[index] = append(cells[index], m.theme.Muted.Render(padRight(fmt.Sprintf("+%d more", hidden), cellWidth)))
		}
	}
	height := 0
	for _, cell := range cells {
		height = max(height, len(cell))
	}
	blank := strings.Repeat(" ", cellWidth)
	lines := make([]string, 0, height)
	for row := 0; row < height; row++ {
		parts := make([]string, len(cells))
		for index, cell := range cells {
			parts[index] = blank
			if row < len(cell) {
				parts[index] = cell[row]
			}
		}
		lines = append(lines, strings.TrimRight(strings.Join(parts, strings.Repeat(" ", gap)), " "))
	}
	return lines
}

// standupCardLines is one card: key and flags, then the summary, each padded
// to the column width.
func (m Model) standupCardLines(item standup.Item, selected bool, width int) []string {
	cursor := "  "
	style := m.theme.Text
	summaryStyle := m.theme.Muted
	if item.Backlog {
		style = m.theme.Muted
	}
	if selected {
		cursor = "> "
		style = m.theme.Selected
		summaryStyle = m.theme.Selected
	}
	key := fitLeft(cursor+item.Issue.Key, width)
	used := lipgloss.Width(key)
	top := style.Render(key)
	if flags := standupFlags(item); flags != "" && used+1 < width {
		flagStyle := m.theme.Warning
		if item.Blocked {
			flagStyle = m.theme.Error
		}
		flags = fitLeft(flags, width-used-1)
		top += " " + flagStyle.Render(flags)
		used += 1 + lipgloss.Width(flags)
	}
	top += strings.Repeat(" ", max(0, width-used))
	summary := summaryStyle.Render(padRight(fitLeft("  "+item.Issue.Summary, width), width))
	return []string{top, summary}
}

// standupCardDetail spells out the selected card: summary, blocker, and the
// latest changes inside the window.
func (m Model) standupCardDetail(width int) []string {
	item, ok := m.standupSelectedItem()
	if !ok {
		return nil
	}
	lines := []string{m.theme.Text.Render(truncate(item.Issue.Key+" · "+item.Issue.Status+" · "+item.Issue.Summary, width))}
	if item.Backlog {
		lines = append(lines, m.theme.Muted.Render(truncate("Backlog: not in an active sprint", width)))
	}
	if item.Blocked {
		lines = append(lines, m.theme.Error.Render(truncate("Blocked: "+item.BlockedReason, width)))
	}
	for _, change := range standupChangeLines(item, 2, m.now().Location()) {
		lines = append(lines, m.theme.Muted.Render(truncate(change, width)))
	}
	return lines
}

func (m Model) standupScopeLabel() string {
	var parts []string
	if name := strings.TrimSpace(m.standupSnapshot.Sprint.Name); name != "" {
		parts = append(parts, name)
	}
	if m.standupSnapshot.TeamFiltered {
		parts = append(parts, m.standupSnapshot.TeamName)
	}
	if !m.standupSyncedAt.IsZero() {
		parts = append(parts, "as of "+m.standupSyncedAt.Format("15:04"))
	}
	if m.standupLoading && m.standupLoaded {
		parts = append(parts, "refreshing")
	}
	return strings.Join(parts, " · ")
}

// standupNotices say plainly when the screen is wider than one team's sprint.
func (m Model) standupNotices() []string {
	var notices []string
	if m.defaultBoardID <= 0 {
		notices = append(notices, "No board configured: showing all open project sprints.")
	}
	if !m.standupTeamConfigured() {
		notices = append(notices, "No team configured: showing the whole sprint.")
	}
	return notices
}

func (m Model) standupNoticeRows(width int) int {
	rows := 0
	for _, notice := range m.standupNotices() {
		rows += strings.Count(wrapText(notice, width), "\n") + 1
	}
	return rows
}

func (m Model) standupTeamConfigured() bool {
	return jira.TeamClauseJQL(m.defaultTeamFieldID, m.defaultTeamID) != ""
}

func (m Model) standupWindowLabel() string {
	start := m.standupReport.WindowStart
	if start.IsZero() {
		start = standup.WindowStart(m.now(), standup.DefaultWindow)
	}
	return start.Format("Mon 15:04")
}

func (m Model) standupSummaryLine() string {
	report := m.standupReport
	return fmt.Sprintf("Since %s:  %d moved   %d in progress   %d blocked   %d stale",
		m.standupWindowLabel(), report.Moved, report.InProgress, report.Blocked, report.Stale)
}

// standupFlags are the card's plain-text markers; text labels keep the
// meaning readable in plain and monochrome terminals.
func standupFlags(item standup.Item) string {
	var flags []string
	if item.Backlog {
		flags = append(flags, "BACKLOG")
	}
	if item.Moved {
		flags = append(flags, "MOVED")
	}
	if item.Blocked {
		flags = append(flags, "BLOCKED")
	}
	if item.Stale {
		flags = append(flags, fmt.Sprintf("STALE %dd", item.IdleDays))
	}
	return strings.Join(flags, "  ")
}

func standupChangeLines(item standup.Item, limit int, location *time.Location) []string {
	var lines []string
	for index, change := range item.Changes {
		if index == limit {
			lines = append(lines, fmt.Sprintf("+%d more", len(item.Changes)-limit))
			break
		}
		line := change.At.In(location).Format("Mon 15:04") + "  " + change.Text
		if author := strings.TrimSpace(change.Author); author != "" {
			line += "  (" + author + ")"
		}
		lines = append(lines, line)
	}
	return lines
}

// standupAppendedIssue returns the ticket appended for a standup visit, if any.
func (m Model) standupAppendedIssue() (jira.Issue, bool) {
	if m.standupAppendedKey == "" {
		return jira.Issue{}, false
	}
	index := issueIndexByKey(m.issues, m.standupAppendedKey)
	if index < 0 {
		return jira.Issue{}, false
	}
	return m.issues[index], true
}

func issueIndexByKey(issues []jira.Issue, key string) int {
	for index, issue := range issues {
		if issue.Key == key {
			return index
		}
	}
	return -1
}
