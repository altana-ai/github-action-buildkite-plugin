// Package manifest reads the action.yml of a JavaScript action.
package manifest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/altana-ai/github-action-buildkite-plugin/internal/expr"
)

type Action struct {
	Name   string
	Inputs map[string]Input
	Runs   Runs
}

type Input struct {
	Default            yaml.Node
	DeprecationMessage string `yaml:"deprecationMessage"`
}

type Runs struct {
	Using  string
	Pre    string
	PreIf  string `yaml:"pre-if"`
	Main   string
	Post   string
	PostIf string `yaml:"post-if"`
}

func Load(dir string) (Action, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "action.yml"))
	if errors.Is(err, os.ErrNotExist) {
		raw, err = os.ReadFile(filepath.Join(dir, "action.yaml"))
	}
	if err != nil {
		return Action{}, fmt.Errorf("reading the action definition: %w", err)
	}
	var a Action
	if err := yaml.Unmarshal(raw, &a); err != nil {
		return Action{}, fmt.Errorf("parsing the action definition: %w", err)
	}
	return a, a.validate(dir)
}

func (a Action) validate(dir string) error {
	switch using := strings.ToLower(a.Runs.Using); using {
	case "node12", "node16", "node20", "node24":
	case "docker", "composite":
		return fmt.Errorf("this is a %s action; only JavaScript actions are supported", using)
	default:
		return fmt.Errorf("unsupported runs.using %q", a.Runs.Using)
	}
	if a.Runs.Main == "" {
		return errors.New("runs.main is missing")
	}
	for _, script := range []string{a.Runs.Pre, a.Runs.Main, a.Runs.Post} {
		if script == "" {
			continue
		}
		if !filepath.IsLocal(script) {
			return fmt.Errorf("script %q is outside the action", script)
		}
		if info, err := os.Stat(filepath.Join(dir, script)); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("script %q does not exist in the action", script)
		}
	}
	return nil
}

type Status struct{ Failed, Cancelled bool }

type Condition struct{ expression expr.Expression }

func ParseCondition(text string, lookup expr.Lookup) (Condition, error) {
	text = strings.TrimSpace(text)
	if inner, ok := strings.CutPrefix(text, "${{"); ok {
		text = strings.TrimSuffix(inner, "}}")
	}
	if text == "" {
		text = "always()"
	}
	e, err := expr.Parse(text, lookup)
	return Condition{e}, err
}

func (c Condition) Met(s Status) bool {
	return c.expression.Condition(map[string]bool{
		"always": true, "success": !s.Failed && !s.Cancelled, "failure": s.Failed && !s.Cancelled, "cancelled": s.Cancelled,
	})
}

// ResolveInputs merges the given inputs over the action's defaults, keyed by
// environment variable name.
func (a Action) ResolveInputs(given map[string]string, lookup expr.Lookup) (env map[string]string, warnings []string, err error) {
	env = map[string]string{}
	declared := map[string]string{}
	for name, input := range a.Inputs {
		declared[envName(name)] = name
		value, err := scalar(input.Default)
		if err != nil {
			return nil, nil, fmt.Errorf("default of input %q: %w", name, err)
		}
		if _, overridden := lookupFold(given, name); !overridden {
			if value, err = render(value, lookup); err != nil {
				return nil, nil, fmt.Errorf("default of input %q: %w", name, err)
			}
		}
		env[envName(name)] = value
	}
	for name, value := range given {
		key := envName(name)
		if original, ok := declared[key]; !ok {
			warnings = append(warnings, fmt.Sprintf("unexpected input %q", name))
		} else if message := a.Inputs[original].DeprecationMessage; message != "" {
			warnings = append(warnings, fmt.Sprintf("input %q is deprecated: %s", name, message))
		}
		env[key] = value
	}
	slices.Sort(warnings)
	return env, warnings, nil
}

func envName(input string) string {
	return "INPUT_" + strings.ToUpper(strings.ReplaceAll(input, " ", "_"))
}

func lookupFold(values map[string]string, name string) (string, bool) {
	for key, value := range values {
		if envName(key) == envName(name) {
			return value, true
		}
	}
	return "", false
}

func scalar(n yaml.Node) (string, error) {
	if n.IsZero() {
		return "", nil
	}
	if n.Kind == yaml.AliasNode {
		return scalar(*n.Alias)
	}
	if n.Kind != yaml.ScalarNode {
		return "", errors.New("must be a scalar")
	}
	switch n.ShortTag() {
	case "!!null":
		return "", nil
	case "!!bool":
		return strings.ToLower(n.Value), nil
	case "!!int", "!!float":
		var number float64
		if err := n.Decode(&number); err != nil {
			return "", err
		}
		return strconv.FormatFloat(number, 'f', -1, 64), nil
	}
	return n.Value, nil
}

var expressionPattern = regexp.MustCompile(`(?s)\$\{\{(.*?)\}\}`)

func render(text string, lookup expr.Lookup) (string, error) {
	var firstErr error
	rendered := expressionPattern.ReplaceAllStringFunc(text, func(match string) string {
		e, err := expr.Parse(expressionPattern.FindStringSubmatch(match)[1], lookup)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
			return ""
		}
		return e.String()
	})
	return rendered, firstErr
}
