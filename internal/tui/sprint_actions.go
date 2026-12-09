package tui

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/jira"
	"github.com/jcharette/jira-tui/internal/worker"
)

type sprintActionStage int

const (
	sprintActionStageMenu sprintActionStage = iota
	sprintActionStageForm
	sprintActionStageReview
)

const sprintDateLayout = "2006-01-02 15:04"

const (
	sprintStartNameField = iota
	sprintStartBeginField
	sprintStartEndField
	sprintStartGoalField
)

type sprintActionInput struct {
	Label string
	Input textinput.Model
}

type sprintActionMenuItem struct {
	Action worker.SprintAction
	Sprint jira.Sprint
	Label  string
	Detail string
}

// openSprintActions opens the sprint action dialog for the Planning layout. Actions are scoped
// to queries.default_board_id so a write can never land on an unintended board.
func (m Model) openSprintActions() Model {
	if m.defaultBoardID <= 0 {
		m.detailNotice = "Set Default Board ID in jira config to close, start, or edit sprints from the app."
		return m
	}
	if len(m.planningOpenSprints()) == 0 {
		if m.planningBoardsLoading || m.planningSprintsLoading {
			m.detailNotice = "Sprints for board " + fmt.Sprint(m.defaultBoardID) + " are still loading."
			return m
		}
		m.detailNotice = fmt.Sprintf("No active or future sprints loaded for board %d.", m.defaultBoardID)
		return m
	}
	m.resetSprintActions()
	m.sprintActionOpen = true
	m.sprintActionStage = sprintActionStageMenu
	m.detailNotice = ""
	return m
}

func (m *Model) resetSprintActions() {
	m.sprintActionOpen = false
	m.sprintActionStage = sprintActionStageMenu
	m.sprintActionMenuIndex = 0
	m.sprintActionKind = ""
	m.sprintActionSprint = jira.Sprint{}
	m.sprintActionField = 0
	m.sprintActionInputs = nil
	m.sprintActionDestination = ""
	m.sprintActionPending = nil
	m.sprintActionSubmitting = false
	m.sprintActionErr = nil
	m.sprintActionPartial = nil
}

// sprintActionMenu offers closing the active sprint, starting the sprint being planned (or the
// next future sprint), and editing the planned sprint's goal.
func (m Model) sprintActionMenu() []sprintActionMenuItem {
	sprints := m.planningOpenSprints()
	var items []sprintActionMenuItem
	for _, sprint := range sprints {
		if !strings.EqualFold(sprint.State, "active") {
			continue
		}
		detail := "move incomplete issues, then close"
		if totals := m.sprintTotals(sprint.ID); totals.Loaded {
			detail = fmt.Sprintf("%d incomplete of %d issues", totals.Incomplete, totals.Issues)
		}
		items = append(items, sprintActionMenuItem{Action: worker.SprintActionClose, Sprint: sprint, Label: "Close " + sprintDisplayName(sprint), Detail: detail})
	}
	planned, ok := m.plannedSprint()
	startTarget := planned
	if !ok || !strings.EqualFold(planned.State, "future") {
		startTarget, ok = firstSprintWithState(sprints, "future")
	}
	if ok && strings.EqualFold(startTarget.State, "future") {
		items = append(items, sprintActionMenuItem{Action: worker.SprintActionStart, Sprint: startTarget, Label: "Start " + sprintDisplayName(startTarget), Detail: "set name, dates, and goal"})
	}
	if planned, ok := m.plannedSprint(); ok {
		items = append(items, sprintActionMenuItem{Action: worker.SprintActionGoal, Sprint: planned, Label: "Edit goal of " + sprintDisplayName(planned), Detail: truncate(displayValue(strings.TrimSpace(planned.Goal), "no goal yet"), 40)})
	}
	return items
}

func (m Model) nextFutureSprint(excludeID int) (jira.Sprint, bool) {
	for _, sprint := range m.planningOpenSprints() {
		if sprint.ID != excludeID && strings.EqualFold(sprint.State, "future") {
			return sprint, true
		}
	}
	return jira.Sprint{}, false
}

