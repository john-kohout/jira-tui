package tui

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"github.com/jcharette/jira-tui/internal/config"
)

// submitKey submits, saves, or runs the focused form. It is read from
// [keys] submit once at startup through SetSubmitKey.
var submitKey = config.DefaultSubmitKey

// SetSubmitKey sets the submit key from config. Call it once before the
// program starts.
func SetSubmitKey(key string) {
	submitKey = key
}

type keyContext string

const (
	keyContextTable          keyContext = "Issue Table"
	keyContextDetail         keyContext = "Ticket Detail"
	keyContextLinks          keyContext = "Links"
	keyContextHierarchy      keyContext = "Hierarchy"
	keyContextComments       keyContext = "Comments"
	keyContextActions        keyContext = "Actions"
	keyContextActionPalette  keyContext = "Ticket Actions"
	keyContextStatus         keyContext = "Status"
	keyContextPriority       keyContext = "Priority"
	keyContextLabels         keyContext = "Labels"
	keyContextComponents     keyContext = "Components"
	keyContextSprint         keyContext = "Sprint"
	keyContextGenericField   keyContext = "Field"
	keyContextAssignee       keyContext = "Assignee"
	keyContextIssueLink      keyContext = "Issue Link"
	keyContextWorklog        keyContext = "Worklog"
	keyContextSummary        keyContext = "Summary"
	keyContextFields         keyContext = "Fields"
	keyContextComment        keyContext = "Add Comment"
	keyContextMentionPicker  keyContext = "Mention Picker"
	keyContextCommentConfirm keyContext = "Review Comment"
	keyContextHelp           keyContext = "Help"
	keyContextDiagnostics    keyContext = "Diagnostics"
	keyContextNotifications  keyContext = "Notifications"
	keyContextBugReport      keyContext = "Report Bug"
	keyContextCreate         keyContext = "Create Ticket"
	keyContextToil           keyContext = "Create Toil"
	keyContextQuery          keyContext = "Query"
	keyContextStandup        keyContext = "Standup"
	keyContextBacklogFilter  keyContext = "Backlog Filter"
)

type keyBinding struct {
	Keys        []string
	FooterKey   string
	Label       string
	Description string
	Group       string
	Footer      bool
}

func (b keyBinding) keyText() string {
	if b.FooterKey != "" {
		return b.FooterKey
	}
	return strings.Join(b.Keys, ", ")
}

func (b keyBinding) footerText() string {
	return b.keyText() + " " + b.Label
}

func (b keyBinding) bubbleKeyBinding() key.Binding {
	return key.NewBinding(
		key.WithKeys(b.Keys...),
		key.WithHelp(b.keyText(), b.Label),
	)
}

func (b keyBinding) bubbleKeyBindingForFullHelp() key.Binding {
	description := b.Description
	if strings.TrimSpace(description) == "" {
		description = b.Label
	}
	return key.NewBinding(
		key.WithKeys(b.Keys...),
		key.WithHelp(b.keyText(), description),
	)
}

func activeKeyContext(m Model) keyContext {
	switch {
	case m.standupOpen:
		return keyContextStandup
	case m.mode == modeComment && m.mentionPickerOpen:
		return keyContextMentionPicker
	case m.mode == modeComment && m.commentConfirm:
		return keyContextCommentConfirm
	case m.queryOpen:
		return keyContextQuery
	case m.bugReportOpen:
		return keyContextBugReport
	case m.toilOpen:
		return keyContextToil
	case m.createOpen:
		return keyContextCreate
	case m.mode == modeComment:
		return keyContextComment
	case m.mode == modeDetail && m.actionPaletteOpen:
		return keyContextActionPalette
	case m.mode == modeDetail && m.linkFocus:
		return keyContextLinks
	case m.mode == modeDetail && m.actionFocus:
		return keyContextActions
	case m.mode == modeDetail && m.transitionFocus:
		return keyContextStatus
	case m.mode == modeDetail && m.priorityFocus:
		return keyContextPriority
	case m.mode == modeDetail && m.labelsFocus:
		return keyContextLabels
	case m.mode == modeDetail && m.componentsFocus:
		return keyContextComponents
	case m.mode == modeDetail && m.sprintFocus:
		return keyContextSprint
	case m.mode == modeDetail && m.genericFieldFocus:
		return keyContextGenericField
	case m.mode == modeDetail && m.assigneeFocus:
		return keyContextAssignee
	case m.mode == modeDetail && m.issueLinkFocus:
		return keyContextIssueLink
	case m.mode == modeDetail && (m.worklogFocus || m.worklogListFocus || m.worklogDeleteConfirm):
		return keyContextWorklog
	case m.mode == modeDetail && m.summaryFocus:
		return keyContextSummary
	case m.mode == modeDetail && m.fieldsFocus:
		return keyContextFields
	case m.mode == modeDetail && m.hierarchyFocus:
		return keyContextHierarchy
	case m.mode == modeDetail && m.commentFocus:
		return keyContextComments
	case m.mode == modeDetail:
		return keyContextDetail
	case m.backlogPicker.open:
		return keyContextBacklogFilter
	default:
		return keyContextTable
	}
}

