package ghcontext

import (
	"testing"

	"github.com/altana-ai/github-action-buildkite-plugin/internal/config"
)

func build(t *testing.T, c config.Config, env map[string]string) *Context {
	t.Helper()
	ctx, err := New(c, func(name string) string { return env[name] }, "/work", "/event.json", "/tmp/x")
	if err != nil {
		t.Fatal(err)
	}
	return ctx
}

func TestRepositoryFromURL(t *testing.T) {
	for _, url := range []string{"git@github.com:o/r.name.git", "https://github.com/o/r.name.git", "https://github.com/o/r.name", "ssh://git@github.com/o/r.name.git"} {
		if got := build(t, config.Config{}, map[string]string{"BUILDKITE_REPO": url}).Env()["GITHUB_REPOSITORY"]; got != "o/r.name" {
			t.Errorf("%s: got %q", url, got)
		}
	}
}

func TestRefsAndEvents(t *testing.T) {
	base := map[string]string{"BUILDKITE_REPO": "git@github.com:o/r.git", "BUILDKITE_BRANCH": "topic"}
	tests := map[string]struct{ env, want map[string]string }{
		"pull request": {
			map[string]string{"BUILDKITE_PULL_REQUEST": "12", "BUILDKITE_PULL_REQUEST_BASE_BRANCH": "main", "BUILDKITE_SOURCE": "webhook"},
			map[string]string{"GITHUB_REF": "refs/pull/12/merge", "GITHUB_HEAD_REF": "topic", "GITHUB_BASE_REF": "main", "GITHUB_EVENT_NAME": "pull_request"},
		},
		"push":     {map[string]string{"BUILDKITE_PULL_REQUEST": "false", "BUILDKITE_SOURCE": "webhook"}, map[string]string{"GITHUB_REF": "refs/heads/topic", "GITHUB_EVENT_NAME": "push"}},
		"schedule": {map[string]string{"BUILDKITE_SOURCE": "schedule"}, map[string]string{"GITHUB_EVENT_NAME": "schedule"}},
		"tag":      {map[string]string{"BUILDKITE_TAG": "v1"}, map[string]string{"GITHUB_REF": "refs/tags/v1", "GITHUB_REF_TYPE": "tag"}},
		"retry":    {map[string]string{"BUILDKITE_RETRY_COUNT": "2"}, map[string]string{"GITHUB_RUN_ATTEMPT": "3", "GITHUB_EVENT_NAME": "workflow_dispatch"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{}
			for _, source := range []map[string]string{base, tt.env} {
				for k, v := range source {
					env[k] = v
				}
			}
			got := build(t, config.Config{}, env).Env()
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestLookup(t *testing.T) {
	ctx := build(t, config.Config{Token: "tok"}, map[string]string{"BUILDKITE_REPO": "git@github.com:o/r.git", "BUILDKITE_PULL_REQUEST": "12"})
	for path, want := range map[string]any{
		"github.token": "tok", "github.repository": "o/r", "github.event.pull_request.number": 12.0,
		"github.event.issue.number": nil, "runner.debug": nil, "github.event.repository.owner.login": "o",
	} {
		if got, err := ctx.Lookup(path); err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", path, got, err, want)
		}
	}
	for _, path := range []string{"github.nope", "secrets.X", "github.event.repository"} {
		if _, err := ctx.Lookup(path); err == nil {
			t.Errorf("%s was accepted", path)
		}
	}
	for name, value := range ctx.Env() {
		if value == "tok" {
			t.Errorf("token exported as %s", name)
		}
	}
}