// usualSprintLength infers the board's sprint length from sprints that have both dates,
// preferring the active sprint, and falls back to two weeks.
func (m Model) usualSprintLength() time.Duration {
	for _, sprint := range m.planningOpenSprints() {
		if sprint.StartDate.IsZero() || sprint.EndDate.IsZero() || !sprint.EndDate.After(sprint.StartDate) {
			continue
		}
		days := int(math.Round(sprint.EndDate.Sub(sprint.StartDate).Hours() / 24))
		if days >= 1 && days <= 60 {
			return time.Duration(days) * 24 * time.Hour
		}
	}
	return defaultSprintLengthDays * 24 * time.Hour
}

func newSprintActionInput(label, value, placeholder string, limit int) sprintActionInput {
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = placeholder
	input.CharLimit = limit
	input.SetValue(value)
	input.SetWidth(48)
	return sprintActionInput{Label: label, Input: input}
}

func (m Model) beginSprintActionForm(item sprintActionMenuItem) (Model, tea.Cmd) {
	m.sprintActionKind = item.Action
	m.sprintActionSprint = item.Sprint
	m.sprintActionStage = sprintActionStageForm
	m.sprintActionField = 0
	m.sprintActionErr = nil
	m.sprintActionPartial = nil
	m.sprintActionPending = nil
	m.sprintActionInputs = nil
	switch item.Action {
	case worker.SprintActionClose:
		m.sprintActionDestination = worker.SprintMoveToBacklog
		if _, ok := m.nextFutureSprint(item.Sprint.ID); ok {
			m.sprintActionDestination = worker.SprintMoveToNextSprint
		}
		issues := make(map[int][]jira.SprintIssue, len(m.sprintPlanIssues))
		for id, list := range m.sprintPlanIssues {
			if id != item.Sprint.ID {
				issues[id] = list
			}
		}
		m.sprintPlanIssues = issues
		return m.startSprintPlanLoad(true)
	case worker.SprintActionStart:
		start := m.currentTime().Truncate(time.Minute)
		if item.Sprint.StartDate.After(start) {
			start = item.Sprint.StartDate.Local()
		}
		end := start.Add(m.usualSprintLength())
		if item.Sprint.EndDate.After(start) && !item.Sprint.StartDate.IsZero() {
			end = item.Sprint.EndDate.Local()
		}
		m.sprintActionInputs = []sprintActionInput{
			newSprintActionInput("Name", item.Sprint.Name, "Sprint name", 120),
			newSprintActionInput("Start", start.Local().Format(sprintDateLayout), "YYYY-MM-DD HH:MM", 16),
			newSprintActionInput("End", end.Local().Format(sprintDateLayout), "YYYY-MM-DD HH:MM", 16),
			newSprintActionInput("Goal", item.Sprint.Goal, "What should this sprint deliver?", 500),
		}
	case worker.SprintActionGoal:
		m.sprintActionInputs = []sprintActionInput{
			newSprintActionInput("Goal", item.Sprint.Goal, "What should this sprint deliver?", 500),
		}
	}
	m.focusSprintActionField(0)
	return m, nil
}

func (m Model) sprintActionTyping() bool {
	return m.sprintActionOpen && m.sprintActionStage == sprintActionStageForm && len(m.sprintActionInputs) > 0
}

func (m *Model) focusSprintActionField(index int) {
	if len(m.sprintActionInputs) == 0 {
		m.sprintActionField = 0
		return
	}
	inputs := append([]sprintActionInput(nil), m.sprintActionInputs...)
	index = (index%len(inputs) + len(inputs)) % len(inputs)
	for i := range inputs {
		if i == index {
			inputs[i].Input.Focus()
		} else {
			inputs[i].Input.Blur()
		}
	}
	m.sprintActionInputs = inputs
	m.sprintActionField = index
}

func (m Model) sprintActionInputValue(index int) string {
	if index < 0 || index >= len(m.sprintActionInputs) {
		return ""
	}
	return strings.TrimSpace(m.sprintActionInputs[index].Input.Value())
}

