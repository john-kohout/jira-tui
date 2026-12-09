package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/lipgloss"
	"github.com/jcharette/jira-tui/internal/jira"
)

const (
	backlogSectionKey      = "backlog"
	backlogUnassignedLabel = "Unassigned"
	backlogPickerMaxRows   = 8
	backlogEpicWidth       = 18
	backlogPointsWidth     = 3
)

type backlogFilterKind int

const (
	backlogFilterAssignee backlogFilterKind = iota
	backlogFilterLabel
)

// backlogFilters are local to the client: they narrow the loaded view without
// changing its JQL. Values are OR'd within one filter and AND'd across them.
type backlogFilters struct {
	assignees map[string]bool
	labels    map[string]bool
}

type backlogPickerState struct {
	open   bool
	kind   backlogFilterKind
	cursor int
}

type backlogSection struct {
	key     string
	sprint  jira.Sprint
	backlog bool
	issues  []int
	visible []int
}

func (f backlogFilters) active() bool {
	return len(f.assignees) > 0 || len(f.labels) > 0
}

func (f backlogFilters) matches(issue jira.Issue) bool {
	if len(f.assignees) > 0 && !f.assignees[backlogAssigneeName(issue)] {
		return false
	}
	if len(f.labels) > 0 {
		for _, label := range issue.Labels {
			if f.labels[label] {
				return true
			}
		}
		return false
	}
	return true
}

func (f backlogFilters) values(kind backlogFilterKind) map[string]bool {
	if kind == backlogFilterLabel {
		return f.labels
	}
	return f.assignees
}

func (f *backlogFilters) toggle(kind backlogFilterKind, value string) {
	values := f.values(kind)
	if values == nil {
		values = make(map[string]bool)
	}
	if values[value] {
		delete(values, value)
	} else {
		values[value] = true
	}
	if kind == backlogFilterLabel {
		f.labels = values
	} else {
		f.assignees = values
	}
}

func backlogAssigneeName(issue jira.Issue) string {
	name := strings.TrimSpace(issue.Assignee)
	if name == "" {
		return backlogUnassignedLabel
	}
	return name
}

// backlogSprintFor picks the one sprint a ticket is listed under, the way
// Jira's backlog does: its active sprint, else its earliest future sprint.
// Tickets that only carry closed sprints belong to the backlog.
func backlogSprintFor(issue jira.Issue) (jira.Sprint, bool) {
	var best jira.Sprint
	found := false
	for _, state := range []string{"active", "future"} {
		for _, sprint := range issue.Sprints {
			if !strings.EqualFold(sprint.State, state) {
				continue
			}
			if !found || sprintBefore(sprint, best) {
				best = sprint
				found = true
			}
		}
		if found {
			return best, true
		}
	}
	return jira.Sprint{}, false
}

// sprintBefore orders sprints by start date, undated ones last, then by name.
func sprintBefore(left, right jira.Sprint) bool {
	switch {
	case left.StartDate.IsZero() != right.StartDate.IsZero():
		return !left.StartDate.IsZero()
	case !left.StartDate.Equal(right.StartDate):
		return left.StartDate.Before(right.StartDate)
	case !strings.EqualFold(left.Name, right.Name):
		return strings.ToLower(left.Name) < strings.ToLower(right.Name)
	default:
		return left.ID < right.ID
	}
}

func backlogSprintKey(sprint jira.Sprint) string {
	if sprint.ID > 0 {
		return "sprint:" + strconv.Itoa(sprint.ID)
	}
	return "sprint:" + strings.ToLower(sprint.Name)
}