func footerBindings(context keyContext) []keyBinding {
	var bindings []keyBinding
	for _, binding := range keyBindings(context) {
		if binding.Footer {
			bindings = append(bindings, binding)
		}
	}
	return bindings
}

func keyBindings(context keyContext) []keyBinding {
	bindings := append([]keyBinding{}, globalBindings(context)...)
	switch context {
	case keyContextTable:
		bindings = append(bindings, tableBindings()...)
	case keyContextDetail:
		bindings = append(bindings, detailBindings()...)
	case keyContextLinks:
		bindings = append(bindings, linkBindings()...)
	case keyContextHierarchy:
		bindings = append(bindings, hierarchyBindings()...)
	case keyContextComments:
		bindings = append(bindings, commentsSectionBindings()...)
	case keyContextActions:
		bindings = append(bindings, actionBindings()...)
	case keyContextActionPalette:
		bindings = append(bindings, actionPaletteBindings()...)
	case keyContextStatus:
		bindings = append(bindings, statusBindings()...)
	case keyContextPriority:
		bindings = append(bindings, priorityBindings()...)
	case keyContextLabels:
		bindings = append(bindings, labelsBindings()...)
	case keyContextComponents:
		bindings = append(bindings, componentsBindings()...)
	case keyContextSprint:
		bindings = append(bindings, sprintBindings()...)
	case keyContextGenericField:
		bindings = append(bindings, genericFieldBindings()...)
	case keyContextAssignee:
		bindings = append(bindings, assigneeBindings()...)
	case keyContextIssueLink:
		bindings = append(bindings, issueLinkBindings()...)
	case keyContextWorklog:
		bindings = append(bindings, worklogBindings()...)
	case keyContextSummary:
		bindings = append(bindings, summaryBindings()...)
	case keyContextFields:
		bindings = append(bindings, fieldsRowBindings()...)
	case keyContextComment:
		bindings = append(bindings, commentBindings()...)
	case keyContextMentionPicker:
		bindings = append(bindings, mentionPickerBindings()...)
	case keyContextCommentConfirm:
		bindings = append(bindings, commentConfirmBindings()...)
	case keyContextHelp:
		bindings = append(bindings, helpBindings()...)
	case keyContextDiagnostics:
		bindings = append(bindings, diagnosticsBindings()...)
	case keyContextNotifications:
		bindings = append(bindings, notificationBindings()...)
	case keyContextBugReport:
		bindings = append(bindings, bugReportBindings()...)
	case keyContextCreate:
		bindings = append(bindings, createBindings()...)
	case keyContextToil:
		bindings = append(bindings, toilBindings()...)
	case keyContextQuery:
		bindings = append(bindings, queryBindings()...)
	case keyContextStandup:
		bindings = append(bindings, standupBindings()...)
	case keyContextBacklogFilter:
		bindings = append(bindings, backlogFilterBindings()...)
	}
	return bindings
}

