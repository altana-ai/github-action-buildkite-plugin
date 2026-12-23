package manifest

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func load(t *testing.T, yaml string) (Action, error) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"action.yml": yaml, "main.js": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Load(dir)
}

func TestResolveInputs(t *testing.T) {
	a, err := load(t, `
inputs:
  repo-token: {default: "${{ github.token }}"}
  Some Name: {default: False}
  count: {default: 30}
  ratio: {default: 1.50}
  quoted: {default: "030"}
  empty: {}
  nothing: {default: null}
  old: {deprecationMessage: use new}
  overridden: {default: "${{ toJSON(a) }}"}
runs: {using: node20, main: main.js}
`)
	if err != nil {
		t.Fatal(err)
	}
	env, warnings, err := a.ResolveInputs(
		map[string]string{"OVERRIDDEN": "x", "old": "y", "extra": "z"},
		func(path string) (any, error) { return "<" + path + ">", nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"INPUT_REPO-TOKEN": "<github.token>", "INPUT_SOME_NAME": "false", "INPUT_COUNT": "30", "INPUT_RATIO": "1.5",
		"INPUT_QUOTED": "030", "INPUT_EMPTY": "", "INPUT_NOTHING": "", "INPUT_OLD": "y", "INPUT_OVERRIDDEN": "x", "INPUT_EXTRA": "z",
	}
	if !reflect.DeepEqual(env, want) {
		t.Errorf("env = %#v", env)
	}
	if !reflect.DeepEqual(warnings, []string{`input "old" is deprecated: use new`, `unexpected input "extra"`}) {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestResolveInputsRejectsExpressions(t *testing.T) {
	for _, expression := range []string{"a.b || c.d", "github", "github.unknown", "toJSON(github)"} {
		a, err := load(t, "inputs: {x: {default: '${{ "+expression+" }}'}}\nruns: {using: node24, main: main.js}")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := a.ResolveInputs(nil, func(string) (any, error) { return nil, errors.New("unknown") }); err == nil {
			t.Errorf("%q was accepted", expression)
		}
	}
}

func TestLoadRejects(t *testing.T) {
	for runs, want := range map[string]string{
		"{using: composite, steps: []}":      "composite action",
		"{using: docker, image: Dockerfile}": "docker action",
		"{using: node99, main: main.js}":     "unsupported runs.using",
		"{using: node24}":                    "runs.main is missing",
		"{using: node24, main: ../main.js}":  "outside the action",
		"{using: node24, main: missing.js}":  "does not exist",
	} {
		if _, err := load(t, "runs: "+runs); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", runs, err, want)
		}
	}
}

func TestConditionStatuses(t *testing.T) {
	statuses := []Status{{}, {Failed: true}, {Cancelled: true}}
	for text, want := range map[string][3]bool{
		"":                       {true, true, true},
		"${{ success() }}":       {true, false, false},
		"failure()":              {false, true, false},
		"cancelled()":            {false, false, true},
		"success() || failure()": {true, true, false},
	} {
		c, err := ParseCondition(text, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i, status := range statuses {
			if got := c.Met(status); got != want[i] {
				t.Errorf("%q with %+v = %v", text, status, got)
			}
		}
	}
}