// buildBacklogSections groups issues into active sprints, then future sprints,
// then a trailing Backlog section that is always present. Issues keep the
// order given by order (indexes into issues; nil means slice order) inside a
// section; keep decides which of them are visible.
func buildBacklogSections(issues []jira.Issue, order []int, keep func(jira.Issue) bool) []backlogSection {
	var sprints []backlogSection
	byKey := make(map[string]int)
	backlog := backlogSection{key: backlogSectionKey, backlog: true}
	parents := make(map[string]jira.Issue, len(issues))
	for _, issue := range issues {
		parents[issue.Key] = issue
	}
	if order == nil {
		order = make([]int, len(issues))
		for index := range order {
			order[index] = index
		}
	}
	for _, index := range order {
		issue := issues[index]
		if !backlogListsIssue(issue) {
			continue
		}
		visible := keep == nil || keep(issue)
		// Subtasks built from a parent's subtask list carry no sprint data, and
		// Jira lists them with their parent anyway.
		placed := issue
		if parent, ok := parents[issue.ParentKey]; ok && issue.IsSubtask && len(issue.Sprints) == 0 {
			placed = parent
		}
		sprint, ok := backlogSprintFor(placed)
		if !ok {
			backlog.issues = append(backlog.issues, index)
			if visible {
				backlog.visible = append(backlog.visible, index)
			}
			continue
		}
		key := backlogSprintKey(sprint)
		position, seen := byKey[key]
		if !seen {
			position = len(sprints)
			byKey[key] = position
			sprints = append(sprints, backlogSection{key: key, sprint: sprint})
		}
		sprints[position].issues = append(sprints[position].issues, index)
		if visible {
			sprints[position].visible = append(sprints[position].visible, index)
		}
	}
	sort.SliceStable(sprints, func(left, right int) bool {
		leftActive := strings.EqualFold(sprints[left].sprint.State, "active")
		rightActive := strings.EqualFold(sprints[right].sprint.State, "active")
		if leftActive != rightActive {
			return leftActive
		}
		return sprintBefore(sprints[left].sprint, sprints[right].sprint)
	})
	return append(sprints, backlog)
}

// backlogListsIssue leaves out epics and higher levels: Jira's backlog never
// lists them as rows, and the worker adds a loaded story's epic even when the
// view JQL does not match it.
func backlogListsIssue(issue jira.Issue) bool {
	return issue.HierarchyLevel < 1
}

func (m Model) backlogIssueVisible(issue jira.Issue) bool {
	if m.statusFilter == issueStatusFilterActive && issue.StatusDone {
		return false
	}
	return m.issueVisibleByStatus(issue) && m.backlogFilters.matches(issue)
}

func (m Model) backlogSections() []backlogSection {
	return buildBacklogSections(m.issues, m.backlogIssueOrder(), m.backlogIssueVisible)
}

// backlogIssueOrder lists m.issues indexes in the order the search returned
// them, sorted by the sort mode. m.issues itself nests children under their
// parent, which would pull an epic's stories together instead of keeping
// Jira's rank order inside a sprint. Issues the search did not return go last.
func (m Model) backlogIssueOrder() []int {
	ranked := append([]jira.Issue(nil), m.issues...)
	sort.SliceStable(ranked, func(left, right int) bool {
		leftRank, leftOK := m.issueRank[ranked[left].Key]
		rightRank, rightOK := m.issueRank[ranked[right].Key]
		if leftOK != rightOK {
			return leftOK
		}
		return leftOK && leftRank < rightRank
	})
	sortIssueGroup(ranked, m.sort)
	indexByKey := make(map[string]int, len(m.issues))
	for index, issue := range m.issues {
		indexByKey[issue.Key] = index
	}
	order := make([]int, 0, len(ranked))
	for _, issue := range ranked {
		order = append(order, indexByKey[issue.Key])
	}
	return order
}

func (m Model) backlogSectionCollapsed(key string) bool {
	return m.backlogCollapsed != nil && m.backlogCollapsed[key]
}

func (m Model) backlogRenderLines(layout browserLayout) []issueRenderLine {
	columns := m.backlogColumns(layout)
	var lines []issueRenderLine
	for sectionIndex, section := range m.backlogSections() {
		if sectionIndex > 0 {
			lines = append(lines, issueRenderLine{issueIndex: -1})
		}
		collapsed := m.backlogSectionCollapsed(section.key)
		headerIndex := -1
		// A collapsed section has no rows to land on, so its header stands in
		// for its first visible issue to keep it reachable from the keyboard.
		if collapsed && len(section.visible) > 0 {
			headerIndex = section.visible[0]
		}
		lines = append(lines, issueRenderLine{
			text:       m.backlogSectionHeader(section, collapsed, headerIndex >= 0 && headerIndex == m.selected, columns.width),
			issueIndex: headerIndex,
		})
		if !section.backlog && strings.EqualFold(section.sprint.State, "active") && section.sprint.Goal != "" && !collapsed {
			lines = append(lines, issueRenderLine{
				text:       m.theme.Muted.Render("    " + truncate(singleLine(section.sprint.Goal), max(12, columns.width-4))),
				issueIndex: -1,
			})
		}
		if collapsed {
			continue
		}
		if len(section.visible) == 0 {
			lines = append(lines, issueRenderLine{
				text:       m.theme.Muted.Render("    " + backlogEmptySectionNote(section)),
				issueIndex: -1,
			})
			continue
		}
		for _, index := range section.visible {
			lines = append(lines, issueRenderLine{
				text:       m.renderBacklogRow(m.issues[index], index == m.selected, columns),
				issueIndex: index,
			})
		}
	}
	return lines
}