func globalBindings(context keyContext) []keyBinding {
	if context == keyContextHelp || context == keyContextDiagnostics || context == keyContextNotifications {
		return nil
	}
	if context == keyContextCreate {
		return []keyBinding{
			{Keys: []string{"?"}, Label: "help", Description: "Open the keyboard help screen.", Group: "Global", Footer: true},
			{Keys: []string{"ctrl+c"}, Label: "quit", Description: "Quit Jira.", Group: "Global"},
		}
	}
	if context == keyContextToil {
		return []keyBinding{
			{Keys: []string{"?"}, Label: "help", Description: "Open the keyboard help screen.", Group: "Global", Footer: true},
			{Keys: []string{"ctrl+c"}, Label: "quit", Description: "Quit Jira.", Group: "Global"},
		}
	}
	if context == keyContextStandup {
		return []keyBinding{
			{Keys: []string{"?"}, Label: "help", Description: "Open the keyboard help screen.", Group: "Global", Footer: true},
			{Keys: []string{"ctrl+d"}, Label: "diagnostics", Description: "Open recent background worker and cache activity.", Group: "Global"},
			{Keys: []string{"ctrl+n"}, Label: "notifications", Description: "Open persistent ticket notifications.", Group: "Global"},
			{Keys: []string{"q", "ctrl+c"}, FooterKey: "q", Label: "quit", Description: "Quit Jira.", Group: "Global"},
		}
	}
	if context == keyContextQuery || context == keyContextBacklogFilter {
		return []keyBinding{
			{Keys: []string{"?"}, Label: "help", Description: "Open the keyboard help screen.", Group: "Global", Footer: true},
			{Keys: []string{"ctrl+c"}, Label: "quit", Description: "Quit Jira.", Group: "Global"},
		}
	}
	if context == keyContextBugReport {
		return []keyBinding{
			{Keys: []string{"?"}, Label: "help", Description: "Open the keyboard help screen.", Group: "Global", Footer: true},
			{Keys: []string{"ctrl+c"}, Label: "quit", Description: "Quit Jira.", Group: "Global"},
		}
	}
	if context == keyContextComment || context == keyContextMentionPicker || context == keyContextCommentConfirm || context == keyContextActionPalette || context == keyContextLabels || context == keyContextComponents || context == keyContextSprint || context == keyContextGenericField {
		return []keyBinding{
			{Keys: []string{"?"}, Label: "help", Description: "Open the keyboard help screen.", Group: "Global", Footer: true},
			{Keys: []string{"ctrl+c"}, Label: "quit", Description: "Quit Jira.", Group: "Global"},
		}
	}
	return []keyBinding{
		{Keys: []string{"?"}, Label: "help", Description: "Open the keyboard help screen.", Group: "Global", Footer: true},
		{Keys: []string{"B"}, Label: "report", Description: "Open a GitHub bug report with optional sanitized diagnostics.", Group: "Global"},
		{Keys: []string{"ctrl+d"}, Label: "diagnostics", Description: "Open recent background worker and cache activity.", Group: "Global"},
		{Keys: []string{"ctrl+n"}, Label: "notifications", Description: "Open persistent ticket notifications.", Group: "Global"},
		{Keys: []string{"q", "ctrl+c"}, FooterKey: "q", Label: "quit", Description: "Quit Jira.", Group: "Global"},
	}
}

func tableBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "move", Description: "Move the selected issue.", Group: "Navigation", Footer: true},
		{Keys: []string{"g", "G", "home", "end"}, FooterKey: "g/G", Label: "first/last", Description: "Jump to the first or last issue.", Group: "Navigation"},
		{Keys: []string{"enter"}, Label: "open", Description: "Open focused ticket detail.", Group: "Issue", Footer: true},
		{Keys: []string{"n"}, Label: "new", Description: "Create a new Jira ticket.", Group: "Issue"},
		{Keys: []string{"T"}, Label: "toil", Description: "Create a quick toil ticket and log time.", Group: "Issue"},
		{Keys: []string{"ctrl+o"}, Label: "copy url", Description: "Copy the selected issue URL.", Group: "Issue"},
		{Keys: []string{"z"}, Label: "collapse", Description: "Collapse or expand the selected issue subtree.", Group: "Issue"},
		{Keys: []string{"x"}, Label: "children", Description: "Load open child issues for the selected parent.", Group: "Issue"},
		{Keys: []string{"X"}, Label: "all children", Description: "Load all child issues for the selected parent, including resolved issues.", Group: "Issue"},
		{Keys: []string{"r"}, Label: "refresh", Description: "Refresh the active issue view.", Group: "Global", Footer: true},
		{Keys: []string{"/"}, Label: "query", Description: "Open direct JQL and AI-assisted JQL query input.", Group: "Views", Footer: true},
		{Keys: []string{"v"}, Label: "new view", Description: "Save the current JQL as a named saved view.", Group: "Views"},
		{Keys: []string{"L"}, Label: "layout", Description: "Cycle the issue list layout mode.", Group: "Views"},
		{Keys: []string{"S"}, Label: "standup", Description: "Open the team standup.", Group: "Views"},
		{Keys: []string{"tab", "]", "shift+tab", "["}, FooterKey: "tab", Label: "view", Description: "Switch saved issue views.", Group: "Views"},
		{Keys: []string{"f"}, Label: "active", Description: "Toggle local active-status filtering for loaded issues.", Group: "Views"},
		{Keys: []string{"o", "O"}, Label: "sort", Description: "Cycle issue table sorting forward or backward.", Group: "Views"},
		{Keys: []string{"@"}, Label: "assignee filter", Description: "Backlog layout: pick assignees to show.", Group: "Backlog"},
		{Keys: []string{"#"}, Label: "label filter", Description: "Backlog layout: pick labels to show.", Group: "Backlog"},
		{Keys: []string{"F"}, Label: "clear filters", Description: "Backlog layout: clear the assignee and label filters.", Group: "Backlog"},
		{Keys: []string{"Z"}, Label: "collapse sprint", Description: "Backlog layout: collapse or expand the selected issue's sprint section.", Group: "Backlog"},
		{Keys: []string{"pgup", "pgdn", "space", "ctrl+b", "ctrl+f"}, FooterKey: "pgup/pgdn", Label: "page", Description: "Page through the issue table.", Group: "Navigation"},
	}
}

func standupBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"tab", "shift+tab"}, FooterKey: "tab", Label: "person", Description: "Show the next or previous person.", Group: "Standup", Footer: true},
		{Keys: []string{"h", "l", "left", "right"}, FooterKey: "h/l", Label: "column", Description: "Move between columns.", Group: "Standup"},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "move", Description: "Select a ticket in the column.", Group: "Standup", Footer: true},
		{Keys: []string{"s"}, Label: "shuffle", Description: "Shuffle the order of people.", Group: "Standup", Footer: true},
		{Keys: []string{"b"}, Label: "backlog", Description: "Hide or show backlog tickets in progress or with a status change in the window but not in an active sprint.", Group: "Standup", Footer: true},
		{Keys: []string{"enter"}, Label: "open", Description: "Open the selected ticket detail.", Group: "Standup", Footer: true},
		{Keys: []string{"ctrl+o"}, Label: "copy url", Description: "Copy the selected ticket URL.", Group: "Standup"},
		{Keys: []string{"r"}, Label: "refresh", Description: "Reload the standup from Jira.", Group: "Standup", Footer: true},
		{Keys: []string{"esc"}, Label: "back", Description: "Return to the issue list.", Group: "Standup", Footer: true},
	}
}

func backlogFilterBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "move", Description: "Move through the filter values.", Group: "Backlog Filter", Footer: true},
		{Keys: []string{"space", "enter", "x"}, FooterKey: "space", Label: "toggle", Description: "Add or remove the value from the filter.", Group: "Backlog Filter", Footer: true},
		{Keys: []string{"@", "#"}, FooterKey: "@/#", Label: "switch filter", Description: "Switch to the assignee or label filter.", Group: "Backlog Filter", Footer: true},
		{Keys: []string{"F"}, Label: "clear filters", Description: "Clear the assignee and label filters.", Group: "Backlog Filter"},
		{Keys: []string{"esc", "q"}, FooterKey: "esc", Label: "close", Description: "Close the filter picker.", Group: "Backlog Filter", Footer: true},
	}
}

func queryBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"type"}, Label: "edit", Description: "Edit the query text or AI prompt.", Group: "Query", Footer: true},
		{Keys: []string{"tab"}, Label: "mode", Description: "Switch between direct JQL, AI-assisted JQL, templates, recent queries, and saved views.", Group: "Query", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "recent", Description: "Move through recent queries.", Group: "Query"},
		{Keys: []string{"enter"}, Label: "review", Description: "Copy a generated or recent query into direct JQL for review.", Group: "Query"},
		{Keys: []string{"s", "ctrl+v"}, FooterKey: "s/ctrl+v", Label: "save view", Description: "Save the current query, generated preview, recent query, or template as a named saved view.", Group: "Query"},
		{Keys: []string{"r", "d", "i", "J", "K"}, FooterKey: "r/d/i/J/K", Label: "manage", Description: "Rename, delete, toggle child loading, or reorder saved views in Views mode.", Group: "Query"},
		{Keys: []string{submitKey}, Label: "run", Description: "Run direct JQL, generate AI JQL, or run the selected recent query.", Group: "Query", Footer: true},
		{Keys: []string{"esc"}, Label: "cancel", Description: "Close query input without changing the active query.", Group: "Query", Footer: true},
	}
}

func detailBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "back", Description: "Return to the issue table.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "scroll", Description: "Scroll ticket detail content; up at the top moves to the field row.", Group: "Navigation", Footer: true},
		{Keys: []string{"pgup", "pgdn", "space", "ctrl+b", "ctrl+f"}, FooterKey: "pgup/pgdn", Label: "page", Description: "Page through ticket detail content.", Group: "Navigation"},
		{Keys: []string{"g", "G", "home", "end"}, FooterKey: "g/G", Label: "top/bottom", Description: "Jump to the top or bottom of ticket detail.", Group: "Navigation"},
		{Keys: []string{"tab", "shift+tab", "left", "right"}, FooterKey: "tab", Label: "section", Description: "Move to the next or previous section; left/right do the same.", Group: "Sections", Footer: true},
		{Keys: []string{"enter"}, Label: "select", Description: "Activate the focused ticket detail section.", Group: "Sections"},
		{Keys: []string{"s"}, Label: "summary", Description: "Edit Summary.", Group: "Fields"},
		{Keys: []string{"t"}, Label: "status", Description: "Change Status.", Group: "Fields"},
		{Keys: []string{"p"}, Label: "priority", Description: "Edit Priority.", Group: "Fields"},
		{Keys: []string{"u"}, Label: "assignee", Description: "Change Assignee.", Group: "Fields"},
		{Keys: []string{"."}, Label: "actions", Description: "Open the searchable ticket action palette.", Group: "Issue", Footer: true},
		{Keys: []string{"n"}, Label: "new", Description: "Create a new Jira ticket.", Group: "Issue"},
		{Keys: []string{"T"}, Label: "toil", Description: "Create a quick toil ticket and log time.", Group: "Issue"},
		{Keys: []string{"d"}, Label: "description", Description: "Jump to the Description section.", Group: "Sections"},
		{Keys: []string{"m"}, Label: "comments", Description: "Jump to the Comments section.", Group: "Sections"},
		{Keys: []string{"h"}, Label: "hierarchy", Description: "Jump to the Hierarchy section.", Group: "Sections"},
		{Keys: []string{"l"}, Label: "links", Description: "Jump to and focus the Links section.", Group: "Links"},
		{Keys: []string{"a"}, Label: "ai", Description: "Open contextual AI for supported sections, or jump to the Claude/AI section when available.", Group: "AI", Footer: true},
		{Keys: []string{"o"}, Label: "open", Description: "Open the selected Jira issue in the browser.", Group: "Issue", Footer: true},
		{Keys: []string{"c"}, Label: "key", Description: "Copy the selected issue key.", Group: "Issue"},
		{Keys: []string{"y", "ctrl+o"}, FooterKey: "y", Label: "url", Description: "Copy the selected issue URL.", Group: "Issue"},
		{Keys: []string{"r"}, Label: "refresh", Description: "Refresh the active issue view.", Group: "Global"},
	}
}

func linkBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "leave-links", Description: "Leave link focus and return to normal ticket detail navigation.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "link", Description: "Select a discovered link.", Group: "Links", Footer: true},
		{Keys: []string{"o", "enter"}, FooterKey: "o/enter", Label: "open", Description: "Open the selected link.", Group: "Links", Footer: true},
		{Keys: []string{"y"}, Label: "copy", Description: "Copy the selected link or email address.", Group: "Links", Footer: true},
		{Keys: []string{"d"}, Label: "unlink", Description: "Remove the selected Jira issue link after confirmation.", Group: "Links", Footer: true},
		{Keys: []string{"1-9"}, Label: "select", Description: "Select a link by number.", Group: "Links"},
		{Keys: []string{"r"}, Label: "refresh", Description: "Refresh the active issue view.", Group: "Global"},
	}
}

func hierarchyBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "leave", Description: "Leave hierarchy focus and return to normal ticket detail navigation.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "child", Description: "Select a child issue.", Group: "Hierarchy", Footer: true},
		{Keys: []string{"enter"}, Label: "open", Description: "Open the selected child issue.", Group: "Hierarchy", Footer: true},
	}
}

func actionBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "leave", Description: "Leave action focus and return to normal ticket detail navigation.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "action", Description: "Select a ticket action.", Group: "Actions", Footer: true},
		{Keys: []string{"enter"}, Label: "run", Description: "Run the selected ticket action.", Group: "Actions", Footer: true},
	}
}

func actionPaletteBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "close", Description: "Close the ticket action palette.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "action", Description: "Select a ticket action.", Group: "Actions", Footer: true},
		{Keys: []string{"enter"}, Label: "run", Description: "Run the selected ticket action.", Group: "Actions", Footer: true},
		{Keys: []string{"type"}, Label: "filter", Description: "Filter ticket actions by name, category, or detail.", Group: "Actions", Footer: true},
	}
}

func commentsSectionBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "leave", Description: "Leave comment list focus and return to normal ticket detail navigation.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "comment", Description: "Select a loaded Jira comment.", Group: "Comments", Footer: true},
		{Keys: []string{"e"}, Label: "edit", Description: "Edit the selected Jira comment.", Group: "Comments", Footer: true},
		{Keys: []string{"enter"}, Label: "add", Description: "Add a new Jira comment.", Group: "Comments", Footer: true},
	}
}

func statusBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "leave", Description: "Leave status transition focus and return to normal ticket detail navigation.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "transition", Description: "Select an available Jira status transition.", Group: "Status", Footer: true},
		{Keys: []string{"enter"}, Label: "apply", Description: "Apply the selected status transition.", Group: "Status", Footer: true},
	}
}

func priorityBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel priority editing.", Group: "Navigation", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "priority", Description: "Select a Jira priority.", Group: "Priority", Footer: true},
		{Keys: []string{"enter"}, Label: "apply", Description: "Apply the selected priority.", Group: "Priority", Footer: true},
	}
}

func labelsBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel Labels editing.", Group: "Labels", Footer: true},
		{Keys: []string{"enter"}, Label: "save", Description: "Save Labels through Jira.", Group: "Labels", Footer: true},
	}
}

func componentsBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel Components editing.", Group: "Components", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "component", Description: "Select a component option.", Group: "Components", Footer: true},
		{Keys: []string{"space"}, Label: "toggle", Description: "Toggle the selected component.", Group: "Components", Footer: true},
		{Keys: []string{"enter"}, Label: "save", Description: "Save Components through Jira.", Group: "Components", Footer: true},
		{Keys: []string{"type"}, Label: "filter", Description: "Filter Jira component options.", Group: "Components", Footer: true},
	}
}

func sprintBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel sprint selection.", Group: "Sprint", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "sprint", Description: "Select an active or future Jira sprint, or Backlog.", Group: "Sprint", Footer: true},
		{Keys: []string{"enter"}, Label: "move", Description: "Move the ticket to the selected sprint or the backlog.", Group: "Sprint", Footer: true},
	}
}

func genericFieldBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel field editing.", Group: "Field", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "option", Description: "Select a Jira field option when options are shown.", Group: "Field", Footer: true},
		{Keys: []string{"space"}, Label: "toggle", Description: "Toggle a multi-select field option.", Group: "Field", Footer: true},
		{Keys: []string{"enter"}, Label: "save", Description: "Save the field through Jira.", Group: "Field", Footer: true},
		{Keys: []string{"type"}, Label: "edit", Description: "Edit text-backed field values.", Group: "Field", Footer: true},
	}
}

func assigneeBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"type"}, Label: "filter", Description: "Type to search Jira assignable users.", Group: "Assignee", Footer: true},
		{Keys: []string{"up", "down"}, FooterKey: "up/down", Label: "select", Description: "Move through matching Jira users.", Group: "Assignee", Footer: true},
		{Keys: []string{"enter"}, Label: "apply", Description: "Apply the selected assignee.", Group: "Assignee", Footer: true},
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel assignee editing.", Group: "Assignee", Footer: true},
	}
}

func summaryBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "leave", Description: "Leave summary focus or cancel summary editing.", Group: "Navigation", Footer: true},
		{Keys: []string{"enter"}, Label: "edit/save", Description: "Edit the summary or save the summary draft.", Group: "Summary", Footer: true},
		{Keys: []string{"down", "j"}, FooterKey: "↓", Label: "fields", Description: "Move down to the Status, Priority, and Assignee row.", Group: "Navigation", Footer: true},
	}
}

func fieldsRowBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"tab", "shift+tab", "left", "right"}, FooterKey: "tab", Label: "field", Description: "Move between Status, Priority, and Assignee; left/right do the same.", Group: "Fields", Footer: true},
		{Keys: []string{"enter"}, Label: "edit", Description: "Edit the focused field.", Group: "Fields", Footer: true},
		{Keys: []string{"up", "k"}, FooterKey: "↑", Label: "title", Description: "Move up to the title.", Group: "Navigation", Footer: true},
		{Keys: []string{"down", "j", "esc"}, FooterKey: "↓", Label: "sections", Description: "Move back down to the sections.", Group: "Navigation", Footer: true},
	}
}

func commentBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"enter", "ctrl+j"}, Label: "newline", Description: "Insert a newline in the comment draft.", Group: "Editing", Footer: true},
		{Keys: []string{"backspace", "ctrl+h"}, Label: "delete", Description: "Delete the previous character.", Group: "Editing"},
		{Keys: []string{"pgup", "pgdn", "ctrl+f"}, FooterKey: "pgup/pgdn", Label: "page", Description: "Page through a long comment draft.", Group: "Editing", Footer: true},
		{Keys: []string{"home", "end"}, Label: "top/bottom", Description: "Jump to the top or bottom of a long comment draft.", Group: "Editing"},
		{Keys: []string{"ctrl+b"}, Label: "bold", Description: "Insert bold formatting tokens.", Group: "Formatting", Footer: true},
		{Keys: []string{"ctrl+e"}, Label: "italic", Description: "Insert italic formatting tokens.", Group: "Formatting", Footer: true},
		{Keys: []string{"ctrl+g"}, Label: "code", Description: "Insert inline-code formatting tokens.", Group: "Formatting"},
		{Keys: []string{"ctrl+l"}, Label: "bullet", Description: "Insert a bullet list marker.", Group: "Formatting"},
		{Keys: []string{"ctrl+r"}, Label: "refine", Description: "Refine the local comment draft with Claude before review.", Group: "Comments", Footer: true},
		{Keys: []string{"@"}, Label: "mention", Description: "Open Jira user search and insert a selected user mention.", Group: "Editing", Footer: true},
		{Keys: []string{"tab", submitKey}, FooterKey: "tab/" + submitKey, Label: "review", Description: "Review the draft before posting.", Group: "Comments", Footer: true},
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel the comment draft.", Group: "Comments", Footer: true},
	}
}

func mentionPickerBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"type"}, Label: "filter", Description: "Type to search Jira users.", Group: "Mention Picker", Footer: true},
		{Keys: []string{"up", "down"}, FooterKey: "up/down", Label: "select", Description: "Move through matching Jira users.", Group: "Mention Picker", Footer: true},
		{Keys: []string{"enter"}, Label: "insert", Description: "Insert the selected Jira user mention.", Group: "Mention Picker", Footer: true},
		{Keys: []string{"esc"}, Label: "cancel", Description: "Close user search and insert the typed literal mention text.", Group: "Mention Picker", Footer: true},
	}
}

func commentConfirmBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"y"}, Label: "post", Description: "Post the comment to Jira.", Group: "Comments", Footer: true},
		{Keys: []string{"n"}, Label: "edit", Description: "Return to editing the comment draft.", Group: "Comments", Footer: true},
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel the comment draft.", Group: "Comments", Footer: true},
	}
}

func helpBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"?", "esc"}, FooterKey: "esc/?", Label: "close", Description: "Close this help screen.", Group: "Help", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "scroll", Description: "Scroll the keyboard help screen.", Group: "Help", Footer: true},
		{Keys: []string{"pgup", "pgdn", "space", "ctrl+b", "ctrl+f"}, FooterKey: "pgup/pgdn", Label: "page", Description: "Page through the keyboard help screen.", Group: "Help", Footer: true},
		{Keys: []string{"g", "G", "home", "end"}, FooterKey: "g/G", Label: "top/bottom", Description: "Jump to the top or bottom of keyboard help.", Group: "Help"},
	}
}

func diagnosticsBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc", "ctrl+d"}, FooterKey: "esc", Label: "close", Description: "Close the diagnostics overlay.", Group: "Diagnostics", Footer: true},
	}
}

func notificationBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc", "ctrl+n"}, FooterKey: "esc/ctrl+n", Label: "close", Description: "Close the notification center when no uncleared notifications require it.", Group: "Notifications", Footer: true},
		{Keys: []string{"j", "k", "up", "down"}, FooterKey: "j/k", Label: "select", Description: "Select a notification.", Group: "Notifications", Footer: true},
		{Keys: []string{"enter"}, Label: "open", Description: "Open the selected ticket detail when it is loaded.", Group: "Notifications", Footer: true},
		{Keys: []string{"x"}, Label: "clear selected", Description: "Clear the selected notification.", Group: "Notifications", Footer: true},
		{Keys: []string{"ctrl+x"}, Label: "clear all", Description: "Clear every notification.", Group: "Notifications", Footer: true},
	}
}

func bugReportBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"type"}, Label: "edit", Description: "Edit bug report text.", Group: "Report", Footer: true},
		{Keys: []string{"tab", "up", "down"}, FooterKey: "tab", Label: "field", Description: "Move between bug report fields.", Group: "Report", Footer: true},
		{Keys: []string{"space"}, Label: "diagnostics", Description: "Toggle sanitized Diagnostics excerpt when the checkbox is focused.", Group: "Report", Footer: true},
		{Keys: []string{"ctrl+r"}, Label: "polish", Description: "Polish the local bug report draft with Claude.", Group: "Report", Footer: true},
		{Keys: []string{submitKey}, Label: "open", Description: "Open the prefilled GitHub issue composer.", Group: "Report", Footer: true},
		{Keys: []string{"esc"}, Label: "cancel", Description: "Close bug reporting without opening GitHub.", Group: "Report", Footer: true},
	}
}

func createBindings() []keyBinding {
	return []keyBinding{
		{Keys: []string{"esc"}, Label: "cancel", Description: "Cancel ticket creation.", Group: "Create", Footer: true},
		{Keys: []string{"up", "down", "j", "k"}, FooterKey: "j/k", Label: "type", Description: "Select an issue type while choosing ticket type.", Group: "Create", Footer: true},
		{Keys: []string{"tab"}, Label: "field", Description: "Move between Summary and Description.", Group: "Create", Footer: true},
		{Keys: []string{submitKey}, Label: "submit", Description: "Create the ticket.", Group: "Create", Footer: true},
	}
}
