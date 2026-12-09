package tui

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/lipgloss"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/worker"
)

const (
	defaultSprintLengthDays    = 14
	sprintPlanMaxSprints       = 6
	sprintPlanAssigneeRowLimit = 8
)

// sprintPlanningState holds the Planning layout's sprint capacity data and the sprint action
// dialog. Sprint writes never leave this state without passing the review stage.
type sprintPlanningState struct {
	sprintCapacityPoints  float64
	plannedSprintID       int
	sprintPlanBoardID     int
	sprintPlanIssues      map[int][]jira.SprintIssue
	sprintPlanPointsField jira.EstimationField
	sprintPlanFieldKnown  bool
	sprintPlanLoading     bool
	sprintPlanErr         error
	activeSprintPlanReqID int

	sprintActionOpen        bool
	sprintActionStage       sprintActionStage
	sprintActionMenuIndex   int
	sprintActionKind        worker.SprintAction
	sprintActionSprint      jira.Sprint
	sprintActionField       int
	sprintActionInputs      []sprintActionInput
	sprintActionDestination worker.SprintMoveDestination
	sprintActionPending     *worker.SprintWriteRequest
	sprintActionSubmitting  bool
	sprintActionErr         error
	sprintActionPartial     *worker.SprintWriteResult
	activeSprintWriteReqID  int
}

// WithSprintCapacity sets the configured story point capacity per sprint. Zero disables the
// capacity comparison and the Planning layout shows totals only.
func WithSprintCapacity(points float64) Option {
	return func(m *Model) {
		if points > 0 && !math.IsInf(points, 0) && !math.IsNaN(points) {
			m.sprintCapacityPoints = points
		}
	}
}

type sprintAssigneeLoad struct {
	Name       string
	Points     float64
	Issues     int
	Incomplete int
}

type sprintPlanTotals struct {
	Loaded           bool
	Issues           int
	Done             int
	Incomplete       int
	Points           float64
	DonePoints       float64
	IncompletePoints float64
	Unestimated      int
	Subtasks         int
	IncompleteKeys   []string
	Assignees        []sprintAssigneeLoad
}

// sprintPlanningBoardID is the board sprint planning and sprint actions are scoped to:
// queries.default_board_id when configured, otherwise the first discovered project board.
func (m Model) sprintPlanningBoardID() int {
	if m.defaultBoardID > 0 {
		return m.defaultBoardID
	}
	if len(m.planningBoards) > 0 && m.planningBoards[0].ID > 0 {
		return m.planningBoards[0].ID
	}
	return m.planningBoardID
}

// planningOpenSprints lists the planning board's own active sprints first, then future sprints
// in the order Jira returned them (board rank order). Sprints created on other boards are left out.
func (m Model) planningOpenSprints() []jira.Sprint {
	boardID := m.sprintPlanningBoardID()
	if boardID <= 0 {
		return nil
	}
	var active, future []jira.Sprint
	for _, sprint := range m.planningSprints[boardID] {
		if sprint.BoardID != 0 && sprint.BoardID != boardID {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(sprint.State)) {
		case "active":
			active = append(active, sprint)
		case "future":
			future = append(future, sprint)
		}
	}
	return append(active, future...)
}

// plannedSprint is the sprint the Planning layout breaks down by assignee. It defaults to the
// next future sprint because that is the sprint being planned; with none, the active sprint.
func (m Model) plannedSprint() (jira.Sprint, bool) {
	sprints := m.planningOpenSprints()
	if len(sprints) == 0 {
		return jira.Sprint{}, false
	}
	if m.plannedSprintID > 0 {
		for _, sprint := range sprints {
			if sprint.ID == m.plannedSprintID {
				return sprint, true
			}
		}
	}
	if next, ok := firstSprintWithState(sprints, "future"); ok {
		return next, true
	}
	return sprints[0], true
}

func firstSprintWithState(sprints []jira.Sprint, state string) (jira.Sprint, bool) {
	for _, sprint := range sprints {
		if strings.EqualFold(strings.TrimSpace(sprint.State), state) {
			return sprint, true
		}
	}
	return jira.Sprint{}, false
}

