// Package runner executes the pre, main and post phases of a JavaScript action.
package runner

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/altana-ai/github-action-buildkite-plugin/internal/envfile"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/manifest"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/mask"
)

const summarySizeLimit = 1024 * 1024

type Agent interface {
	Redact(secret string) error
	Annotate(context, style, body string) error
}

type Runner struct {
	Action      manifest.Action
	PreIf       manifest.Condition
	PostIf      manifest.Condition
	ActionDir   string
	Label       string
	Node        string
	Workspace   string
	TempDir     string
	UserEnv     map[string]string
	ContextEnv  map[string]string
	Inputs      map[string]string
	Masker      *mask.Masker
	Agent       Agent
	Out         io.Writer
	Annotations string
	AnnotateKey string
	Debug       bool
	// CancelTimeout is how long the Buildkite agent waits after a cancel before it kills the job.
	CancelTimeout time.Duration

	output      *output
	addedEnv    map[string]string
	addedPath   []string
	summary     strings.Builder
	cancelledAt time.Time
}

// Run returns whether each phase succeeded and whether the job was cancelled.
func (r *Runner) Run(ctx context.Context) manifest.Status {
	r.output = newOutput(r.Out, r.Masker, r.Agent, r.Label, r.Debug)
	r.addedEnv = map[string]string{}
	stop := context.AfterFunc(ctx, func() { r.output.locked(func() { r.cancelledAt = time.Now() }) })
	defer stop()

	var status manifest.Status
	runs := r.Action.Runs
	if runs.Pre != "" && r.PreIf.Met(status) {
		r.phase(ctx, "pre", runs.Pre, "--- Pre "+r.Label, &status)
	}
	if !status.Failed && !status.Cancelled {
		r.phase(ctx, "main", runs.Main, "+++ "+r.Label, &status)
	}
	if runs.Post != "" && r.PostIf.Met(status) {
		postCtx, cancel := r.postContext(ctx, status)
		defer cancel()
		r.phase(postCtx, "post", runs.Post, "--- Post "+r.Label, &status)
	}
	r.annotate()
	return status
}

// postContext outlives a cancelled job so cleanup can finish before the agent's deadline.
func (r *Runner) postContext(ctx context.Context, status manifest.Status) (context.Context, context.CancelFunc) {
	if !status.Cancelled {
		return context.WithCancel(ctx)
	}
	var deadline time.Time
	r.output.locked(func() { deadline = r.cancelledAt.Add(r.CancelTimeout * 9 / 10) })
	return context.WithDeadline(context.WithoutCancel(ctx), deadline)
}

func (r *Runner) phase(ctx context.Context, name, script, header string, status *manifest.Status) {
	r.output.locked(func() {
		r.output.groupEnded = false
		r.output.failed = false
		r.output.stopToken = ""
		r.output.errorReported = false
		r.output.print(header)
	})
	files, err := newCommandFiles(r.TempDir, name)
	if err == nil {
		err = r.execute(ctx, filepath.Join(r.ActionDir, script), r.environment(files))
	}
	r.output.locked(func() {
		if ctx.Err() != nil {
			status.Cancelled = true
			r.output.print(fmt.Sprintf("The %s phase was cancelled.", name))
		} else if err != nil {
			r.output.failOnce(err)
		}
		r.readCommandFiles(files)
		if r.output.failed {
			status.Failed = true
			r.output.print("^^^ +++")
		}
	})
}

func (r *Runner) environment(files map[string]string) []string {
	env := map[string]string{}
	maps.Copy(env, inheritedEnv())
	maps.Copy(env, r.UserEnv)
	maps.Copy(env, r.addedEnv)
	r.output.locked(func() {
		for name, value := range r.output.state {
			env["STATE_"+name] = value
		}
	})
	maps.Copy(env, r.Inputs)
	maps.Copy(env, r.ContextEnv)
	maps.Copy(env, files)
	for _, dir := range r.addedPath {
		env["PATH"] = dir + string(os.PathListSeparator) + env["PATH"]
	}
	list := make([]string, 0, len(env))
	for name, value := range env {
		list = append(list, name+"="+value)
	}
	slices.Sort(list)
	return list
}

