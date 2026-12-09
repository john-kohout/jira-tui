# Keyboard Reference

Press `?` in the app for context-aware help. This page explains the main keys by screen.

## Global

| Key | Action |
| --- | --- |
| `?` | Open help for the current screen |
| `q` / `ctrl+c` | Quit or cancel, depending on screen |
| `esc` | Back or cancel |
| `ctrl+d` | Open Diagnostics |
| `ctrl+n` | Open Notifications |
| `ctrl+o` | Copy the selected ticket URL (issue list, ticket detail, Standup) |
| `B` | Open bug report composer |
| `ctrl+s` | Submit; rebind with `[keys] submit` in `jira config` |

In the bug report composer, use `ctrl+r` to polish the local draft with Claude when enabled,
`ctrl+s` to open GitHub, `space` to toggle Diagnostics when focused, and `esc` to cancel.

## Issue List

| Key | Action |
| --- | --- |
| `j/k`, arrows | Move selected issue |
| `pgup` / `pgdn` | Page through issues |
| `g` / `G` | Jump first or last |
| `enter` | Open selected ticket detail |
| `r` | Refresh active view |
| `/` | Open query screen |
| `tab` / `shift+tab` | Switch saved views |
| `L` | Cycle layouts |
| `f` | Toggle local active-status filter |
| `o` / `O` | Cycle sort |
| `n` | Create ticket |
| `T` | Create toil ticket |
| `x` | Load open children for selected parent |
| `X` | Load all children for selected parent |
| `z` | Collapse or expand loaded descendants |
| `S` | Open Standup |

On normal-height terminals, the issue list shows a selected-ticket strip under the view controls
with the focused key, status, priority, owner, and next `enter open` action.
The `Status All/Active` chip is local to the loaded list; the header `Filter` line summarizes the
active Jira query or saved view.

### Backlog Layout

The Backlog layout (`L` until the `Layout` chip reads `Backlog`) groups the active view's tickets
like Jira's board backlog: active sprints first, then planned sprints by start date, then a
`Backlog` section for tickets with no active or planned sprint. Like Jira's backlog, it lists no
epics, and a subtask with no sprint of its own sits in its parent's section. Point a saved view at
the board filter, for example `filter = 12345 AND resolution = Unresolved AND (sprint in
openSprints() OR sprint in futureSprints() OR sprint is EMPTY)`. Filters are local: they never
change the JQL or reload. Values within one filter are OR'd; the assignee and label filters are
AND'd.

| Key | Action |
| --- | --- |
| `@` | Pick assignees to show (includes `Unassigned`) |
| `#` | Pick labels to show |
| `F` | Clear the assignee and label filters |
| `Z` | Collapse or expand the selected ticket's sprint section |

In the filter picker, `j/k` moves, `space` or `enter` toggles a value, `@`/`#` switch filters, and
`esc` closes.

## Ticket Detail

| Key | Action |
| --- | --- |
| `tab` / `shift+tab` | Move through fields and sections, including the Ticket Dashboard |
| `j/k` | Scroll detail content or move inside focused lists |
| `enter` | Edit or activate focused field/section |
| `.` | Open grouped Ticket Actions |
| `d` / `m` / `h` / `l` | Jump to Overview, Comments, Hierarchy, or Links |
| `s` | Edit Summary |
| `p` | Edit Priority |
| `o` | Open Jira issue URL |
| `c` | Copy Jira issue key |
| `y`, `ctrl+o` | Copy Jira issue URL |
| `n` | Create ticket or subtask from context |
| `T` | Create toil ticket |
| `a` | Open AI/Claude actions when enabled |
| `esc` | Return to issue list |

The ticket header's Sprint and Team fields (Team only when `queries.default_team_field_id` is set)
are focusable like Status, Priority, and Assignee; `enter` opens the sprint picker or the team
option picker. The sprint picker lists active sprints, then future sprints, then Backlog to remove
the ticket from its sprint. It starts on the ticket's current sprint; when that sprint is unknown
or not listed, no row is selected and `enter` asks you to choose one. `enter` also waits until
sprints finish loading.

Ticket Actions includes Sprint, which opens the same sprint picker. It also includes Fix Version,
Affects Version, Due Date, Parent, and Estimates when Jira edit metadata exposes those fields for
the selected issue.

The Ticket Dashboard section is a cockpit-style hub for the daily ticket loop: ticket ownership and
latest comment signal, Start Work, Claude planning/review when enabled, comments, worklogs,
hierarchy, links, Jira open/copy actions, and the safest next Jira workflow actions. Ticket Actions
uses the same developer-first grouping before lower-frequency Jira metadata edits.