// buildSprintWriteRequest turns the form into the exact write the review screen will show.
func (m Model) buildSprintWriteRequest() (*worker.SprintWriteRequest, error) {
	request := &worker.SprintWriteRequest{
		Action:  m.sprintActionKind,
		BoardID: m.defaultBoardID,
		Sprint:  m.sprintActionSprint,
	}
	switch m.sprintActionKind {
	case worker.SprintActionClose:
		totals := m.sprintTotals(m.sprintActionSprint.ID)
		if !totals.Loaded {
			if m.sprintPlanErr != nil {
				return nil, fmt.Errorf("sprint issues failed to load: %s", sprintErrorMessage(m.sprintPlanErr, m.defaultBoardID))
			}
			return nil, errors.New("sprint issues are still loading")
		}
		request.IncompleteIssueKeys = append([]string(nil), totals.IncompleteKeys...)
		request.Destination = m.sprintActionDestination
		if len(request.IncompleteIssueKeys) > 0 && request.Destination == worker.SprintMoveToNextSprint {
			next, ok := m.nextFutureSprint(m.sprintActionSprint.ID)
			if !ok {
				return nil, errors.New("no future sprint to move incomplete issues into; choose Backlog")
			}
			request.DestinationSprint = next
		}
	case worker.SprintActionStart:
		name := m.sprintActionInputValue(sprintStartNameField)
		if name == "" {
			return nil, errors.New("sprint name is required")
		}
		start, err := time.ParseInLocation(sprintDateLayout, m.sprintActionInputValue(sprintStartBeginField), time.Local)
		if err != nil {
			return nil, errors.New("start must look like 2026-09-14 09:00")
		}
		end, err := time.ParseInLocation(sprintDateLayout, m.sprintActionInputValue(sprintStartEndField), time.Local)
		if err != nil {
			return nil, errors.New("end must look like 2026-09-28 09:00")
		}
		if !end.After(start) {
			return nil, errors.New("end must be after start")
		}
		request.Start = jira.StartSprintRequest{Name: name, Goal: m.sprintActionInputValue(sprintStartGoalField), StartDate: start, EndDate: end}
	case worker.SprintActionGoal:
		request.Goal = m.sprintActionInputValue(0)
	default:
		return nil, errors.New("choose a sprint action")
	}
	return request, nil
}

func (m Model) updateSprintActions(msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.sprintActionSubmitting {
		if msg.String() == "esc" {
			m.detailNotice = "Sprint write is already in progress."
		}
		return m, nil
	}
	switch m.sprintActionStage {
	case sprintActionStageMenu:
		items := m.sprintActionMenu()
		switch msg.String() {
		case "esc":
			m.resetSprintActions()
			return m, nil
		case "j", "down":
			m.sprintActionMenuIndex = clamp(m.sprintActionMenuIndex+1, 0, max(0, len(items)-1))
		case "k", "up":
			m.sprintActionMenuIndex = clamp(m.sprintActionMenuIndex-1, 0, max(0, len(items)-1))
		case "enter":
			if len(items) == 0 {
				return m, nil
			}
			return m.beginSprintActionForm(items[clamp(m.sprintActionMenuIndex, 0, len(items)-1)])
		}
		return m, nil
	case sprintActionStageReview:
		switch msg.String() {
		case "y":
			return m.submitSprintWrite()
		case "n":
			m.sprintActionStage = sprintActionStageForm
			m.sprintActionPending = nil
			m.sprintActionErr = nil
			m.focusSprintActionField(m.sprintActionField)
		case "esc":
			return m.closeSprintActionsAfterReview()
		}
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.sprintActionStage = sprintActionStageMenu
		m.sprintActionErr = nil
		return m, nil
	case "enter", submitKey:
		request, err := m.buildSprintWriteRequest()
		if err != nil {
			m.sprintActionErr = err
			return m, nil
		}
		m.sprintActionPending = request
		m.sprintActionErr = nil
		m.sprintActionStage = sprintActionStageReview
		return m, nil
	}
	if m.sprintActionKind == worker.SprintActionClose {
		switch msg.String() {
		case "j", "down", "k", "up", "tab", "shift+tab":
			if _, ok := m.nextFutureSprint(m.sprintActionSprint.ID); ok {
				if m.sprintActionDestination == worker.SprintMoveToNextSprint {
					m.sprintActionDestination = worker.SprintMoveToBacklog
				} else {
					m.sprintActionDestination = worker.SprintMoveToNextSprint
				}
			}
		}
		return m, nil
	}
	switch msg.String() {
	case "tab", "down":
		m.focusSprintActionField(m.sprintActionField + 1)
		return m, nil
	case "shift+tab", "up":
		m.focusSprintActionField(m.sprintActionField - 1)
		return m, nil
	}
	if m.sprintActionField < 0 || m.sprintActionField >= len(m.sprintActionInputs) {
		return m, nil
	}
	inputs := append([]sprintActionInput(nil), m.sprintActionInputs...)
	updated, cmd := inputs[m.sprintActionField].Input.Update(msg)
	inputs[m.sprintActionField].Input = updated
	m.sprintActionInputs = inputs
	m.sprintActionErr = nil
	return m, cmd
}

