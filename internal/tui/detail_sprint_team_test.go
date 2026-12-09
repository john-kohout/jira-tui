package tui

import (
	"strings"
	"testing"

	"github.com/jcharette/jira-tui/internal/jira"
)

func detailSprintTeamTestModel(t *testing.T, detail jira.IssueDetail, teamFieldID string) Model {
	t.Helper()
	model := NewModel(&fakeIssueSearcher{}, "project = ABC", WithDefaultTeam(teamFieldID, "10500", "Platform"))
	t.Cleanup(model.workers.Stop)
	model.mode = modeDetail
	model.width = 200
	model.height = 34
	detail.Key = "ABC-1"
	model.issues = []jira.Issue{detail.Issue}
	model.details = map[string]jira.IssueDetail{"ABC-1": detail}
	return model
}

func TestDetailHeaderShowsSprintAndTeam(t *testing.T) {
	tests := []struct {
		name        string
		detail      jira.IssueDetail
		teamFieldID string
		want        []string
		notWant     []string
	}{
		{
			name: "active sprint and team",
			detail: jira.IssueDetail{
				Issue:       jira.Issue{TeamID: "10500", TeamName: "Platform"},
				Sprint:      jira.IssueSprint{ID: 7, Name: "Sprint 24", State: "active"},
				SprintKnown: true,
			},
			teamFieldID: "customfield_10104",
			want:        []string{"Sprint Sprint 24", "Team Platform"},
			notWant:     []string{"(closed)"},
		},
		{
			name: "closed sprint is marked",
			detail: jira.IssueDetail{
				Sprint:      jira.IssueSprint{ID: 6, Name: "Sprint 23", State: "closed"},
				SprintKnown: true,
			},
			teamFieldID: "customfield_10104",
			want:        []string{"Sprint Sprint 23 (closed)", "Team None"},
		},
		{
			name:        "no sprint and no team value",
			detail:      jira.IssueDetail{SprintKnown: true},
			teamFieldID: "customfield_10104",
			want:        []string{"Sprint None", "Team None"},
		},
		{
			name:        "team id falls back to configured team name",
			detail:      jira.IssueDetail{Issue: jira.Issue{TeamID: "10500"}, SprintKnown: true},
			teamFieldID: "customfield_10104",
			want:        []string{"Team Platform"},
		},
		{
			name:    "unknown sprint field and no team field hide both",
			detail:  jira.IssueDetail{Issue: jira.Issue{TeamName: "Platform"}},
			notWant: []string{"Sprint", "Team"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			model := detailSprintTeamTestModel(t, tc.detail, tc.teamFieldID)
			for _, render := range []string{model.renderDetailControlStrip(200), model.renderDetailHeaderMeta(200)} {
				plain := render
				for _, want := range tc.want {
					if !strings.Contains(plain, want) {
						t.Fatalf("header %q missing %q", plain, want)
					}
				}
				for _, notWant := range tc.notWant {
					if strings.Contains(plain, notWant) {
						t.Fatalf("header %q should not contain %q", plain, notWant)
					}
				}
			}
		})
	}
}
