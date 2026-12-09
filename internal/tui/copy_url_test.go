package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/jira"
)

var ctrlOCopyPress = tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}

func newCopyURLTestModel(t *testing.T) Model {
	t.Helper()
	model := NewModel(&fakeIssueSearcher{}, "project = PROJ")
	t.Cleanup(model.workers.Stop)
	model.width = 120
	model.height = 40
	model.loading = false
	model.mode = modeTable
	model.issues = []jira.Issue{
		{Key: "PROJ-1", Summary: "First", URL: "https://example.atlassian.net/browse/PROJ-1"},
		{Key: "PROJ-2", Summary: "Second", URL: "https://example.atlassian.net/browse/PROJ-2"},
	}
	model.selected = 1
	return model
}

func recordCopies(t *testing.T, copyErr error) *[]string {
	t.Helper()
	var copied []string
	withLinkActions(t, func(string) error { return nil }, func(value string) error {
		copied = append(copied, value)
		return copyErr
	})
	return &copied
}

func pressCopyURL(t *testing.T, model Model) Model {
	t.Helper()
	updated, cmd := model.Update(ctrlOCopyPress)
	next := updated.(Model)
	if cmd != nil {
		updated, _ = next.Update(cmd())
		next = updated.(Model)
	}
	return next
}

func TestCtrlOCopiesSelectedRowURLInEveryListLayout(t *testing.T) {
	for _, layout := range []issueLayoutMode{issueLayoutTable, issueLayoutLanes, issueLayoutWorkbench, issueLayoutPlanning} {
		copied := recordCopies(t, nil)
		model := newCopyURLTestModel(t)
		model.issueLayout = layout

		next := pressCopyURL(t, model)

		if strings.Join(*copied, ",") != "https://example.atlassian.net/browse/PROJ-2" {
			t.Fatalf("layout %v copied %v", layout, *copied)
		}
		if !next.notificationToastVisible() || next.notificationToast != "Copied https://example.atlassian.net/browse/PROJ-2" {
			t.Fatalf("layout %v toast = %q", layout, next.notificationToast)
		}
	}
}

func TestCtrlOCopiesOpenTicketURLInDetail(t *testing.T) {
	copied := recordCopies(t, nil)
	model := newCopyURLTestModel(t)
	model.mode = modeDetail

	next := pressCopyURL(t, model)

	if strings.Join(*copied, ",") != "https://example.atlassian.net/browse/PROJ-2" {
		t.Fatalf("copied %v", *copied)
	}
	if next.detailNotice != "Copied https://example.atlassian.net/browse/PROJ-2" {
		t.Fatalf("detail notice = %q", next.detailNotice)
	}
}

func TestCtrlOReportsClipboardError(t *testing.T) {
	recordCopies(t, errors.New("no clipboard"))
	model := newCopyURLTestModel(t)

	next := pressCopyURL(t, model)

	if !strings.Contains(next.notificationToast, "Could not copy https://example.atlassian.net/browse/PROJ-2: no clipboard") {
		t.Fatalf("toast = %q", next.notificationToast)
	}
}

func TestCtrlODoesNotFireWhileTyping(t *testing.T) {
	copied := recordCopies(t, nil)
	model := newCopyURLTestModel(t)
	model.startQueryModal()

	pressCopyURL(t, model)

	if len(*copied) != 0 {
		t.Fatalf("ctrl+o in the query input copied %v", *copied)
	}
}

func TestCtrlOCopiesSelectedStandupTicketURL(t *testing.T) {
	copied := recordCopies(t, nil)
	client := standupFixtureClient()
	for index := range client.standupIssues {
		client.standupIssues[index].URL = "https://example.atlassian.net/browse/" + client.standupIssues[index].Key
	}
	next := openLoadedStandup(t, newStandupTestModel(t, client))
	next = pressStandupText(t, next, "tab", "tab")

	next = pressCopyURL(t, next)

	if strings.Join(*copied, ",") != "https://example.atlassian.net/browse/PROJ-3" || !next.standupOpen {
		t.Fatalf("copied %v standupOpen=%v", *copied, next.standupOpen)
	}
	if next.notificationToast != "Copied https://example.atlassian.net/browse/PROJ-3" {
		t.Fatalf("toast = %q", next.notificationToast)
	}
}
