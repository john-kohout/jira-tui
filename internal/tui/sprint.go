package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/jira"
)

type sprintChoice struct {
	Sprint      jira.Sprint
	Backlog     bool
	Label       string
	Description string
}

func (m Model) startSprintPicker() (Model, tea.Cmd) {
	selected, ok := m.selectedIssue()
	if !ok || strings.TrimSpace(selected.Key) == "" {
		m.detailNotice = "Select an issue before changing sprint."
		return m, nil
	}
	// Sprints load on demand so the picker works from any view; the Backlog
	// choice is always available while they load.
	var cmd tea.Cmd
	if len(m.sprintsForSprintAction()) == 0 {
		m, cmd = m.loadPlanningMetadata()
	}
	choices := m.sprintChoices()
	m.linkFocus = false
	m.hierarchyFocus = false
	m.actionFocus = false
	m.transitionFocus = false
	m.priorityFocus = false
	m.labelsFocus = false
	m.componentsFocus = false
	m.genericFieldFocus = false
	m.assigneeFocus = false
	m.issueLinkFocus = false
	m.worklogFocus = false
	m.summaryFocus = false
	m.sprintFocus = true
	m.selectedSprint = m.currentSprintChoiceIndex(choices)
	m.detailNotice = ""
	return m, cmd
}

// currentSprintChoiceIndex starts the picker on the ticket's current sprint,
// or on the backlog when the ticket is in no open sprint. It returns -1 (no
// selection) when the ticket's sprint is unknown or not among the choices.
func (m Model) currentSprintChoiceIndex(choices []sprintChoice) int {
	current, known := m.selectedIssueSprint()
	if !known {
		return -1
	}
	for index, choice := range choices {
		if choice.Backlog && current.ID == 0 {
			return index
		}
		if !choice.Backlog && current.ID > 0 && choice.Sprint.ID == current.ID {
			return index
		}
	}
	return -1
}

func (m Model) selectedIssueSprint() (jira.IssueSprint, bool) {
	selected, ok := m.selectedIssue()
	if !ok {
		return jira.IssueSprint{}, false
	}
	detail, ok := m.details[selected.Key]
	if !ok || !detail.SprintKnown {
		return jira.IssueSprint{}, false
	}
	sprint := detail.Sprint
	if strings.EqualFold(sprint.State, "closed") {
		// A closed sprint is history: the ticket is in the backlog now.
		return jira.IssueSprint{}, true
	}
	return sprint, true
}

func (m Model) renderSprintDialog(width int) string {
	selected, ok := m.selectedIssue()
	if !ok {
		return ""
	}
	bodyWidth := min(max(24, width-12), 68)
	if m.sprintSubmitting {
		message := "Moving to backlog..."
		if !m.sprintSubmitBacklog {
			message = "Adding to " + displayValue(m.sprintSubmit.Name, fmt.Sprintf("Sprint %d", m.sprintSubmit.ID)) + "..."
		}
		return m.renderDetailDialog(width, "Sprint", selected.Key, m.detailStatusBlock(message, bodyWidth, false), "esc cancel")
	}
	choices := m.sprintChoices()
	lines := []string{m.theme.Muted.Render("Choose the sprint for this ticket. Active sprints are listed first.")}
	if m.defaultBoardID > 0 {
		lines = append(lines, m.theme.Muted.Render(fmt.Sprintf("Board: %d", m.defaultBoardID)))
	}
	lines = append(lines, "")
	switch {
	case m.planningBoardsErr != nil || m.planningSprintsErr != nil:
		err := m.planningBoardsErr
		if err == nil {
			err = m.planningSprintsErr
		}
		lines = append(lines, m.detailStatusBlock("Sprints failed to load: "+err.Error(), bodyWidth, true))
	case m.planningBoardsLoading || m.planningSprintsLoading:
		lines = append(lines, m.theme.Muted.Render("Loading open sprints..."))
	case len(choices) <= 1:
		lines = append(lines, m.theme.Muted.Render("No active or future sprints found. Set Default Board ID in jira config if needed."))
	}
	for index, choice := range choices {
		marker := " "
		labelStyle := m.theme.Text
		if index == m.selectedSprint {
			marker = ">"
			labelStyle = m.theme.Selected
		}
		lines = append(lines, fmt.Sprintf("%s %-28s %s", labelStyle.Render(marker), labelStyle.Render(truncate(choice.Label, 28)), m.theme.Muted.Render(choice.Description)))
	}
	return m.renderDetailDialog(width, "Sprint", selected.Key, strings.Join(lines, "\n"), "j/k select  enter move  esc cancel")
}