func (m Model) updateSprintActionsPaste(msg tea.PasteMsg) (Model, tea.Cmd) {
	if m.sprintActionSubmitting || m.sprintActionStage != sprintActionStageForm || m.sprintActionField >= len(m.sprintActionInputs) {
		return m, nil
	}
	inputs := append([]sprintActionInput(nil), m.sprintActionInputs...)
	updated, cmd := inputs[m.sprintActionField].Input.Update(msg)
	inputs[m.sprintActionField].Input = updated
	m.sprintActionInputs = inputs
	return m, cmd
}

// closeSprintActionsAfterReview cancels the dialog. If a failed write already moved issues,
// sprint data is reloaded so the panel does not show stale counts.
func (m Model) closeSprintActionsAfterReview() (Model, tea.Cmd) {
	partial := m.sprintActionPartial != nil && len(m.sprintActionPartial.MovedIssueKeys) > 0
	m.resetSprintActions()
	if partial {
		return m.refreshPlanningAfterSprintWrite()
	}
	return m, nil
}

// submitSprintWrite is the only path that sends a sprint write, and it is reachable only from
// the review stage after the user presses y.
func (m Model) submitSprintWrite() (Model, tea.Cmd) {
	if m.sprintActionStage != sprintActionStageReview || m.sprintActionPending == nil {
		return m, nil
	}
	request := *m.sprintActionPending
	request.IncompleteIssueKeys = append([]string(nil), request.IncompleteIssueKeys...)
	m.nextRequestID++
	m.activeSprintWriteReqID = m.nextRequestID
	m.sprintActionSubmitting = true
	m.sprintActionErr = nil
	m.sprintActionPartial = nil
	requestID := m.activeSprintWriteReqID
	timeout := m.requestTimeout
	if timeout > 0 {
		batches := (len(request.IncompleteIssueKeys) + jira.MaxAgileIssueMoveBatch - 1) / jira.MaxAgileIssueMoveBatch
		timeout *= time.Duration(batches + 1)
	}
	workers := m.workers
	return m, func() tea.Msg {
		err := workers.Submit(worker.Request{
			ID:          requestID,
			Kind:        worker.KindSprintWrite,
			Timeout:     timeout,
			Priority:    worker.PriorityWrite,
			SprintWrite: &request,
		})
		if err != nil {
			return workerResultMsg{result: worker.Result{ID: requestID, Kind: worker.KindSprintWrite, Err: err}}
		}
		return workSubmittedMsg{kind: worker.KindSprintWrite, id: requestID, key: fmt.Sprint(request.Sprint.ID)}
	}
}