func backlogEmptySectionNote(section backlogSection) string {
	if len(section.issues) > 0 {
		return "Nothing matches the filter."
	}
	return "No backlog issues in this view."
}

func (m Model) backlogSectionHeader(section backlogSection, collapsed bool, selected bool, width int) string {
	marker := m.issueSymbols().Expanded
	if collapsed {
		marker = m.issueSymbols().Collapsed
	}
	cursor := " "
	if selected {
		cursor = "➜"
	}
	name := "Backlog"
	var parts []string
	if !section.backlog {
		name = displayValue(section.sprint.Name, "Sprint")
		if dates := sprintDateRange(section.sprint); dates != "" {
			parts = append(parts, m.theme.Muted.Render(dates))
		}
		if strings.EqualFold(section.sprint.State, "active") {
			parts = append(parts, m.theme.Success.Render("active"))
		} else {
			parts = append(parts, m.theme.Muted.Render("planned"))
		}
	}
	parts = append(parts, m.theme.Muted.Render(m.backlogSectionCount(section)))
	if points, ok := m.backlogSectionPoints(section); ok {
		parts = append(parts, m.theme.Muted.Render(points+" pts"))
	}
	title := m.theme.PaneTitle.Render(truncate(name, max(12, width/2)))
	line := cursor + " " + marker + " " + title
	for _, part := range parts {
		candidate := line + "  " + part
		if lipgloss.Width(candidate) > width {
			break
		}
		line = candidate
	}
	if selected {
		return m.theme.Selected.Render(line)
	}
	return line
}

func (m Model) backlogSectionCount(section backlogSection) string {
	total := len(section.issues)
	var count string
	switch {
	case m.backlogFilters.active() || m.statusFilter == issueStatusFilterActive:
		count = fmt.Sprintf("%d of %d visible", len(section.visible), total)
	case total == 1:
		count = "1 issue"
	default:
		count = fmt.Sprintf("%d issues", total)
	}
	if note := m.backlogCapNote(); note != "" {
		count += " (" + note + ")"
	}
	return count
}

func (m Model) backlogCapNote() string {
	if m.issuesCappedAt <= 0 {
		return ""
	}
	return fmt.Sprintf("showing first %d", m.issuesCappedAt)
}

func (m Model) backlogSectionPoints(section backlogSection) (string, bool) {
	total := 0.0
	found := false
	for _, index := range section.visible {
		if points := m.issues[index].StoryPoints; points != nil {
			total += *points
			found = true
		}
	}
	if !found {
		return "", false
	}
	return formatStoryPoints(total), true
}

func formatStoryPoints(points float64) string {
	return strconv.FormatFloat(points, 'f', -1, 64)
}

func sprintDateRange(sprint jira.Sprint) string {
	format := func(value time.Time) string {
		return value.Local().Format("2 Jan")
	}
	switch {
	case !sprint.StartDate.IsZero() && !sprint.EndDate.IsZero():
		return format(sprint.StartDate) + " – " + format(sprint.EndDate)
	case !sprint.StartDate.IsZero():
		return "from " + format(sprint.StartDate)
	case !sprint.EndDate.IsZero():
		return "until " + format(sprint.EndDate)
	default:
		return ""
	}
}

type backlogColumns struct {
	issueListColumns
	epicWidth   int
	pointsWidth int
}

func (m Model) backlogColumns(layout browserLayout) backlogColumns {
	columns := backlogColumns{issueListColumns: m.issueListColumns(layout)}
	if layout.listWidth >= 120 {
		columns.epicWidth = backlogEpicWidth
	}
	if layout.listWidth >= 90 {
		columns.pointsWidth = backlogPointsWidth
	}
	return columns
}

