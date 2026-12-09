package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/standup"
	"github.com/jcharette/jira-tui/internal/worker"
)

// standupLoadTimeoutFactor scales the per-request timeout to bound one whole
// standup load: an active-sprint lookup, field metadata, a few
// changelog-expanded search pages, and occasional changelog tail reads.
const standupLoadTimeoutFactor = 4

// standupState is the read-only standup screen: the active sprint's tickets
// grouped by assignee with recent movement and blocked/stale flags.
type standupState struct {
	standupOpen           bool
	standupLoading        bool
	standupErr            error
	standupLoaded         bool
	standupSnapshot       standup.Snapshot
	standupReport         standup.Report
	standupSyncedAt       time.Time
	standupSelected       int
	standupStaleDays      int
	activeStandupReqID    int
	standupResume         bool
	standupResumeSelected int
	standupAppendedKey    string
}

// WithStandupStaleDays sets how many weekdays an in-progress ticket can sit
// after its last Jira update (its last field change, if that update was a
// Rank reorder) before the standup screen flags it stale.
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
	m.standupSelected = 0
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
	m.standupReport = standup.Build(m.standupSnapshot.Issues, standup.Options{
		Now:       m.now(),
		StaleDays: m.standupStaleDays,
	})
	m.standupSelected = clamp(m.standupSelected, 0, max(0, len(m.standupReport.Items())-1))
	return m, nil
}

func (m Model) updateStandup(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	items := m.standupReport.Items()
	switch msg.String() {
	case "ctrl+c", "q":
		m.workers.Stop()
		return m, tea.Quit
	case "esc":
		m.standupOpen = false
		return m, nil
	case "j", "down":
		m.standupSelected = clamp(m.standupSelected+1, 0, max(0, len(items)-1))
	case "k", "up":
		m.standupSelected = clamp(m.standupSelected-1, 0, max(0, len(items)-1))
	case "g", "home":
		m.standupSelected = 0
	case "G", "end":
		m.standupSelected = max(0, len(items)-1)
	case "r":
		return m.startStandupLoad()
	case "enter":
		return m.openSelectedStandupIssue()
	}
	return m, nil
}

// openSelectedStandupIssue opens the existing ticket detail for the selected
// standup row. A ticket that is not in the current issue list is added for
// the duration of the visit and removed again when esc returns to standup.
func (m Model) openSelectedStandupIssue() (tea.Model, tea.Cmd) {
	items := m.standupReport.Items()
	if len(items) == 0 {
		return m, nil
	}
	item := items[clamp(m.standupSelected, 0, len(items)-1)]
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
		b.WriteString(m.theme.Muted.Render("Loading the active sprint and recent changes..."))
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
	b.WriteString("\n")
	if len(m.standupReport.Groups) == 0 {
		b.WriteString(m.detailEmptyState("Nothing moved since "+m.standupWindowLabel()+" and nothing is in progress.", bodyWidth))
		return m.theme.ActivePane.Width(width).Render(b.String())
	}
	lines, selectedLine := m.standupLines(bodyWidth)
	rows := max(5, m.boundedPanelBodyRows(4+m.standupNoticeRows(bodyWidth)))
	start := clamp(selectedLine-rows/3, 0, max(0, len(lines)-rows))
	end := min(len(lines), start+rows)
	b.WriteString(strings.Join(lines[start:end], "\n"))
	if start > 0 || end < len(lines) {
		b.WriteString("\n")
		b.WriteString(m.theme.Muted.Render(fmt.Sprintf("Lines %d-%d of %d", start+1, end, len(lines))))
	}
	return m.theme.ActivePane.Width(width).Render(strings.TrimRight(b.String(), "\n"))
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
		notices = append(notices, "No board configured (queries.default_board_id): showing all open sprints in the project.")
	}
	if !m.standupTeamConfigured() {
		notices = append(notices, "No team configured (queries.default_team_id): showing the whole sprint.")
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

// standupLines renders every group and returns the line index of the
// selected item so the caller can keep it in view.
func (m Model) standupLines(width int) ([]string, int) {
	var lines []string
	selectedLine := 0
	itemIndex := 0
	for groupIndex, group := range m.standupReport.Groups {
		if groupIndex > 0 {
			lines = append(lines, "")
		}
		counts := fmt.Sprintf("%d moved, %d open", len(group.Moved), len(group.Open))
		lines = append(lines, m.theme.PaneTitle.Render(truncate(group.Assignee, max(12, width-len(counts)-2)))+"  "+m.theme.Muted.Render(counts))
		sections := []struct {
			title string
			items []standup.Item
		}{
			{title: "Moved", items: group.Moved},
			{title: "Still open", items: group.Open},
		}
		for _, section := range sections {
			if len(section.items) == 0 {
				continue
			}
			lines = append(lines, m.theme.FieldLabel.Render("  "+section.title))
			for _, item := range section.items {
				selected := itemIndex == m.standupSelected
				if selected {
					selectedLine = len(lines)
				}
				lines = append(lines, m.standupItemLine(item, selected, width))
				if item.Blocked {
					lines = append(lines, m.theme.Error.Render(truncate("        Blocked: "+item.BlockedReason, width)))
				}
				for _, change := range standupChangeLines(item, 2, m.now().Location()) {
					lines = append(lines, m.theme.Muted.Render(truncate("        "+change, width)))
				}
				itemIndex++
			}
		}
	}
	return lines, selectedLine
}

func (m Model) standupItemLine(item standup.Item, selected bool, width int) string {
	cursor := "    "
	style := m.theme.Text
	if selected {
		cursor = "  > "
		style = m.theme.Selected
	}
	flags := standupFlags(item)
	base := fmt.Sprintf("%s%-10s  %-14s  ", cursor, item.Issue.Key, truncate(item.Issue.Status, 14))
	summaryWidth := max(8, width-len(base)-len(flags)-2)
	line := base + truncate(item.Issue.Summary, summaryWidth)
	if flags == "" {
		return style.Render(truncate(line, width))
	}
	padding := strings.Repeat(" ", max(2, width-len([]rune(line))-len([]rune(flags))))
	flagStyle := m.theme.Warning
	if item.Blocked {
		flagStyle = m.theme.Error
	}
	return style.Render(line) + padding + flagStyle.Render(flags)
}

// standupFlags is the compact plain-text flag column; text labels keep the
// meaning readable in plain and monochrome terminals. The blocker detail goes
// on its own line under the ticket so a long blocker list cannot push the row
// past the panel edge.
func standupFlags(item standup.Item) string {
	var flags []string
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