func (m Model) handleSprintWriteResult(result worker.Result) (Model, tea.Cmd) {
	if result.ID != m.activeSprintWriteReqID {
		return m, nil
	}
	m.sprintActionSubmitting = false
	if result.Err != nil {
		m.sprintActionErr = result.Err
		m.sprintActionPartial = result.SprintWrite
		m.sprintActionStage = sprintActionStageReview
		return m, nil
	}
	write := result.SprintWrite
	if write == nil {
		m.sprintActionErr = worker.ErrInvalidRequest
		m.sprintActionStage = sprintActionStageReview
		return m, nil
	}
	m.applySprintWriteLocally(*write)
	m.resetSprintActions()
	m.detailNotice = sprintWriteSuccessNotice(*write)
	return m.refreshPlanningAfterSprintWrite()
}

func sprintWriteSuccessNotice(write worker.SprintWriteResult) string {
	name := sprintDisplayName(write.Sprint)
	switch write.Action {
	case worker.SprintActionClose:
		notice := "Closed " + name + "."
		if moved := len(write.MovedIssueKeys); moved > 0 {
			notice += fmt.Sprintf(" Moved %d incomplete %s to %s.", moved, pluralWord(moved, "issue", "issues"), sprintDestinationLabel(write.Destination, write.DestinationSprint))
		}
		return notice
	case worker.SprintActionStart:
		return "Started " + name + "."
	case worker.SprintActionGoal:
		if strings.TrimSpace(write.Sprint.Goal) == "" {
			return "Cleared the goal of " + name + "."
		}
		return "Updated the goal of " + name + "."
	default:
		return "Sprint updated."
	}
}

func pluralWord(count int, singular, plural string) string {
	if count == 1 {
		return singular
	}
	return plural
}

func sprintDestinationLabel(destination worker.SprintMoveDestination, sprint jira.Sprint) string {
	if destination == worker.SprintMoveToNextSprint {
		return sprintDisplayName(sprint)
	}
	return "the backlog"
}

func (m *Model) applySprintWriteLocally(write worker.SprintWriteResult) {
	boardID := write.BoardID
	if boardID <= 0 {
		boardID = m.sprintPlanningBoardID()
	}
	sprints := append([]jira.Sprint(nil), m.planningSprints[boardID]...)
	for index, sprint := range sprints {
		if sprint.ID != write.Sprint.ID {
			continue
		}
		updated := write.Sprint
		if updated.BoardID == 0 {
			updated.BoardID = sprint.BoardID
		}
		if write.Action == worker.SprintActionClose {
			updated.State = "closed"
		}
		sprints[index] = updated
	}
	if m.planningSprints == nil {
		m.planningSprints = make(map[int][]jira.Sprint)
	}
	m.planningSprints[boardID] = sprints
	if write.Action == worker.SprintActionClose && m.plannedSprintID == write.Sprint.ID {
		m.plannedSprintID = 0
	}
	if m.sprintPlanIssues != nil {
		issues := make(map[int][]jira.SprintIssue, len(m.sprintPlanIssues))
		for id, list := range m.sprintPlanIssues {
			if id == write.Sprint.ID || id == write.DestinationSprint.ID {
				continue
			}
			issues[id] = list
		}
		m.sprintPlanIssues = issues
	}
}

// refreshPlanningAfterSprintWrite reloads the board's sprints and sprint points so the panel
// reflects Jira after a write.
func (m Model) refreshPlanningAfterSprintWrite() (Model, tea.Cmd) {
	boardID := m.sprintPlanningBoardID()
	var cmds []tea.Cmd
	if boardID > 0 {
		m.planningSprintQueue = append(m.planningSprintQueue, boardID)
		next, cmd := m.startQueuedPlanningSprintLoads()
		m = next
		cmds = append(cmds, cmd)
	}
	next, cmd := m.startSprintPlanLoad(true)
	m = next
	cmds = append(cmds, cmd)
	return m, tea.Batch(cmds...)
}

// sprintErrorMessage explains sprint failures, calling out missing sprint permissions plainly.
func sprintErrorMessage(err error, boardID int) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, jira.ErrSprintPermission) {
		return fmt.Sprintf("Jira denied this sprint request. Your account needs the Manage Sprints permission on board %d's project (ask a Jira admin). Details: %s", boardID, err.Error())
	}
	return err.Error()
}