type backlogCell struct {
	text  string
	width int
	style lipgloss.Style
}

func (c backlogColumns) metaCells(m Model, issue jira.Issue) []backlogCell {
	var cells []backlogCell
	if c.epicWidth > 0 {
		cells = append(cells, backlogCell{text: strings.TrimSpace(issue.ParentSummary), width: c.epicWidth, style: m.theme.Selected})
	}
	cells = append(cells, backlogCell{text: displayValue(issue.Status, "Unknown"), width: c.statusWidth, style: statusStyle(m.theme, issue.Status)})
	if c.pointsWidth > 0 {
		points := "-"
		if issue.StoryPoints != nil {
			points = formatStoryPoints(*issue.StoryPoints)
		}
		cells = append(cells, backlogCell{text: points, width: c.pointsWidth, style: m.theme.Muted})
	}
	if c.showPriority {
		cells = append(cells, backlogCell{text: priorityBadge(issue.Priority), width: c.priorityWidth, style: priorityStyle(m.theme, issue.Priority)})
	}
	if c.showAssignee {
		cells = append(cells, backlogCell{text: shortName(backlogAssigneeName(issue)), width: c.assigneeWidth, style: m.theme.Muted})
	}
	return cells
}

func renderBacklogCells(cells []backlogCell, styled bool) string {
	parts := make([]string, 0, len(cells))
	for _, cell := range cells {
		text := padRight(truncate(cell.text, cell.width), cell.width)
		if styled {
			text = cell.style.Render(text)
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " ")
}

func (m Model) backlogColumnHeader(layout browserLayout) string {
	columns := m.backlogColumns(layout)
	var cells []backlogCell
	if columns.epicWidth > 0 {
		cells = append(cells, backlogCell{text: "EPIC", width: columns.epicWidth})
	}
	cells = append(cells, backlogCell{text: "STATUS", width: columns.statusWidth})
	if columns.pointsWidth > 0 {
		cells = append(cells, backlogCell{text: "PTS", width: columns.pointsWidth})
	}
	if columns.showPriority {
		cells = append(cells, backlogCell{text: "PRI", width: columns.priorityWidth})
	}
	if columns.showAssignee {
		cells = append(cells, backlogCell{text: "OWNER", width: columns.assigneeWidth})
	}
	left := fmt.Sprintf("%s %s %-*s  %s", strings.Repeat(" ", columns.gutterWidth), padRight("T", columns.typeWidth), columns.keyWidth, "KEY", "SUMMARY")
	right := renderBacklogCells(cells, false)
	spacer := max(1, columns.width-lipgloss.Width(left)-lipgloss.Width(right))
	return m.theme.Muted.Render(left + strings.Repeat(" ", spacer) + right)
}

func (m Model) renderBacklogRow(issue jira.Issue, selected bool, columns backlogColumns) string {
	cursor := " "
	if selected {
		cursor = "➜"
	}
	gutter := padRight(cursor, columns.gutterWidth)
	kind := fitRight(m.issueKindSymbol(issue), columns.typeWidth)
	keyText := padRight(truncate(issue.Key, columns.keyWidth), columns.keyWidth)
	done := issue.StatusDone || terminalIssueStatus(issue.Status)
	keyStyle := m.theme.Key
	summaryStyle := m.theme.Text
	if done {
		keyStyle = m.theme.Muted.Strikethrough(true)
		summaryStyle = m.theme.Muted
	}
	cells := columns.metaCells(m, issue)
	rightPlain := renderBacklogCells(cells, false)
	leftPlain := gutter + " " + kind + " " + keyText + "  "
	summaryWidth := max(12, columns.width-lipgloss.Width(leftPlain)-lipgloss.Width(rightPlain)-1)
	summary := truncate(displayValue(issue.Summary, "(no summary)"), summaryWidth)
	left := m.theme.Muted.Render(gutter) + " " + m.issueKindStyle(issue).Render(kind) + " " + keyStyle.Render(keyText) + "  " + summaryStyle.Render(summary)
	spacer := max(1, columns.width-lipgloss.Width(left)-lipgloss.Width(rightPlain))
	line := left + strings.Repeat(" ", spacer) + renderBacklogCells(cells, true)
	if selected {
		return m.theme.Selected.Render(line)
	}
	return line
}

func (m Model) backlogFilterBar(width int) string {
	parts := []string{
		m.theme.Muted.Render("Filters"),
		m.issueListChip("@ Assignee", backlogFilterSummary(m.backlogFilters.assignees), len(m.backlogFilters.assignees) > 0),
		m.issueListChip("# Label", backlogFilterSummary(m.backlogFilters.labels), len(m.backlogFilters.labels) > 0),
		m.theme.Muted.Render("F clear  Z collapse sprint"),
	}
	for len(parts) > 0 {
		line := strings.Join(parts, m.theme.Muted.Render("  "))
		if lipgloss.Width(line) <= width {
			return line
		}
		parts = parts[:len(parts)-1]
	}
	return ""
}

func backlogFilterSummary(values map[string]bool) string {
	if len(values) == 0 {
		return "All"
	}
	names := sortedBacklogValues(values)
	if len(names) == 1 {
		return truncate(names[0], 24)
	}
	return fmt.Sprintf("%s +%d", truncate(names[0], 20), len(names)-1)
}

func sortedBacklogValues(values map[string]bool) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Slice(names, func(left, right int) bool {
		return strings.ToLower(names[left]) < strings.ToLower(names[right])
	})
	return names
}