The Claude detail section includes Ticket Plan, Ticket Assist, Quality Review, and Draft Comment
actions when the matching feature flags are enabled. When a Ticket Assist draft modal is open,
printable letters stay in the focused draft or answer editor. Use `enter` to answer parsed Open
Questions, `j`/`k` to select questions, `ctrl+r` to refine with Claude or refine with saved answers,
`ctrl+c` to post the draft as a comment, `ctrl+s` to apply when Jira writes are enabled, and
`ctrl+y` to copy the draft. In Ticket Assist text boxes,
`shift+arrow` selects text when supported by the terminal; `ctrl+space` starts selection everywhere,
normal arrows extend it, `ctrl+y` copies it, `delete`/`backspace` removes it, and `esc` clears it.
After applying a whole-ticket draft with Subtask Recommendations, the Review Subtask Changes modal
uses `j`/`k` to select a recommendation, `enter` to apply it, `s` to skip it, and `esc` to finish.

## Standup

| Key | Action |
| --- | --- |
| `tab/shift+tab` | Next or previous person |
| `h/l` | Move between columns |
| `j/k` | Move selected ticket |
| `s` | Shuffle people |
| `b` | Hide or show backlog tickets (shown by default) in progress or with a status change in the window but not in an active sprint |
| `enter` | Open ticket detail |
| `r` | Reload |
| `esc` | Return to issue list |

## Query

| Key | Action |
| --- | --- |
| `tab` | Switch query mode |
| `ctrl+s` | Run direct JQL or generate AI JQL |
| `s` / `ctrl+v` | Save query as a view |
| `j/k` | Move through templates, recent queries, or saved views |
| `r` / `d` / `i` / `J` / `K` | Manage saved views when in Views mode |
| `esc` | Close query screen |

## Create Ticket

| Key | Action |
| --- | --- |
| `j/k` | Move through issue types or fields |
| `enter` | Continue or activate selected field |
| `tab` | Move fields or switch create mode when AI is enabled |
| `ctrl+s` | Generate or submit, depending on mode |
| `ctrl+r` | Refine the current generated draft, or refine with answered Open Questions |
| `esc` | Cancel |

## Create Toil

| Key | Action |
| --- | --- |
| `tab` | Move between Summary, Duration, Note, and Close after create |
| `space` | Toggle Close after create when focused |
| `ctrl+s` | Create the toil ticket and log work |
| `esc` | Cancel |

## Board Hygiene

`jira ticket check-board [KEY]` audits board visibility for one ticket, or current-user unresolved
assigned work when `KEY` is omitted, then prompts before applying safe fixes. When the active board
is known, it also checks whether that board can return the ticket after board filters. Use
`--board 1234` when Jira has multiple matching active sprint boards, and `--yes` to skip the prompt.

## Comments

| Key | Action |
| --- | --- |
| `enter` | Add or focus comment action |
| `e` | Edit selected comment when focused |
| `@` | Open mention picker while composing |
| `ctrl+r` | Refine the local comment draft with Claude when enabled |
| `ctrl+s` | Submit after review |
| `esc` | Cancel or leave comment focus |

## Worklog

| Key | Action |
| --- | --- |
| `enter` | Log work or confirm delete |
| `j/k` | Select a worklog when the Worklog section is focused |
| `e` | Edit selected worklog |
| `d` | Delete selected worklog after confirmation |
| `tab` | Switch between duration and note fields |
| `ctrl+s` | Save worklog |
| `esc` | Cancel or leave worklog focus |

## Notifications

| Key | Action |
| --- | --- |
| `j/k` | Move selected notification |
| `enter` | Open related ticket |
| `x` | Clear selected notification |
| `ctrl+x` | Clear all notifications |
| `esc` | Close notifications |

## Diagnostics

| Key | Action |
| --- | --- |
| `j/k`, `pgup` / `pgdn` | Scroll diagnostics |
| `esc` | Close diagnostics |

## Config

| Key | Action |
| --- | --- |
| `left/right` | Switch config sections |
| `tab` / `shift+tab` | Switch config sections |
| `j/k` | Move fields or theme cards |
| `enter` | Edit, select, or toggle |
| `space` | Toggle or cycle picker fields |
| `t` | Test Jira connection |
| `s` | Save and exit |
| `q` | Quit without saving |
