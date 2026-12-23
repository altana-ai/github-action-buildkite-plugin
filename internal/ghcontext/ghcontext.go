// Package ghcontext describes a Buildkite job in the terms of GitHub's github and runner contexts.
package ghcontext

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/altana-ai/github-action-buildkite-plugin/internal/config"
)

type Context struct {
	github map[string]string
	runner map[string]string
	event  map[string]any
	token  string
}

var repositoryPattern = regexp.MustCompile(`[:/]([\w.-]+)/([\w.-]+?)(?:\.git)?/?$`)

func New(c config.Config, getenv func(string) string, workspace, eventPath, tempDir string) (*Context, error) {
	repository := c.Repository
	if repository == "" {
		m := repositoryPattern.FindStringSubmatch(getenv("BUILDKITE_REPO"))
		if m == nil {
			return nil, fmt.Errorf("cannot tell the GitHub repository from BUILDKITE_REPO; set the repository option")
		}
		repository = m[1] + "/" + m[2]
	}
	owner, name, ok := strings.Cut(repository, "/")
	if !ok {
		return nil, fmt.Errorf("repository must be owner/repo, not %q", repository)
	}

	branch, tag, pr := getenv("BUILDKITE_BRANCH"), getenv("BUILDKITE_TAG"), pullRequestNumber(getenv)
	ref, refName, refType := "refs/heads/"+branch, branch, "branch"
	switch {
	case pr > 0:
		refName = fmt.Sprintf("%d/merge", pr)
		ref = "refs/pull/" + refName
	case tag != "":
		ref, refName, refType = "refs/tags/"+tag, tag, "tag"
	}
	eventName := c.EventName
	if eventName == "" {
		eventName = deriveEventName(getenv("BUILDKITE_SOURCE"), pr)
	}
	retries, _ := strconv.Atoi(getenv("BUILDKITE_RETRY_COUNT"))

	ctx := &Context{token: c.Token, github: map[string]string{
		"action":            "__" + strings.NewReplacer("/", "_", "-", "_").Replace(c.Uses.Repository()),
		"action_ref":        c.Uses.SHA,
		"action_repository": c.Uses.Repository(),
		"actor":             c.Actor,
		"api_url":           "https://api.github.com",
		"event_name":        eventName,
		"event_path":        eventPath,
		"graphql_url":       "https://api.github.com/graphql",
		"job":               firstNonEmpty(getenv("BUILDKITE_STEP_KEY"), getenv("BUILDKITE_JOB_ID")),
		"ref":               ref,
		"ref_name":          refName,
		"ref_type":          refType,
		"repository":        repository,
		"repository_owner":  owner,
		"run_attempt":       strconv.Itoa(retries + 1),
		"run_id":            getenv("BUILDKITE_BUILD_NUMBER"),
		"run_number":        getenv("BUILDKITE_BUILD_NUMBER"),
		"server_url":        "https://github.com",
		"sha":               getenv("BUILDKITE_COMMIT"),
		"triggering_actor":  c.Actor,
		"workflow":          getenv("BUILDKITE_PIPELINE_SLUG"),
		"workspace":         workspace,
	}}
	if pr > 0 {
		ctx.github["head_ref"] = branch
		ctx.github["base_ref"] = getenv("BUILDKITE_PULL_REQUEST_BASE_BRANCH")
	}
	ctx.runner = map[string]string{
		"arch":        runnerArch(),
		"environment": "self-hosted",
		"name":        getenv("BUILDKITE_AGENT_NAME"),
		"os":          runnerOS(),
		"temp":        tempDir,
		"tool_cache":  tempDir + "/tool-cache",
	}
	if c.Debug {
		ctx.runner["debug"] = "1"
	}
	if c.EventPath == "" {
		ctx.event = synthesizeEvent(ctx.github, owner, name, pr)
		return ctx, nil
	}
	raw, err := os.ReadFile(c.EventPath)
	if err != nil {
		return nil, fmt.Errorf("reading event-path: %w", err)
	}
	if err := json.Unmarshal(raw, &ctx.event); err != nil {
		return nil, fmt.Errorf("parsing event-path: %w", err)
	}
	return ctx, nil
}

func (c *Context) Event() ([]byte, error) { return json.MarshalIndent(c.event, "", "  ") }

// Env leaves the token out, because GitHub's runner does not export it either.
func (c *Context) Env() map[string]string {
	env := map[string]string{"CI": "true", "GITHUB_ACTIONS": "true"}
	for prefix, values := range map[string]map[string]string{"GITHUB_": c.github, "RUNNER_": c.runner} {
		for name, value := range values {
			if value != "" {
				env[prefix+strings.ToUpper(name)] = value
			}
		}
	}
	return env
}

// Lookup implements expr.Lookup. Known values that this job lacks are nil.
func (c *Context) Lookup(path string) (any, error) {
	root, rest, _ := strings.Cut(path, ".")
	switch {
	case path == "github.token":
		return c.token, nil
	case root == "github" && strings.HasPrefix(rest, "event."):
		return lookupEvent(c.event, strings.Split(rest, ".")[1:])
	case root == "github":
		if value, ok := c.github[rest]; ok {
			return value, nil
		}
		if rest == "head_ref" || rest == "base_ref" {
			return nil, nil
		}
	case root == "runner":
		if value, ok := c.runner[rest]; ok {
			return value, nil
		}
		if rest == "debug" {
			return nil, nil
		}
	}
	return nil, fmt.Errorf("%s is not available on Buildkite", path)
}

func lookupEvent(value any, path []string) (any, error) {
	for _, key := range path {
		object, _ := value.(map[string]any)
		value = object[key]
	}
	switch v := value.(type) {
	case nil, string, float64, bool:
		return v, nil
	case int:
		return float64(v), nil
	}
	return nil, fmt.Errorf("github.event.%s is not a scalar", strings.Join(path, "."))
}

func pullRequestNumber(getenv func(string) string) int {
	number, _ := strconv.Atoi(getenv("BUILDKITE_PULL_REQUEST"))
	return number
}

func deriveEventName(source string, pr int) string {
	switch {
	case pr > 0:
		return "pull_request"
	case source == "schedule":
		return "schedule"
	case source == "webhook":
		return "push"
	}
	return "workflow_dispatch"
}

func synthesizeEvent(github map[string]string, owner, name string, pr int) map[string]any {
	event := map[string]any{"repository": map[string]any{
		"name": name, "full_name": github["repository"], "owner": map[string]any{"login": owner},
		"html_url": github["server_url"] + "/" + github["repository"],
	}}
	switch {
	case pr > 0:
		event["number"] = pr
		event["pull_request"] = map[string]any{
			"number": pr,
			"head":   map[string]any{"ref": github["head_ref"], "sha": github["sha"]},
			"base":   map[string]any{"ref": github["base_ref"]},
		}
	case github["event_name"] == "push":
		event["ref"], event["after"] = github["ref"], github["sha"]
	}
	return event
}

func runnerOS() string {
	if runtime.GOOS == "darwin" {
		return "macOS"
	}
	return "Linux"
}

func runnerArch() string {
	if runtime.GOARCH == "arm64" {
		return "ARM64"
	}
	return "X64"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