// inheritedEnv is an allowlist, so the action never sees the agent token or unrelated secrets.
func inheritedEnv() map[string]string {
	env := map[string]string{}
	for _, name := range []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
	} {
		if value, ok := os.LookupEnv(name); ok {
			env[name] = value
		}
	}
	return env
}

func newCommandFiles(tempDir, phase string) (map[string]string, error) {
	files := map[string]string{}
	for _, name := range []string{"OUTPUT", "ENV", "PATH", "STATE", "STEP_SUMMARY"} {
		path := filepath.Join(tempDir, phase+"_"+strings.ToLower(name))
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			return nil, err
		}
		files["GITHUB_"+name] = path
	}
	return files, nil
}

func (r *Runner) readCommandFiles(files map[string]string) {
	read := func(name string, use func(envfile.Pair)) {
		pairs, err := envfile.ReadFile(files["GITHUB_"+name])
		for _, pair := range pairs {
			use(pair)
		}
		if err != nil {
			r.output.fail(fmt.Errorf("unable to process the GITHUB_%s file: %w", name, err))
		}
	}
	read("ENV", func(p envfile.Pair) {
		if !strings.EqualFold(p.Key, "NODE_OPTIONS") {
			r.addedEnv[p.Key] = p.Value
		}
	})
	read("STATE", func(p envfile.Pair) { r.output.state[p.Key] = p.Value })
	read("OUTPUT", func(p envfile.Pair) { r.output.outputs[p.Key] = p.Value })

	if raw, err := os.ReadFile(files["GITHUB_PATH"]); err == nil {
		for line := range strings.Lines(string(raw)) {
			if dir := strings.TrimRight(line, "\r\n"); dir != "" {
				r.addedPath = append(slices.DeleteFunc(r.addedPath, func(d string) bool { return d == dir }), dir)
			}
		}
	}
	if raw, err := os.ReadFile(files["GITHUB_STEP_SUMMARY"]); err == nil {
		r.summary.Write(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		r.output.fail(fmt.Errorf("reading the step summary: %w", err))
	}
}

func (r *Runner) annotate() {
	r.output.locked(func() {
		// Values stay hidden because some actions put their token in an output.
		if names := slices.Sorted(maps.Keys(r.output.outputs)); len(names) > 0 {
			r.output.print("Outputs set (values hidden): " + strings.Join(names, ", "))
		}
		if body, style := r.issuesBody(); body != "" {
			r.sendAnnotation("issues", style, body)
		}
		switch summary := r.Masker.Mask(r.summary.String()); {
		case strings.TrimSpace(summary) == "":
		case len(summary) > summarySizeLimit:
			r.output.print("Warning: the step summary is over 1 MiB, so it was not published.")
		default:
			r.sendAnnotation("summary", "info", summary)
		}
	})
}

func (r *Runner) issuesBody() (body, style string) {
	var b strings.Builder
	style = "info"
	for _, i := range r.output.issues {
		if r.Annotations == "none" || (r.Annotations == "errors" && i.level != "error") {
			continue
		}
		if i.level == "error" || (i.level == "warning" && style == "info") {
			style = i.level
		}
		text := i.message
		if i.location != "" {
			text = i.location + ": " + text
		}
		fmt.Fprintf(&b, "<p><strong>%s</strong></p>\n<pre class=\"term\"><code>%s</code></pre>\n\n", i.level, html.EscapeString(r.Masker.Mask(text)))
	}
	if b.Len() == 0 {
		return "", style
	}
	return "<p>" + html.EscapeString(r.Label) + "</p>\n" + b.String(), style
}

func (r *Runner) sendAnnotation(kind, style, body string) {
	if err := r.Agent.Annotate(r.AnnotateKey+"-"+kind, style, body); err != nil {
		r.output.print("Warning: could not create the " + kind + " annotation: " + err.Error())
	}
}
