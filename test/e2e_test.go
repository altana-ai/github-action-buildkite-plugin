// Package test drives hooks/command end to end with fixture actions and a stub buildkite-agent.
package test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// The hook runs an existing binary as is, so a stale one would hide a broken change.
	if out, err := exec.Command("go", "build", "-o", "../bin/github-action", "../cmd/github-action").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building the plugin: %v\n%s", err, out)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

type fixture struct {
	t           *testing.T
	server, bin string
	agentLog    string
	sha         string
	env         []string
}

func newFixture(t *testing.T, files map[string]string) *fixture {
	t.Helper()
	root := t.TempDir()
	f := &fixture{t: t, server: filepath.Join(root, "server"), bin: filepath.Join(root, "bin"), agentLog: filepath.Join(root, "agent.log")}
	repo := filepath.Join(f.server, "octo", "action")
	for name, content := range files {
		write(t, filepath.Join(repo, name), content, 0o600)
	}
	write(t, filepath.Join(f.bin, "buildkite-agent"), "#!/bin/bash\n{ echo \"CALL $*\"; cat; echo; } >> \"$AGENT_LOG\"\n", 0o700)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "fixture"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	out, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	f.sha = strings.TrimSpace(string(out))
	return f
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) command(options map[string]any) *exec.Cmd {
	f.t.Helper()
	if options["uses"] == nil {
		options["uses"] = "octo/action@" + f.sha
	}
	raw, err := json.Marshal(options)
	if err != nil {
		f.t.Fatal(err)
	}
	cmd := exec.Command("../hooks/command")
	cmd.Env = append(os.Environ(),
		"PATH="+f.bin+":"+os.Getenv("PATH"), "AGENT_LOG="+f.agentLog,
		"GITHUB_ACTION_PLUGIN_SERVER=file://"+f.server, "BUILDKITE_PLUGIN_CONFIGURATION="+string(raw),
		"BUILDKITE_REPO=git@github.com:octo/project.git", "BUILDKITE_BRANCH=main", "BUILDKITE_BUILD_NUMBER=7",
		"BUILDKITE_JOB_ID=job-1", "BUILDKITE_AGENT_ACCESS_TOKEN=agent-secret", "GITHUB_TOKEN=github-secret",
	)
	cmd.Env = append(cmd.Env, f.env...)
	return cmd
}

func (f *fixture) run(options map[string]any) (string, int) {
	f.t.Helper()
	out, err := f.command(options).CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		f.t.Fatal(err)
	}
	if exit != nil {
		return string(out), exit.ExitCode()
	}
	return string(out), 0
}

func (f *fixture) agentCalls() string {
	raw, _ := os.ReadFile(f.agentLog)
	return string(raw)
}

func contains(t *testing.T, name, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %q:\n%s", name, want, text)
		}
	}
}

func lacks(t *testing.T, name, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Errorf("%s contains %q:\n%s", name, u, text)
		}
	}
}

const phases = "name: x\ninputs:\n  repo-token: {default: '${{ github.token }}'}\nruns: {using: node20, pre: pre.js, main: main.js, post: post.js}\n"

func TestPhasesShareStateEnvAndPath(t *testing.T) {
	f := newFixture(t, map[string]string{
		"action.yml": phases,
		"pre.js":     `const fs=require('fs');fs.appendFileSync(process.env.GITHUB_STATE,'fromPre=1\n');fs.appendFileSync(process.env.GITHUB_PATH,'/added/dir\n');fs.appendFileSync(process.env.GITHUB_ENV,'ADDED=yes\nNODE_OPTIONS=--bad\n')`,
		"main.js": `const fs=require('fs');const e=process.env;
console.log('state',e.STATE_fromPre,'path',e.PATH.split(':')[0],'added',e.ADDED,'options',e.NODE_OPTIONS);
console.log('token-length',e['INPUT_REPO-TOKEN'].length,'agent',e.BUILDKITE_AGENT_ACCESS_TOKEN,'gh',e.GITHUB_TOKEN,'repo',e.GITHUB_REPOSITORY);
fs.appendFileSync(e.GITHUB_STATE,'secret<<X\na\nb\nX\n');
fs.appendFileSync(e.GITHUB_OUTPUT,'result=output-value\n');
fs.appendFileSync(e.GITHUB_STEP_SUMMARY,'# Done '+e['INPUT_REPO-TOKEN']);`,
		"post.js": `console.log('post sees', JSON.stringify(process.env.STATE_secret))`,
	})
	out, code := f.run(map[string]any{})
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	contains(t, "log", out, "state 1 path /added/dir added yes options undefined",
		"token-length 13 agent undefined gh undefined repo octo/project", `post sees "a\nb"`, "Outputs set (values hidden): result")
	lacks(t, "log", out, "output-value", "github-secret")
	contains(t, "agent calls", f.agentCalls(), "redactor add --format json", "annotate --context github-action-job-1-summary", "# Done ***")
}

