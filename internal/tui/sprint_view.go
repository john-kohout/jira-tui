package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/config"
	"github.com/jcharette/jira-tui/internal/jira"
)

type BoardFilterResolver func(ctx context.Context, boardID int) (int, error)

const sprintViewName = "Current Sprint"

type sprintViewUpdateMsg struct {
	jql string
}

func WithBoardFilterResolver(resolver BoardFilterResolver) Option {
	return func(m *Model) {
		m.boardFilterResolver = resolver
	}
}

// legacySprintViewIndex finds a Current Sprint view still holding the text
// older releases wrote. Edited views must never be rewritten, so only an
// exact match qualifies.
func (m Model) legacySprintViewIndex() int {
	for _, view := range config.DefaultViews(m.planningProjectKey) {
		if view.Name != sprintViewName {
			continue
		}
		for i, saved := range m.views {
			if saved == view {
				return i
			}
		}
	}
	return -1
}

// checkSprintViewCmd works out the board- or team-scoped JQL for a legacy
// Current Sprint view. A project-wide sprint search returns every team's
// sprints in a shared project.
func (m Model) checkSprintViewCmd() tea.Cmd {
	if m.legacySprintViewIndex() < 0 {
		return nil
	}
	project := m.planningProjectKey
	team := jira.TeamClauseJQL(m.defaultTeamFieldID, m.defaultTeamID)
	boardID := m.defaultBoardID
	resolver := m.boardFilterResolver
	timeout := m.requestTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if (boardID <= 0 || resolver == nil) && team == "" {
		return nil
	}
	return func() tea.Msg {
		scope := ""
		if boardID > 0 && resolver != nil {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			if filterID, err := resolver(ctx, boardID); err == nil {
				scope = fmt.Sprintf("filter = %d", filterID)
			}
		}
		if scope == "" && team != "" {
			scope = fmt.Sprintf("project = %s AND %s", project, team)
		}
		if scope == "" {
			return nil
		}
		return sprintViewUpdateMsg{jql: scope + " AND sprint in openSprints() AND resolution = Unresolved ORDER BY assignee ASC, status ASC, priority DESC"}
	}
}

func (m Model) sprintViewUpdatePending() bool {
	return m.sprintViewJQL != "" && m.legacySprintViewIndex() >= 0
}

func (m Model) applySprintViewUpdate() (Model, tea.Cmd) {
	index := m.legacySprintViewIndex()
	if m.sprintViewJQL == "" || index < 0 {
		return m, nil
	}
	views := append([]config.IssueView(nil), m.views...)
	views[index].JQL = m.sprintViewJQL
	wasActive := m.view == index
	next, ok := m.persistSavedViews(views, m.activeViewName())
	if !ok {
		return next, nil
	}
	m = next
	var cmd tea.Cmd
	if wasActive {
		m, cmd = m.switchView(0)
	}
	m.detailNotice = "Current Sprint now uses your team."
	if strings.HasPrefix(m.views[index].JQL, "filter = ") {
		m.detailNotice = "Current Sprint now uses your board's filter."
	}
	return m, cmd
}