func (m *Model) cyclePlannedSprint(delta int) {
	sprints := m.planningOpenSprints()
	if len(sprints) == 0 {
		m.detailNotice = "No active or future sprints loaded for the planning board."
		return
	}
	current, _ := m.plannedSprint()
	index := 0
	for i, sprint := range sprints {
		if sprint.ID == current.ID {
			index = i
			break
		}
	}
	index = (index + delta + len(sprints)) % len(sprints)
	m.plannedSprintID = sprints[index].ID
	m.detailNotice = "Planning " + sprintDisplayName(sprints[index]) + "."
}

func sprintDisplayName(sprint jira.Sprint) string {
	return displayValue(strings.TrimSpace(sprint.Name), fmt.Sprintf("Sprint %d", sprint.ID))
}

// sprintTotals summarizes one sprint's loaded issues. Sub-tasks are excluded from points and
// moves the way Jira boards exclude them: they follow their parent issue.
func (m Model) sprintTotals(sprintID int) sprintPlanTotals {
	issues, ok := m.sprintPlanIssues[sprintID]
	totals := sprintPlanTotals{Loaded: ok}
	if !ok {
		return totals
	}
	loads := map[string]*sprintAssigneeLoad{}
	var order []string
	for _, issue := range issues {
		if issue.Subtask {
			totals.Subtasks++
			continue
		}
		totals.Issues++
		totals.Points += issue.Points
		if !issue.Estimated {
			totals.Unestimated++
		}
		if issue.Done() {
			totals.Done++
			totals.DonePoints += issue.Points
		} else {
			totals.Incomplete++
			totals.IncompletePoints += issue.Points
			totals.IncompleteKeys = append(totals.IncompleteKeys, issue.Key)
		}
		name := strings.TrimSpace(issue.AssigneeName)
		key := strings.TrimSpace(issue.AssigneeID)
		if name == "" {
			name = "Unassigned"
		}
		if key == "" {
			key = "name:" + name
		}
		load, exists := loads[key]
		if !exists {
			load = &sprintAssigneeLoad{Name: name}
			loads[key] = load
			order = append(order, key)
		}
		load.Points += issue.Points
		load.Issues++
		if !issue.Done() {
			load.Incomplete++
		}
	}
	for _, key := range order {
		totals.Assignees = append(totals.Assignees, *loads[key])
	}
	sort.SliceStable(totals.Assignees, func(i, j int) bool {
		left, right := totals.Assignees[i], totals.Assignees[j]
		if (left.Name == "Unassigned") != (right.Name == "Unassigned") {
			return right.Name == "Unassigned"
		}
		if left.Points != right.Points {
			return left.Points > right.Points
		}
		return left.Name < right.Name
	})
	return totals
}

