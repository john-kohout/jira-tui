package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/config"
)

// BoardFilterResolver returns the saved filter ID behind a Jira board.
type BoardFilterResolver func(ctx context.Context, boardID int) (int, error)

const defaultBoardFilterTimeout = 15 * time.Second

// builtInViewScopeMsg carries the scope the built-in views should use, once
// the default board's filter has been looked up (or the lookup failed).
type builtInViewScopeMsg struct {
	scope config.ViewScope
	err   error
}

// WithBoardFilterResolver lets the TUI scope the built-in Current Sprint
// view by the default board's filter.
func WithBoardFilterResolver(resolver BoardFilterResolver) Option {
	return func(m *Model) {
		m.boardFilterResolver = resolver
	}
}

func (m Model) builtInViewBaseScope() config.ViewScope {
	return config.ViewScope{
		Project:     m.planningProjectKey,
		TeamFieldID: m.defaultTeamFieldID,
		TeamID:      m.defaultTeamID,
	}
}

// checkBuiltInViewsCmd looks for saved views that still hold built-in text
// and, if any do, works out the scope they could move to. The board's filter
// is fetched only when a board is set and a built-in view could use it.
func (m Model) checkBuiltInViewsCmd() tea.Cmd {
	scope := m.builtInViewBaseScope()
	if strings.TrimSpace(scope.Project) == "" || !m.hasBuiltInView(scope) {
		return nil
	}
	boardID := m.defaultBoardID
	resolver := m.boardFilterResolver
	if boardID <= 0 || resolver == nil {
		return func() tea.Msg { return builtInViewScopeMsg{scope: scope} }
	}
	timeout := m.requestTimeout
	if timeout <= 0 {
		timeout = defaultBoardFilterTimeout
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		filterID, err := resolver(ctx, boardID)
		if err == nil {
			scope.BoardFilterID = filterID
		}
		return builtInViewScopeMsg{scope: scope, err: err}
	}
}

func (m Model) hasBuiltInView(scope config.ViewScope) bool {
	for _, view := range m.views {
		if config.MatchesBuiltInView(view, scope) {
			return true
		}
	}
	return false
}

func (m Model) handleBuiltInViewScope(msg builtInViewScopeMsg) (Model, tea.Cmd) {
	if msg.err != nil {
		m.recordDiagnosticEvent(diagnosticKindAPI, "board_filter", "failed", fmt.Sprintf("board=%d error=%s", m.defaultBoardID, diagnosticToken(msg.err.Error())))
	}
	m.builtInViewScope = msg.scope
	m.builtInViewScopeKnown = true
	return m, nil
}

// pendingBuiltInViewUpdate is the update on offer for the current saved
// views, recomputed each time so views edited since startup are respected.
func (m Model) pendingBuiltInViewUpdate() config.BuiltInViewUpdate {
	if !m.builtInViewScopeKnown || m.builtInViewUpdateDismissed {
		return config.BuiltInViewUpdate{}
	}
	return config.PlanBuiltInViewUpdate(m.views, m.builtInViewScope)
}

func (m Model) builtInViewUpdateHint() string {
	if !m.pendingBuiltInViewUpdate().Pending() {
		return ""
	}
	return "view update: / then Views"
}

func (m Model) renderBuiltInViewUpdateOffer(width int) []string {
	update := m.pendingBuiltInViewUpdate()
	if !update.Pending() {
		return nil
	}
	scope := "your team"
	if m.builtInViewScope.BoardFilterID > 0 {
		scope = "your board"
	}
	text := fmt.Sprintf("Built-in views can use %s: %s.", scope, strings.Join(update.Replaced, ", "))
	if len(update.Added) > 0 {
		text += " Adds " + strings.Join(update.Added, ", ") + "."
	}
	return []string{m.theme.Selected.Render(wrapText(text, width)), ""}
}

func (m Model) applyBuiltInViewUpdate() (Model, tea.Cmd) {
	update := m.pendingBuiltInViewUpdate()
	if !update.Pending() {
		m.detailNotice = "Built-in views are already up to date."
		return m, nil
	}
	activeName := m.activeViewName()
	previousJQL := ""
	if m.view >= 0 && m.view < len(m.views) {
		previousJQL = m.views[m.view].JQL
	}
	next, ok := m.persistSavedViews(update.Views, activeName)
	if !ok {
		return next, nil
	}
	m = next
	notice := fmt.Sprintf("Updated %d built-in %s.", len(update.Replaced), pluralize("view", len(update.Replaced)))
	if previousJQL != "" && m.view >= 0 && m.view < len(m.views) && m.views[m.view].JQL != previousJQL {
		var cmd tea.Cmd
		m, cmd = m.switchView(0)
		m.detailNotice = notice
		return m, cmd
	}
	m.detailNotice = notice
	return m, nil
}
