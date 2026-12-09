package jira

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jcharette/jira-tui/internal/config"
)

// fakeAgileServer is an httptest-backed stand-in for the Jira Agile and field APIs. It records
// every request so tests can assert exactly which writes reached "Jira".
type fakeAgileServer struct {
	t        *testing.T
	mu       sync.Mutex
	requests []recordedRequest
	handlers map[string]func(w http.ResponseWriter, r *http.Request, body map[string]any)
}

type recordedRequest struct {
	Method string
	Path   string
	Query  string
	Body   map[string]any
}

func newFakeAgileServer(t *testing.T) (*fakeAgileServer, *Client) {
	t.Helper()
	fake := &fakeAgileServer{t: t, handlers: map[string]func(http.ResponseWriter, *http.Request, map[string]any){}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client := NewClient(config.Config{
		BaseURL:        server.URL,
		Email:          "planner@example.com",
		APIToken:       "test-token",
		RequestTimeout: 5 * time.Second,
	})
	return fake, client
}

func (f *fakeAgileServer) handle(method, path string, handler func(w http.ResponseWriter, r *http.Request, body map[string]any)) {
	f.handlers[method+" "+path] = handler
}

func (f *fakeAgileServer) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				f.t.Errorf("decode %s %s body: %v", r.Method, r.URL.Path, err)
			}
		}
	}
	f.mu.Lock()
	f.requests = append(f.requests, recordedRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: body})
	handler, ok := f.handlers[r.Method+" "+r.URL.Path]
	f.mu.Unlock()
	if !ok {
		http.Error(w, `{"errorMessages":["not found"]}`, http.StatusNotFound)
		return
	}
	handler(w, r, body)
}

func (f *fakeAgileServer) writes() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recordedRequest
	for _, request := range f.requests {
		if request.Method != http.MethodGet {
			out = append(out, request)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func TestGetStoryPointsFieldUsesBoardEstimationConfiguration(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodGet, "/rest/agile/1.0/board/2905/configuration", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": 2905,
			"estimation": map[string]any{
				"type":  "field",
				"field": map[string]any{"fieldId": "customfield_10016", "displayName": "Story Points"},
			},
		})
	})

	field, err := client.GetStoryPointsField(context.Background(), 2905)
	if err != nil {
		t.Fatalf("GetStoryPointsField() error = %v", err)
	}
	if field.ID != "customfield_10016" || field.Name != "Story Points" {
		t.Fatalf("field = %#v", field)
	}
}

func TestGetStoryPointsFieldFallsBackToFieldMetadata(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodGet, "/rest/agile/1.0/board/2905/configuration", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{"estimation": map[string]any{"type": "issueCount"}})
	})
	fake.handle(http.MethodGet, "/rest/api/3/field", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, []map[string]any{
			{"id": "summary", "name": "Summary", "schema": map[string]any{"type": "string"}},
			{"id": "customfield_10200", "name": "Story Points", "schema": map[string]any{"type": "string"}},
			{"id": "customfield_10300", "name": "Story point estimate", "schema": map[string]any{"type": "number"}},
		})
	})

	field, err := client.GetStoryPointsField(context.Background(), 2905)
	if err != nil {
		t.Fatalf("GetStoryPointsField() error = %v", err)
	}
	if field.ID != "customfield_10300" {
		t.Fatalf("field = %#v, want numeric story point estimate field", field)
	}
}

func TestGetStoryPointsFieldIgnoresTimeTrackingBoardEstimation(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodGet, "/rest/agile/1.0/board/2905/configuration", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{
			"estimation": map[string]any{
				"type":  "field",
				"field": map[string]any{"fieldId": "timeoriginalestimate", "displayName": "Original Time Estimate"},
			},
		})
	})
	fake.handle(http.MethodGet, "/rest/api/3/field", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, []map[string]any{
			{"id": "timeoriginalestimate", "name": "Original estimate", "schema": map[string]any{"type": "number"}},
			{"id": "customfield_10016", "name": "Story Points", "schema": map[string]any{"type": "number"}},
		})
	})

	field, err := client.GetStoryPointsField(context.Background(), 2905)
	if err != nil {
		t.Fatalf("GetStoryPointsField() error = %v", err)
	}
	if field.ID != "customfield_10016" {
		t.Fatalf("field = %#v, want story points field instead of time estimate in seconds", field)
	}
}