func (m Model) renderSprintActions(layout browserLayout) string {
	width := layout.contentWidth
	dialogWidth := min(84, max(44, width-4))
	bodyWidth := max(36, dialogWidth-4)
	boardID := m.defaultBoardID
	subtitle := fmt.Sprintf("Board %d", boardID)
	var lines []string
	var footer string
	title := "Sprint Actions"
	switch m.sprintActionStage {
	case sprintActionStageMenu:
		lines, footer = m.renderSprintActionMenu(bodyWidth)
	case sprintActionStageForm:
		title = sprintActionTitle(m.sprintActionKind)
		subtitle = sprintDisplayName(m.sprintActionSprint) + "  " + subtitle
		lines, footer = m.renderSprintActionForm(bodyWidth)
	case sprintActionStageReview:
		title = "Review: " + sprintActionTitle(m.sprintActionKind)
		subtitle = sprintDisplayName(m.sprintActionSprint) + "  " + subtitle
		lines, footer = m.renderSprintActionReview(bodyWidth)
	}
	if m.sprintActionErr != nil {
		lines = append(lines, "", m.theme.Error.Render(wrapText(m.sprintActionErrorText(), bodyWidth)))
	}
	if m.detailNotice != "" {
		lines = append(lines, "", m.renderDetailNotice(m.detailNotice, bodyWidth))
	}
	return m.renderDetailDialogWithLimit(width, title, subtitle, strings.Join(lines, "\n"), footer, 88)
}

func (m Model) sprintActionErrorText() string {
	message := sprintErrorMessage(m.sprintActionErr, m.defaultBoardID)
	if m.sprintActionStage == sprintActionStageReview {
		message = "Sprint write failed: " + message
	}
	if partial := m.sprintActionPartial; partial != nil && len(partial.MovedIssueKeys) > 0 {
		message += fmt.Sprintf(" Before the failure, %d %s moved to %s; the sprint is not closed yet.", len(partial.MovedIssueKeys), pluralWord(len(partial.MovedIssueKeys), "issue was", "issues were"), sprintDestinationLabel(partial.Destination, partial.DestinationSprint))
	}
	return message
}

func sprintActionTitle(action worker.SprintAction) string {
	switch action {
	case worker.SprintActionClose:
		return "Close Sprint"
	case worker.SprintActionStart:
		return "Start Sprint"
	case worker.SprintActionGoal:
		return "Edit Sprint Goal"
	default:
		return "Sprint Actions"
	}
}

func (m Model) renderSprintActionMenu(width int) ([]string, string) {
	items := m.sprintActionMenu()
	lines := []string{m.theme.Muted.Render("Every sprint write shows a review screen before anything is sent to Jira.")}
	lines = append(lines, "")
	if len(items) == 0 {
		lines = append(lines, m.detailEmptyState("No sprint actions are available for this board.", width))
		return lines, "esc close"
	}
	cursor := clamp(m.sprintActionMenuIndex, 0, len(items)-1)
	for index, item := range items {
		marker := " "
		style := m.theme.Text
		if index == cursor {
			marker = ">"
			style = m.theme.Selected
		}
		lines = append(lines, style.Render(marker+" "+truncate(item.Label, max(16, width-4))))
		lines = append(lines, m.theme.Muted.Render("    "+truncate(item.Detail, max(12, width-6))))
	}
	return lines, "j/k select  enter choose  esc close"
}