func TestMaskingAndCommands(t *testing.T) {
	f := newFixture(t, map[string]string{
		"action.yml": "inputs: {key: {}}\nruns: {using: node24, main: main.js}\n",
		"main.js": `console.log('key is '+process.env.INPUT_KEY);
console.log('::add-mask::runtime-secret');console.log('now runtime-secret');console.error('stderr runtime-secret');
console.log('::group::Details');console.log('inside');console.log('::endgroup::');console.log('outside');
console.log('::stop-commands::pause-here');console.log('::error::not real');console.log('::pause-here::');
console.log('::debug::hidden');console.log('::error file=a.js,line=3::bad runtime-secret');
process.stdout.write('no newline');`,
	})
	f.env = []string{"MY_KEY=configured-secret"}
	out, code := f.run(map[string]any{"with": map[string]any{"key": "$MY_KEY"}})
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	contains(t, "log", out, "key is ***", "now ***", "stderr ***", "--- Details\ninside\n--- octo/action\noutside", "::error::not real", "a.js:3: bad ***", "no newline")
	lacks(t, "log", out, "configured-secret", "runtime-secret", "hidden")
	contains(t, "agent calls", f.agentCalls(), `{"secret":"runtime-secret"}`, "--style error", "a.js:3: bad ***")
	lacks(t, "agent calls", f.agentCalls(), "not real")
}

func TestFailures(t *testing.T) {
	tests := map[string]struct{ main, want string }{
		"exit code":             {"process.exit(3)", "the action failed: exit status 3"},
		"disabled command":      {"console.log('::set-env name=A::b')", "set-env command is disabled"},
		"malformed output file": {"require('fs').appendFileSync(process.env.GITHUB_OUTPUT,'garbage')", "unable to process the GITHUB_OUTPUT file"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, map[string]string{"action.yml": phases, "pre.js": "", "main.js": tt.main, "post.js": "console.log('cleaned up')"})
			out, code := f.run(map[string]any{})
			if code != 1 {
				t.Errorf("exit %d", code)
			}
			contains(t, "log", out, tt.want, "^^^ +++", "cleaned up")
		})
	}
}

func TestFailedPreSkipsMainButNotPost(t *testing.T) {
	f := newFixture(t, map[string]string{"action.yml": phases, "pre.js": "process.exit(1)", "main.js": "console.log('main ran')", "post.js": "console.log('post ran')"})
	out, code := f.run(map[string]any{})
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	contains(t, "log", out, "post ran")
	lacks(t, "log", out, "main ran")
}

func TestCancelRunsPostWithinTimeout(t *testing.T) {
	const (
		cooperative = "console.log('ready');setInterval(()=>{},1000)"
		stubborn    = "process.on('SIGINT',()=>{});process.on('SIGTERM',()=>{});" + cooperative
	)
	for name, tt := range map[string]struct {
		main, timeout string
		limit         time.Duration
	}{
		"cooperative":           {cooperative, "5s", 5 * time.Second},
		"stubborn":              {stubborn, "5s", 5 * time.Second},
		"stubborn long timeout": {stubborn, "2m55s", 13 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, map[string]string{"action.yml": phases, "pre.js": "", "main.js": tt.main, "post.js": "console.log('cleaned up')"})
			f.env = []string{"BUILDKITE_CANCEL_SIGNAL_TIMEOUT=" + tt.timeout}
			cmd := f.command(map[string]any{})
			log := &watcher{ready: make(chan struct{})}
			cmd.Stdout, cmd.Stderr = log, log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-log.ready:
			case <-time.After(30 * time.Second):
				t.Fatal("the action never started")
			}
			start := time.Now()
			_ = cmd.Process.Signal(syscall.SIGTERM)
			_ = cmd.Wait()
			if elapsed := time.Since(start); elapsed > tt.limit {
				t.Errorf("took %s", elapsed)
			}
			if code := cmd.ProcessState.ExitCode(); code != 143 {
				t.Errorf("exit %d", code)
			}
			contains(t, "log", log.buffer.String(), "main phase was cancelled", "cleaned up")
		})
	}
}

// watcher needs no lock: exec copies a shared stdout and stderr from one goroutine.
type watcher struct {
	buffer bytes.Buffer
	ready  chan struct{}
	seen   bool
}

func (w *watcher) Write(p []byte) (int, error) {
	n, err := w.buffer.Write(p)
	if !w.seen && strings.Contains(w.buffer.String(), "ready") {
		w.seen = true
		close(w.ready)
	}
	return n, err
}

func TestRejectsUnsupportedActions(t *testing.T) {
	f := newFixture(t, map[string]string{"action.yml": "runs: {using: composite, steps: []}\n"})
	out, code := f.run(map[string]any{})
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	contains(t, "log", out, "composite action; only JavaScript actions are supported")

	out, code = f.run(map[string]any{"uses": "octo/action@v1"})
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	contains(t, "log", out, "full 40-character commit SHA")
}