func TestGetStoryPointsFieldReturnsEmptyWhenJiraHasNone(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodGet, "/rest/api/3/field", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, []map[string]any{{"id": "summary", "name": "Summary"}})
	})

	field, err := client.GetStoryPointsField(context.Background(), 0)
	if err != nil {
		t.Fatalf("GetStoryPointsField() error = %v", err)
	}
	if field.ID != "" {
		t.Fatalf("field = %#v, want empty", field)
	}
}

func TestGetSprintIssuesPagesAndParsesPoints(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodGet, "/rest/agile/1.0/sprint/300/issue", func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		if fields := r.URL.Query().Get("fields"); !strings.Contains(fields, "customfield_10016") || !strings.Contains(fields, "assignee") {
			t.Errorf("fields = %q", fields)
		}
		if r.URL.Query().Get("startAt") == "0" {
			writeJSON(w, http.StatusOK, map[string]any{
				"startAt": 0, "maxResults": 2, "total": 3,
				"issues": []map[string]any{
					{"key": "PROJ-1", "fields": map[string]any{
						"summary":           "Build the thing",
						"status":            map[string]any{"name": "In Progress", "statusCategory": map[string]any{"key": "indeterminate"}},
						"assignee":          map[string]any{"accountId": "acct-1", "displayName": "Alex Planner"},
						"issuetype":         map[string]any{"subtask": false},
						"customfield_10016": 5,
					}},
					{"key": "PROJ-2", "fields": map[string]any{
						"summary":           "Done work",
						"status":            map[string]any{"name": "Done", "statusCategory": map[string]any{"key": "done"}},
						"assignee":          nil,
						"issuetype":         map[string]any{"subtask": false},
						"customfield_10016": 2.5,
					}},
				},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"startAt": 2, "maxResults": 2, "total": 3,
			"issues": []map[string]any{
				{"key": "PROJ-3", "fields": map[string]any{
					"summary":           "Subtask",
					"status":            map[string]any{"name": "To Do", "statusCategory": map[string]any{"key": "new"}},
					"issuetype":         map[string]any{"subtask": true},
					"customfield_10016": nil,
				}},
			},
		})
	})

	issues, err := client.GetSprintIssues(context.Background(), 300, "customfield_10016")
	if err != nil {
		t.Fatalf("GetSprintIssues() error = %v", err)
	}
	if len(issues) != 3 {
		t.Fatalf("issues = %#v", issues)
	}
	if issues[0].Points != 5 || !issues[0].Estimated || issues[0].AssigneeName != "Alex Planner" || issues[0].Done() {
		t.Fatalf("issue[0] = %#v", issues[0])
	}
	if issues[1].Points != 2.5 || !issues[1].Done() || issues[1].AssigneeName != "" {
		t.Fatalf("issue[1] = %#v", issues[1])
	}
	if issues[2].Estimated || !issues[2].Subtask {
		t.Fatalf("issue[2] = %#v", issues[2])
	}
}

func TestStartSprintPostsActiveStateDatesAndGoal(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodPost, "/rest/agile/1.0/sprint/301", func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": 301, "originBoardId": 2905, "name": body["name"], "state": "active", "goal": body["goal"],
			"startDate": body["startDate"], "endDate": body["endDate"],
		})
	})
	start := time.Date(2026, 9, 14, 9, 0, 0, 0, time.UTC)

	sprint, err := client.StartSprint(context.Background(), 301, StartSprintRequest{
		Name:      "Team Alpha - Sprint 2026-10",
		Goal:      "Ship the importer",
		StartDate: start,
		EndDate:   start.AddDate(0, 0, 14),
	})
	if err != nil {
		t.Fatalf("StartSprint() error = %v", err)
	}
	writes := fake.writes()
	if len(writes) != 1 {
		t.Fatalf("writes = %#v", writes)
	}
	want := map[string]any{
		"state":     "active",
		"name":      "Team Alpha - Sprint 2026-10",
		"goal":      "Ship the importer",
		"startDate": "2026-09-14T09:00:00.000Z",
		"endDate":   "2026-09-28T09:00:00.000Z",
	}
	if !reflect.DeepEqual(writes[0].Body, want) {
		t.Fatalf("body = %#v, want %#v", writes[0].Body, want)
	}
	if sprint.ID != 301 || sprint.State != "active" || sprint.Goal != "Ship the importer" || !sprint.StartDate.Equal(start) {
		t.Fatalf("sprint = %#v", sprint)
	}
}