// backlogListRows is how many viewport rows the Backlog layout has after its
// filter bar and any open filter picker take their lines.
func (m Model) backlogListRows(layout browserLayout) int {
	rows := layout.rows - 1
	if m.backlogPicker.open {
		rows -= lipgloss.Height(m.renderBacklogFilterPicker(layout)) + 1
	}
	return max(1, rows)
}

func (m Model) renderIssueBacklog(layout browserLayout) string {
	lines := m.backlogRenderLines(layout)
	rows := issueRenderRows(lines)
	rowCount := m.backlogListRows(layout)
	start := clamp(m.offset, 0, max(0, len(rows)-rowCount))
	end := min(len(rows), start+rowCount)
	vp := viewport.New(
		viewport.WithWidth(max(1, layout.listWidth-4)),
		viewport.WithHeight(max(1, rowCount)),
	)
	vp.SoftWrap = false
	vp.FillHeight = false
	vp.SetContent(strings.Join(rows, "\n"))
	vp.SetYOffset(start)

	visibleCount := len(m.currentVisibleIssueIndexes(layout))
	title := m.issueListTitle(visibleCount, rowCount, start, end)
	if note := m.backlogCapNote(); note != "" {
		title += "  " + note
	}
	content := m.issueListTitleLine(title, layout) + "\n" + m.backlogFilterBar(max(20, layout.listWidth-4))
	if m.backlogPicker.open {
		content += "\n" + m.renderBacklogFilterPicker(layout)
	}
	content += "\n" + m.backlogColumnHeader(layout) + "\n" + strings.TrimRight(vp.View(), "\n ")
	if len(rows) > rowCount {
		content += "\n" + m.theme.Muted.Render(m.pageIndicator(start, end, len(rows)))
	}
	return m.theme.ActivePane.Width(layout.listWidth).Render(content)
}

func (m Model) backlogFilterOptions(kind backlogFilterKind) []string {
	seen := make(map[string]bool)
	var options []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		options = append(options, value)
	}
	hasUnassigned := false
	for _, issue := range m.issues {
		if !backlogListsIssue(issue) {
			continue
		}
		if kind == backlogFilterLabel {
			for _, label := range issue.Labels {
				add(label)
			}
			continue
		}
		name := backlogAssigneeName(issue)
		if name == backlogUnassignedLabel {
			hasUnassigned = true
			continue
		}
		add(name)
	}
	for value := range m.backlogFilters.values(kind) {
		if value == backlogUnassignedLabel {
			continue
		}
		add(value)
	}
	sort.Slice(options, func(left, right int) bool {
		return strings.ToLower(options[left]) < strings.ToLower(options[right])
	})
	if kind == backlogFilterAssignee && (hasUnassigned || m.backlogFilters.assignees[backlogUnassignedLabel]) {
		options = append(options, backlogUnassignedLabel)
	}
	return options
}

func backlogFilterKindLabel(kind backlogFilterKind) string {
	if kind == backlogFilterLabel {
		return "label"
	}
	return "assignee"
}

