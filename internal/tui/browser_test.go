package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
)

func TestTaskIssueURL(t *testing.T) {
	jira := &config.Config{Issues: &config.IssuesConfig{JiraURL: "https://jira.example/browse/{{.Key}}"}}
	linked := &domain.Issue{Provider: domain.IssueGitHub, Key: "12", URL: "https://github.com/org/api/issues/12"}
	for _, tc := range []struct {
		name   string
		cfg    *config.Config
		taskID string
		issue  *domain.Issue
		want   string
	}{
		{"linked issue wins", jira, "APP-1", linked, linked.URL},
		{"task ID as Jira key", jira, "APP-1", nil, "https://jira.example/browse/APP-1"},
		{"Jira key without jira_url", &config.Config{}, "APP-1", nil, ""},
		{"task ID that is not a key", jira, "cleanup-docs", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskIssueURL(tc.cfg, tc.taskID, tc.issue); got != tc.want {
				t.Fatalf("taskIssueURL = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOpenURLCmd_PassesURLToSystemOpener(t *testing.T) {
	opener := map[string]string{"darwin": "open", "linux": "xdg-open"}[runtime.GOOS]
	if opener == "" {
		t.Skip("fake opener covers macOS and Linux")
	}
	dir := t.TempDir()
	record := filepath.Join(dir, "url.txt")
	if err := os.WriteFile(filepath.Join(dir, opener), []byte("#!/bin/sh\nprintf '%s' \"$*\" > \"$WTUI_TEST_URL_RECORD\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WTUI_TEST_URL_RECORD", record)

	done := openURLCmd("https://jira.example/browse/APP-1", "APP-1", "Open issue of APP-1", 7)().(CommandDoneMsg)

	if done.Err != nil || done.Generation != 7 || done.Op != "Open issue of APP-1" {
		t.Fatalf("done = %#v", done)
	}
	if got, _ := os.ReadFile(record); string(got) != "https://jira.example/browse/APP-1" {
		t.Fatalf("opener got %q", got)
	}
}