func TestStartSprintRejectsInvalidDatesWithoutWriting(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	start := time.Date(2026, 9, 14, 9, 0, 0, 0, time.UTC)
	if _, err := client.StartSprint(context.Background(), 301, StartSprintRequest{StartDate: start, EndDate: start}); err == nil {
		t.Fatal("expected date validation error")
	}
	if writes := fake.writes(); len(writes) != 0 {
		t.Fatalf("writes = %#v", writes)
	}
}

func TestCloseSprintAndMoveToBacklogPostAgilePayloads(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodPost, "/rest/agile/1.0/backlog/issue", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		w.WriteHeader(http.StatusNoContent)
	})
	fake.handle(http.MethodPost, "/rest/agile/1.0/sprint/300", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{"id": 300, "state": "closed", "name": "Team Alpha - Sprint 2026-09"})
	})

	if err := client.MoveIssuesToBacklog(context.Background(), []string{"proj-1", "PROJ-2"}); err != nil {
		t.Fatalf("MoveIssuesToBacklog() error = %v", err)
	}
	sprint, err := client.CloseSprint(context.Background(), 300)
	if err != nil {
		t.Fatalf("CloseSprint() error = %v", err)
	}
	if sprint.State != "closed" {
		t.Fatalf("sprint = %#v", sprint)
	}
	writes := fake.writes()
	if len(writes) != 2 {
		t.Fatalf("writes = %#v", writes)
	}
	if !reflect.DeepEqual(writes[0].Body, map[string]any{"issues": []any{"PROJ-1", "PROJ-2"}}) {
		t.Fatalf("backlog body = %#v", writes[0].Body)
	}
	if !reflect.DeepEqual(writes[1].Body, map[string]any{"state": "closed"}) {
		t.Fatalf("close body = %#v", writes[1].Body)
	}
}

func TestUpdateSprintGoalPostsOnlyGoal(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodPost, "/rest/agile/1.0/sprint/301", func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{"id": 301, "state": "future", "goal": body["goal"]})
	})

	sprint, err := client.UpdateSprintGoal(context.Background(), 301, "Stabilize payments")
	if err != nil {
		t.Fatalf("UpdateSprintGoal() error = %v", err)
	}
	if sprint.Goal != "Stabilize payments" {
		t.Fatalf("sprint = %#v", sprint)
	}
	if writes := fake.writes(); len(writes) != 1 || !reflect.DeepEqual(writes[0].Body, map[string]any{"goal": "Stabilize payments"}) {
		t.Fatalf("writes = %#v", writes)
	}
}

func TestSprintWriteSurfacesPermissionDenied(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodPost, "/rest/agile/1.0/sprint/301", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusForbidden, map[string]any{"errorMessages": []string{"You do not have permission to manage sprints."}})
	})

	_, err := client.UpdateSprintGoal(context.Background(), 301, "Goal")
	if !errors.Is(err, ErrSprintPermission) {
		t.Fatalf("err = %v, want ErrSprintPermission", err)
	}
	for _, want := range []string{"HTTP 403", "manage sprints"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q missing %q", err.Error(), want)
		}
	}
}

func TestMoveIssuesToSprintSurfacesPermissionDenied(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodPost, "/rest/agile/1.0/sprint/301/issue", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusForbidden, map[string]any{"errorMessages": []string{"You do not have permission to manage sprints."}})
	})

	err := client.MoveIssuesToSprint(context.Background(), 301, []string{"PROJ-1"})
	if !errors.Is(err, ErrSprintPermission) {
		t.Fatalf("err = %v, want ErrSprintPermission", err)
	}
	if !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("err = %q missing HTTP 403", err.Error())
	}
}

func TestSprintWriteSurfacesJiraValidationMessage(t *testing.T) {
	fake, client := newFakeAgileServer(t)
	fake.handle(http.MethodPost, "/rest/agile/1.0/sprint/300", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"errorMessages": []string{"Sprint must be active to be closed."}})
	})

	_, err := client.CloseSprint(context.Background(), 300)
	if err == nil || errors.Is(err, ErrSprintPermission) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "Sprint must be active to be closed.") || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("err = %q", err.Error())
	}
}