func formatPoints(points float64) string {
	rounded := math.Round(points*10) / 10
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// capacityStatus compares committed points with the configured capacity. Without a capacity it
// returns only the total.
func (m Model) capacityStatus(points float64) (string, bool) {
	if m.sprintCapacityPoints <= 0 {
		return formatPoints(points) + " pts", false
	}
	label := formatPoints(points) + " / " + formatPoints(m.sprintCapacityPoints) + " pts"
	if points > m.sprintCapacityPoints {
		return label + "  over by " + formatPoints(points-m.sprintCapacityPoints), true
	}
	return label + "  " + formatPoints(m.sprintCapacityPoints-points) + " left", false
}

// startSprintPlanLoad loads story points for the planning board's open sprints in a background
// worker. Without force it skips the request when every open sprint is already loaded. A newer
// request supersedes an in-flight one; the stale result is ignored by request ID.
func (m Model) startSprintPlanLoad(force bool) (Model, tea.Cmd) {
	boardID := m.sprintPlanningBoardID()
	sprints := m.planningOpenSprints()
	if boardID <= 0 || len(sprints) == 0 {
		return m, nil
	}
	if len(sprints) > sprintPlanMaxSprints {
		sprints = sprints[:sprintPlanMaxSprints]
	}
	if m.sprintPlanBoardID != boardID {
		m.sprintPlanFieldKnown = false
		m.sprintPlanPointsField = jira.EstimationField{}
		m.sprintPlanIssues = nil
		m.sprintPlanBoardID = boardID
	}
	if !force && (m.sprintPlanLoading || m.sprintPlanLoadedFor(sprints)) {
		return m, nil
	}
	m.nextRequestID++
	m.activeSprintPlanReqID = m.nextRequestID
	m.sprintPlanLoading = true
	m.sprintPlanErr = nil
	return m, m.submitSprintPlanning(m.activeSprintPlanReqID, boardID, sprints)
}

func (m Model) submitSprintPlanning(requestID int, boardID int, sprints []jira.Sprint) tea.Cmd {
	timeout := m.requestTimeout
	if timeout > 0 {
		timeout *= time.Duration(len(sprints) + 2)
	}
	request := worker.Request{
		ID:       requestID,
		Kind:     worker.KindGetSprintPlanning,
		Timeout:  timeout,
		Priority: worker.PriorityBackground,
		GetSprintPlanning: &worker.GetSprintPlanningRequest{
			BoardID:          boardID,
			Sprints:          append([]jira.Sprint(nil), sprints...),
			PointsField:      m.sprintPlanPointsField,
			PointsFieldKnown: m.sprintPlanFieldKnown,
		},
	}
	return func() tea.Msg {
		if err := m.workers.Submit(request); err != nil {
			return workerResultMsg{result: worker.Result{ID: requestID, Kind: worker.KindGetSprintPlanning, Err: err}}
		}
		return workSubmittedMsg{kind: worker.KindGetSprintPlanning, id: requestID, key: strconv.Itoa(boardID)}
	}
}

func (m Model) sprintPlanLoadedFor(sprints []jira.Sprint) bool {
	for _, sprint := range sprints {
		if _, ok := m.sprintPlanIssues[sprint.ID]; !ok {
			return false
		}
	}
	return true
}

func (m Model) handleSprintPlanningResult(result worker.Result) (Model, tea.Cmd) {
	if result.ID != m.activeSprintPlanReqID {
		return m, nil
	}
	m.sprintPlanLoading = false
	if result.Err != nil {
		m.sprintPlanErr = result.Err
		return m, nil
	}
	if result.GetSprintPlanning == nil {
		m.sprintPlanErr = worker.ErrInvalidRequest
		return m, nil
	}
	planning := result.GetSprintPlanning
	m.sprintPlanErr = nil
	m.sprintPlanBoardID = planning.BoardID
	m.sprintPlanPointsField = planning.PointsField
	m.sprintPlanFieldKnown = true
	m.sprintPlanIssues = planning.Issues
	return m, nil
}

func (m Model) renderSprintPlanRows(width int) []string {
	boardID := m.sprintPlanningBoardID()
	if boardID <= 0 {
		return nil
	}
	sprints := m.planningOpenSprints()
	fieldLabel := "Story points"
	if m.sprintPlanFieldKnown {
		if m.sprintPlanPointsField.ID == "" {
			fieldLabel = "no story point field; counts only"
		} else {
			fieldLabel = displayValue(m.sprintPlanPointsField.Name, m.sprintPlanPointsField.ID)
		}
	}
	help := "< > sprint  S sprint actions"
	if m.defaultBoardID <= 0 {
		help = "< > sprint  set Default Board ID for sprint actions"
	}
	lines := []string{"", m.detailSectionHeader("sprint-plan", fmt.Sprintf("Sprint plan  board %d", boardID), help, width)}
	if len(sprints) == 0 {
		if m.planningSprintsLoading {
			return append(lines, m.theme.Muted.Render("  Loading sprints."))
		}
		return append(lines, m.detailEmptyState("No active or future sprints on this board.", width))
	}
	planned, _ := m.plannedSprint()
	rows := make([][]string, 0, len(sprints))
	var overRows []int
	for index, sprint := range sprints {
		marker := " "
		if sprint.ID == planned.ID {
			marker = ">"
		}
		totals := m.sprintTotals(sprint.ID)
		points := "-"
		issues := "-"
		if totals.Loaded {
			status, over := m.capacityStatus(totals.Points)
			points = status
			if over {
				overRows = append(overRows, index)
			}
			issues = fmt.Sprintf("%d", totals.Issues)
			if totals.Unestimated > 0 && m.sprintPlanPointsField.ID != "" {
				issues += fmt.Sprintf(" (%d unest.)", totals.Unestimated)
			}
		} else if m.sprintPlanLoading {
			points = "loading"
		}
		rows = append(rows, []string{
			marker,
			truncate(sprintDisplayName(sprint), 34),
			strings.ToLower(displayValue(sprint.State, "-")),
			points,
			issues,
			truncate(displayValue(strings.TrimSpace(sprint.Goal), "-"), max(16, width-80)),
		})
	}
	style := func(row, col int) lipgloss.Style {
		if row >= 0 && row < len(sprints) && sprints[row].ID == planned.ID && col <= 1 {
			return m.theme.Selected
		}
		for _, over := range overRows {
			if over == row && col == 3 {
				return m.theme.Warning
			}
		}
		if col == 2 || col == 5 {
			return m.theme.Muted
		}
		return m.theme.Text
	}
	lines = append(lines, m.theme.Muted.Render("  Estimates: "+fieldLabel))
	lines = append(lines, m.detailTable(0, []string{"", "SPRINT", "STATE", "COMMITTED", "ISSUES", "GOAL"}, rows, style))
	if m.sprintPlanErr != nil {
		lines = append(lines, m.theme.Error.Render(truncate("Sprint points failed: "+sprintErrorMessage(m.sprintPlanErr, boardID), width)))
	}
	lines = append(lines, m.renderPlannedSprintBreakdown(planned, width)...)
	return lines
}

func (m Model) renderPlannedSprintBreakdown(sprint jira.Sprint, width int) []string {
	totals := m.sprintTotals(sprint.ID)
	if !totals.Loaded {
		return nil
	}
	status, over := m.capacityStatus(totals.Points)
	heading := "Planning " + sprintDisplayName(sprint) + ": " + status
	headingStyle := m.theme.PaneTitle
	if over {
		heading += "  over capacity"
		headingStyle = m.theme.Warning
	}
	lines := []string{headingStyle.Render(truncate(heading, width))}
	if len(totals.Assignees) == 0 {
		return append(lines, m.detailEmptyState("No issues in this sprint yet.", width))
	}
	rows := make([][]string, 0, len(totals.Assignees))
	for index, load := range totals.Assignees {
		if index >= sprintPlanAssigneeRowLimit {
			rows = append(rows, []string{fmt.Sprintf("+%d more", len(totals.Assignees)-index), "", "", ""})
			break
		}
		rows = append(rows, []string{truncate(load.Name, 28), formatPoints(load.Points), fmt.Sprintf("%d", load.Issues), fmt.Sprintf("%d", load.Incomplete)})
	}
	lines = append(lines, m.detailTable(0, []string{"ASSIGNEE", "POINTS", "ISSUES", "OPEN"}, rows, nil))
	return lines
}

// startPlanningLayoutLoads runs when the user switches to the Planning layout: it loads boards
// and sprints if needed and story points for the planning board's open sprints.
func (m Model) startPlanningLayoutLoads() (Model, tea.Cmd) {
	var cmds []tea.Cmd
	if next, cmd := m.startPlanningMetadataLoad(); cmd != nil {
		m = next
		cmds = append(cmds, cmd)
	}
	if next, cmd := m.startSprintPlanLoad(false); cmd != nil {
		m = next
		cmds = append(cmds, cmd)
	}
	if len(cmds) == 0 {
		return m, nil
	}
	return m, tea.Batch(cmds...)
}