func (m *Model) moveSelectedSprint(delta int) {
	choices := m.sprintChoices()
	if len(choices) == 0 {
		m.selectedSprint = 0
		return
	}
	m.selectedSprint = clamp(m.selectedSprint+delta, 0, len(choices)-1)
}

func (m Model) submitSelectedSprint() (Model, tea.Cmd) {
	selected, ok := m.selectedIssue()
	if !ok || strings.TrimSpace(selected.Key) == "" {
		m.detailNotice = "Select an issue before changing sprint."
		return m, nil
	}
	if m.planningBoardsLoading || m.planningSprintsLoading {
		m.detailNotice = "Sprints are still loading."
		return m, nil
	}
	choices := m.sprintChoices()
	if m.selectedSprint < 0 || m.selectedSprint >= len(choices) {
		m.detailNotice = "Choose a sprint first."
		return m, nil
	}
	choice := choices[m.selectedSprint]
	if current, known := m.selectedIssueSprint(); known && choice.Backlog == (current.ID == 0) && (choice.Backlog || choice.Sprint.ID == current.ID) {
		m.sprintFocus = false
		m.detailNotice = selected.Key + " is already in " + choice.Label + "."
		return m, nil
	}
	m.nextRequestID++
	m.activeSprintReqID = m.nextRequestID
	m.sprintSubmitting = true
	m.sprintSubmitKey = selected.Key
	m.sprintSubmit = choice.Sprint
	m.sprintSubmitBacklog = choice.Backlog
	if choice.Backlog {
		m.detailNotice = "Moving " + selected.Key + " to the backlog."
	} else {
		m.detailNotice = "Adding " + selected.Key + " to " + displayValue(choice.Sprint.Name, "selected sprint") + "."
	}
	return m, m.submitMoveIssuesToSprint(m.activeSprintReqID, choice.Sprint, choice.Backlog, []string{selected.Key})
}

func (m Model) sprintChoices() []sprintChoice {
	sprints := m.sprintsForSprintAction()
	current, known := m.selectedIssueSprint()
	active := make([]sprintChoice, 0, len(sprints))
	future := make([]sprintChoice, 0, len(sprints))
	for _, sprint := range sprints {
		state := strings.ToLower(strings.TrimSpace(sprint.State))
		choice := sprintChoice{
			Sprint:      sprint,
			Label:       displayValue(sprint.Name, fmt.Sprintf("Sprint %d", sprint.ID)),
			Description: displayValue(state, "unknown"),
		}
		if known && current.ID > 0 && sprint.ID == current.ID {
			choice.Description += " · current"
		}
		switch state {
		case "active":
			active = append(active, choice)
		case "future":
			future = append(future, choice)
		}
	}
	backlog := sprintChoice{Backlog: true, Label: "Backlog", Description: "remove from sprint"}
	if known && current.ID == 0 {
		backlog.Description += " · current"
	}
	return append(append(active, future...), backlog)
}

func (m Model) sprintsForSprintAction() []jira.Sprint {
	boardID := m.defaultBoardID
	if boardID <= 0 {
		boardID = m.planningBoardID
	}
	if boardID > 0 {
		return append([]jira.Sprint{}, m.planningSprints[boardID]...)
	}
	var sprints []jira.Sprint
	for _, boardSprints := range m.planningSprints {
		sprints = append(sprints, boardSprints...)
	}
	return sprints
}
