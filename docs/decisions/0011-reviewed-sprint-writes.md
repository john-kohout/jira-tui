# 0011. Sprint Writes Are Board-Scoped, Reviewed, And Move Issues Before Closing

Date: 2026-12-09

## Status

Accepted

## Context

The Planning layout lets users close the active sprint, start a future sprint, and edit a sprint
goal instead of switching to the Jira web UI. These writes affect a whole team's board, not one
ticket. A project can have several scrum boards, and a mistaken close or start is visible to
everyone on the board.

Closing a sprint through the Jira Agile `POST /sprint/{id}` endpoint does not let the caller choose
where incomplete issues go. Moving them is a separate set of Agile calls (`POST /sprint/{id}/issue`
or `POST /backlog/issue`), each limited to 50 issues. Story point totals also depend on a
site-specific custom field.

## Decision

- Sprint writes only target `queries.default_board_id`. Without it, the Planning layout shows sprint
  points but does not offer sprint writes.
- Every sprint write goes through a review screen that lists the exact changes. The write is
  submitted only after `y`; opening the form or the review screen sends nothing.
- Closing a sprint first moves incomplete issues (status category other than done, sub-tasks
  excluded) to the next future sprint or the backlog in batches of 50, then marks the sprint closed.
  If a later step fails, the result reports which issues already moved.
- The story point field is discovered from the board's estimation configuration, then from the Jira
  field list by name. It is never hard-coded. A board that estimates with time tracking (original
  or remaining estimate, time spent) is ignored, because those values are seconds, not points.
- Agile 401/403 responses are wrapped as a sprint permission error so the UI can tell the user they
  need the Manage Sprints permission.

## Consequences

- Users with several boards must configure the board they plan on before sprint writes appear.
- A close is several Jira requests, not one atomic operation. Users see partial progress if it fails
  partway.
- Opening the Close form reloads that sprint's issues from Jira and waits for the fresh load before
  the review screen can open, so issues completed since the panel loaded are not moved out of the
  closed sprint. The close moves the incomplete issues listed on the review screen; issues changed
  in Jira after the form opened are left to Jira's own close behavior.
- Creating new future sprints is not part of this decision and remains manual in Jira.
