// Command github-action runs a JavaScript GitHub Action inside a Buildkite job.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/altana-ai/github-action-buildkite-plugin/internal/config"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/fetch"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/ghcontext"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/manifest"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/mask"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/runner"
)

const (
	exitCancelled        = 128 + int(syscall.SIGTERM)
	fetchTimeout         = 2 * time.Minute
	defaultCancelTimeout = 9 * time.Second
	// GitHub's runner runs every JavaScript action on this version, whatever the action declares.
	requiredNode = "v24."
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	masker := mask.New()
	status, err := run(ctx, masker)
	switch {
	case status.Cancelled || ctx.Err() != nil:
		os.Exit(exitCancelled)
	case err != nil:
		fmt.Fprintln(os.Stderr, "^^^ +++\nError:", masker.Mask(err.Error()))
		os.Exit(1)
	case status.Failed:
		os.Exit(1)
	}
}

func run(ctx context.Context, masker *mask.Masker) (manifest.Status, error) {
	var none manifest.Status
	c, err := config.Parse(os.Getenv("BUILDKITE_PLUGIN_CONFIGURATION"), os.LookupEnv)
	if err != nil {
		return none, err
	}
	agent := buildkiteAgent{}
	for _, secret := range c.Secrets {
		masker.Add(secret)
		if err := agent.Redact(secret); err != nil {
			fmt.Println("Warning: could not register a secret with the Buildkite redactor:", err)
		}
	}
	if err := checkNode(ctx, c.Node); err != nil {
		return none, err
	}
	workspace, err := os.Getwd()
	if err != nil {
		return none, err
	}
	temp, err := os.MkdirTemp("", "github-action-")
	if err != nil {
		return none, err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	source, runnerTemp, files := filepath.Join(temp, "action"), filepath.Join(temp, "temp"), filepath.Join(temp, "files")
	for _, dir := range []string{source, runnerTemp, files} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return none, err
		}
	}

	fmt.Println("--- Fetching", c.Uses)
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	fetcher := fetch.Fetcher{ServerURL: actionServer(), Attempts: 5, Backoff: 2 * time.Second}
	if err := fetcher.Fetch(fetchCtx, c.Uses.Repository(), c.Uses.SHA, source); err != nil {
		return none, err
	}
	actionDir := filepath.Join(source, c.Uses.Path)
	action, err := manifest.Load(actionDir)
	if err != nil {
		return none, fmt.Errorf("%s: %w", c.Uses, err)
	}

	eventPath := filepath.Join(files, "event.json")
	github, err := ghcontext.New(c, os.Getenv, workspace, eventPath, runnerTemp)
	if err != nil {
		return none, err
	}
	event, err := github.Event()
	if err != nil {
		return none, err
	}
	if err := os.WriteFile(eventPath, event, 0o600); err != nil {
		return none, err
	}
	preIf, err := manifest.ParseCondition(action.Runs.PreIf, github.Lookup)
	if err != nil {
		return none, fmt.Errorf("pre-if: %w", err)
	}
	postIf, err := manifest.ParseCondition(action.Runs.PostIf, github.Lookup)
	if err != nil {
		return none, fmt.Errorf("post-if: %w", err)
	}
	inputs, warnings, err := action.ResolveInputs(c.With, github.Lookup)
	if err != nil {
		return none, err
	}
	for _, warning := range warnings {
		fmt.Println("Warning:", masker.Mask(warning))
	}

	r := runner.Runner{
		Action: action, PreIf: preIf, PostIf: postIf, ActionDir: actionDir, Label: c.Uses.Repository(), Node: c.Node, Workspace: workspace, TempDir: files,
		UserEnv: c.Env, ContextEnv: github.Env(), Inputs: inputs, Masker: masker, Agent: agent, Out: os.Stdout,
		Annotations: c.Annotations, AnnotateKey: "github-action-" + os.Getenv("BUILDKITE_JOB_ID"), Debug: c.Debug,
		CancelTimeout: cancelTimeout(os.Getenv("BUILDKITE_CANCEL_SIGNAL_TIMEOUT")),
	}
	return r.Run(ctx), nil
}

func checkNode(ctx context.Context, node string) error {
	out, err := exec.CommandContext(ctx, node, "--version").Output()
	if err != nil {
		return fmt.Errorf("running %s --version: %w", node, err)
	}
	if version := strings.TrimSpace(string(out)); !strings.HasPrefix(version, requiredNode) {
		return fmt.Errorf("GitHub runs JavaScript actions on Node 24, but %s is %s; install it or set the node option", node, version)
	}
	return nil
}

func actionServer() string {
	if server := os.Getenv("GITHUB_ACTION_PLUGIN_SERVER"); server != "" {
		return server
	}
	return "https://github.com"
}

func cancelTimeout(value string) time.Duration {
	if d, err := time.ParseDuration(value); err == nil && d > 0 {
		return d
	}
	return defaultCancelTimeout
}

type buildkiteAgent struct{}

func (buildkiteAgent) Redact(secret string) error {
	body, err := json.Marshal(map[string]string{"secret": secret})
	if err != nil {
		return err
	}
	return runAgent(body, "redactor", "add", "--format", "json")
}

func (buildkiteAgent) Annotate(key, style, body string) error {
	return runAgent([]byte(body), "annotate", "--context", key, "--style", style)
}

func runAgent(stdin []byte, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "buildkite-agent", args...)
	cmd.Stdin = bytes.NewReader(stdin)
	if err := cmd.Run(); err != nil {
		return errors.Join(fmt.Errorf("buildkite-agent %s", args[0]), err)
	}
	return nil
}