func (m Model) renderBacklogFilterPicker(layout browserLayout) string {
	width := max(24, min(56, layout.listWidth-8))
	kind := m.backlogPicker.kind
	lines := []string{m.theme.PaneTitle.Render("Filter by " + backlogFilterKindLabel(kind))}
	options := m.backlogFilterOptions(kind)
	if len(options) == 0 {
		lines = append(lines, m.theme.Muted.Render("No "+backlogFilterKindLabel(kind)+"s on loaded issues."))
	} else {
		selected := m.backlogFilters.values(kind)
		choices := make([]choiceListOption, 0, len(options))
		for _, option := range options {
			check := "[ ] "
			if selected[option] {
				check = "[x] "
			}
			choices = append(choices, choiceListOption{Label: check + option})
		}
		lines = append(lines, m.renderChoiceList(choices, m.backlogPicker.cursor, width-4, min(len(options), backlogPickerMaxRows))...)
	}
	lines = append(lines, m.theme.Muted.Render("space toggle  esc close"))
	return m.theme.Panel.Width(width).Render(strings.Join(lines, "\n"))
}

func (m *Model) requireBacklogLayout() bool {
	if m.issueLayout == issueLayoutBacklog {
		return true
	}
	m.detailNotice = "Backlog filters and sprint sections work in the Backlog layout. Press L to switch layouts."
	return false
}

func (m Model) openBacklogFilterPicker(kind backlogFilterKind) (Model, tea.Cmd) {
	if !m.requireBacklogLayout() {
		return m, nil
	}
	m.backlogPicker = backlogPickerState{open: true, kind: kind}
	m.ensureSelectionVisible(m.currentLayoutRows())
	return m, nil
}

func (m Model) updateBacklogFilterPicker(msg tea.KeyMsg) (Model, tea.Cmd) {
	kind := m.backlogPicker.kind
	options := m.backlogFilterOptions(kind)
	switch msg.String() {
	case "ctrl+c":
		m.workers.Stop()
		return m, tea.Quit
	case "esc", "q":
		m.backlogPicker = backlogPickerState{}
		m.ensureSelectionVisible(m.currentLayoutRows())
	case "j", "down":
		m.backlogPicker.cursor = clamp(m.backlogPicker.cursor+1, 0, max(0, len(options)-1))
	case "k", "up":
		m.backlogPicker.cursor = clamp(m.backlogPicker.cursor-1, 0, max(0, len(options)-1))
	case "space", " ", "enter", "x":
		if len(options) == 0 {
			return m, nil
		}
		value := options[clamp(m.backlogPicker.cursor, 0, len(options)-1)]
		m.backlogFilters.toggle(kind, value)
		m.afterBacklogFilterChange()
	case "@":
		m.backlogPicker = backlogPickerState{open: true, kind: backlogFilterAssignee}
	case "#":
		m.backlogPicker = backlogPickerState{open: true, kind: backlogFilterLabel}
	case "F":
		m.clearBacklogFilters()
	}
	return m, nil
}

func (m *Model) afterBacklogFilterChange() {
	m.repairStatusFilterSelection()
	m.ensureSelectionVisible(m.currentLayoutRows())
}

func (m *Model) clearBacklogFilters() {
	if !m.backlogFilters.active() {
		m.detailNotice = "No backlog filters to clear."
		return
	}
	m.backlogFilters = backlogFilters{}
	m.detailNotice = "Cleared backlog filters."
	m.afterBacklogFilterChange()
}

func (m *Model) toggleSelectedBacklogSection() {
	if len(m.issues) == 0 || m.selected < 0 || m.selected >= len(m.issues) {
		m.detailNotice = "No issue selected."
		return
	}
	for _, section := range m.backlogSections() {
		if !containsIndex(section.issues, m.selected) {
			continue
		}
		if m.backlogCollapsed == nil {
			m.backlogCollapsed = make(map[string]bool)
		}
		name := "Backlog"
		if !section.backlog {
			name = displayValue(section.sprint.Name, "Sprint")
		}
		if m.backlogCollapsed[section.key] {
			delete(m.backlogCollapsed, section.key)
			m.detailNotice = "Expanded " + name + "."
		} else {
			m.backlogCollapsed[section.key] = true
			m.detailNotice = "Collapsed " + name + "."
			if len(section.visible) > 0 {
				m.selected = section.visible[0]
			}
		}
		m.ensureSelectionVisible(m.currentLayoutRows())
		return
	}
}

func containsIndex(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