func (m Model) renderSprintActionForm(width int) ([]string, string) {
	switch m.sprintActionKind {
	case worker.SprintActionClose:
		return m.renderSprintCloseForm(width)
	default:
		var lines []string
		if m.sprintActionKind == worker.SprintActionStart {
			lines = append(lines, m.theme.Muted.Render(fmt.Sprintf("Dates use %s local time. Default length: %d days.", "YYYY-MM-DD HH:MM", int(m.usualSprintLength().Hours()/24))), "")
		}
		for index, field := range m.sprintActionInputs {
			labelStyle := m.theme.Muted
			prefix := "  "
			if index == m.sprintActionField {
				labelStyle = m.theme.Selected
				prefix = "> "
			}
			input := field.Input
			input.SetWidth(max(16, width-4))
			lines = append(lines, labelStyle.Render(prefix+field.Label), "  "+input.View())
		}
		footer := "tab field  enter review  esc back"
		if len(m.sprintActionInputs) == 1 {
			footer = "enter review  esc back"
		}
		return lines, footer
	}
}

func (m Model) renderSprintCloseForm(width int) ([]string, string) {
	totals := m.sprintTotals(m.sprintActionSprint.ID)
	if !totals.Loaded {
		message := "Loading sprint issues..."
		if m.sprintPlanErr != nil && !m.sprintPlanLoading {
			message = "Sprint issues failed to load: " + sprintErrorMessage(m.sprintPlanErr, m.defaultBoardID)
		}
		return []string{m.detailStatusBlock(message, width, m.sprintPlanErr != nil && !m.sprintPlanLoading)}, "esc back"
	}
	lines := []string{
		m.theme.Text.Render(fmt.Sprintf("Done: %d %s (%s pts), kept in the closed sprint.", totals.Done, pluralWord(totals.Done, "issue", "issues"), formatPoints(totals.DonePoints))),
		m.theme.Text.Render(fmt.Sprintf("Incomplete: %d %s (%s pts).", totals.Incomplete, pluralWord(totals.Incomplete, "issue", "issues"), formatPoints(totals.IncompletePoints))),
	}
	if totals.Subtasks > 0 {
		lines = append(lines, m.theme.Muted.Render(fmt.Sprintf("%d %s their parent issues.", totals.Subtasks, pluralWord(totals.Subtasks, "sub-task follows", "sub-tasks follow"))))
	}
	if totals.Incomplete == 0 {
		lines = append(lines, "", m.theme.Muted.Render("No incomplete issues to move."))
		return lines, "enter review  esc back"
	}
	lines = append(lines, m.theme.Muted.Render(truncate("  "+issueKeyPreview(totals.IncompleteKeys, 8), width)), "", m.theme.Muted.Render("Move incomplete issues to:"))
	type option struct {
		destination worker.SprintMoveDestination
		label       string
	}
	var options []option
	if next, ok := m.nextFutureSprint(m.sprintActionSprint.ID); ok {
		options = append(options, option{worker.SprintMoveToNextSprint, "Next sprint: " + sprintDisplayName(next)})
	}
	options = append(options, option{worker.SprintMoveToBacklog, "Backlog"})
	for _, choice := range options {
		marker := " "
		style := m.theme.Text
		if choice.destination == m.sprintActionDestination {
			marker = ">"
			style = m.theme.Selected
		}
		lines = append(lines, style.Render(marker+" "+truncate(choice.label, max(12, width-2))))
	}
	return lines, "j/k destination  enter review  esc back"
}

func issueKeyPreview(keys []string, limit int) string {
	if len(keys) <= limit {
		return strings.Join(keys, ", ")
	}
	return strings.Join(keys[:limit], ", ") + fmt.Sprintf(" +%d more", len(keys)-limit)
}

func (m Model) renderSprintActionReview(width int) ([]string, string) {
	request := m.sprintActionPending
	if request == nil {
		return []string{m.detailEmptyState("Nothing to review.", width)}, "n edit  esc cancel"
	}
	var lines []string
	add := func(label, value string) {
		lines = append(lines, m.theme.Muted.Render(label+" ")+m.theme.Text.Render(truncate(value, max(12, width-len(label)-1))))
	}
	switch request.Action {
	case worker.SprintActionClose:
		add("Close:", fmt.Sprintf("%s (sprint %d)", sprintDisplayName(request.Sprint), request.Sprint.ID))
		if moved := len(request.IncompleteIssueKeys); moved > 0 {
			add("Move:", fmt.Sprintf("%d incomplete %s to %s", moved, pluralWord(moved, "issue", "issues"), sprintDestinationLabel(request.Destination, request.DestinationSprint)))
			lines = append(lines, m.theme.Muted.Render(truncate("  "+issueKeyPreview(request.IncompleteIssueKeys, 8), width)))
		} else {
			add("Move:", "nothing; every issue is done")
		}
		add("Then:", "mark the sprint closed")
	case worker.SprintActionStart:
		add("Start:", fmt.Sprintf("%s (sprint %d)", sprintDisplayName(request.Sprint), request.Sprint.ID))
		name := request.Start.Name
		if name != strings.TrimSpace(request.Sprint.Name) {
			name += "  (renamed)"
		}
		add("Name:", name)
		days := int(math.Round(request.Start.EndDate.Sub(request.Start.StartDate).Hours() / 24))
		add("Dates:", fmt.Sprintf("%s to %s (%d days)", request.Start.StartDate.Format(sprintDateLayout), request.Start.EndDate.Format(sprintDateLayout), days))
		add("Goal:", displayValue(request.Start.Goal, "(none)"))
		if active, ok := firstSprintWithState(m.planningOpenSprints(), "active"); ok {
			lines = append(lines, "", m.theme.Warning.Render(wrapText(sprintDisplayName(active)+" is still active. Jira rejects a second active sprint unless parallel sprints are enabled; close it first.", width)))
		}
	case worker.SprintActionGoal:
		add("Sprint:", fmt.Sprintf("%s (sprint %d)", sprintDisplayName(request.Sprint), request.Sprint.ID))
		add("Current goal:", displayValue(strings.TrimSpace(request.Sprint.Goal), "(none)"))
		add("New goal:", displayValue(request.Goal, "(cleared)"))
	}
	if m.sprintActionSubmitting {
		lines = append(lines, "", m.detailStatusBlock(sprintSubmittingLabel(request.Action), width, false))
		return lines, "writing to Jira..."
	}
	lines = append(lines, "", m.theme.Warning.Render(fmt.Sprintf("This writes to Jira board %d. Press y to confirm.", request.BoardID)))
	return lines, "y confirm  n edit  esc cancel"
}

func sprintSubmittingLabel(action worker.SprintAction) string {
	switch action {
	case worker.SprintActionClose:
		return "Moving incomplete issues and closing the sprint..."
	case worker.SprintActionStart:
		return "Starting the sprint..."
	default:
		return "Updating the sprint goal..."
	}
}

func planningBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"<", ">"}, FooterKey: "</>", Label: "sprint", Description: "Choose which open sprint the Planning layout breaks down by assignee.", Group: "Planning", Footer: true},
		{Keys: []string{"S"}, Label: "sprint actions", Description: "Close the active sprint, start the next sprint, or edit a sprint goal (board from Default Board ID). Every write is reviewed before it is sent.", Group: "Planning", Footer: true},
	}
}

func sprintActionBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "select", Description: "Choose a sprint action or the destination for incomplete issues.", Group: "Sprint Actions", Footer: true},
		{Keys: []string{"tab", "shift+tab"}, FooterKey: "tab", Label: "field", Description: "Move between sprint name, dates, and goal.", Group: "Sprint Actions"},
		{Keys: []string{"enter"}, Label: "review", Description: "Choose the action, or review the write before sending it.", Group: "Sprint Actions", Footer: true},
		{Keys: []string{"y"}, Label: "confirm", Description: "On the review screen, send the sprint write to Jira.", Group: "Sprint Actions", Footer: true},
		{Keys: []string{"n"}, Label: "edit", Description: "On the review screen, return to the form without writing.", Group: "Sprint Actions"},
		{Keys: []string{"esc"}, Label: "back", Description: "Go back a step, or close sprint actions without writing.", Group: "Sprint Actions", Footer: true},
	}
}

// planningTableBindings lists the Planning layout keys before the shared issue-table keys so the
// sprint controls stay visible in narrow footers.
func planningTableBindings() []keyBinding {
	return append(planningBindings(), tableBindings()...)
}
