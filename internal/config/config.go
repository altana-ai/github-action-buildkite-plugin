// Package config reads the plugin's options from BUILDKITE_PLUGIN_CONFIGURATION.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

type Config struct {
	Uses        Uses
	With        map[string]string
	Env         map[string]string
	Token       string
	Repository  string
	EventName   string
	EventPath   string
	Actor       string
	Node        string
	Annotations string
	Debug       bool
	// Secrets holds every value that was read from an environment variable.
	Secrets []string
}

type Uses struct{ Owner, Repo, Path, SHA string }

func (u Uses) Repository() string { return u.Owner + "/" + u.Repo }

func (u Uses) String() string { return path.Join(u.Repository(), u.Path) + "@" + u.SHA }

type options struct {
	Uses        string         `json:"uses"`
	With        map[string]any `json:"with"`
	Env         map[string]any `json:"env"`
	TokenEnv    string         `json:"token-env"`
	Repository  string         `json:"repository"`
	EventName   string         `json:"event-name"`
	EventPath   string         `json:"event-path"`
	Actor       string         `json:"actor"`
	Node        string         `json:"node"`
	Annotations string         `json:"annotations"`
	Debug       bool           `json:"debug"`
}

func Parse(raw string, lookupEnv func(string) (string, bool)) (Config, error) {
	o := options{TokenEnv: "GITHUB_TOKEN", Node: "node", Annotations: "errors"}
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&o); err != nil {
		return Config{}, fmt.Errorf("invalid plugin configuration: %w", err)
	}
	uses, err := ParseUses(o.Uses)
	if err != nil {
		return Config{}, err
	}
	switch o.Annotations {
	case "none", "errors", "all":
	default:
		return Config{}, fmt.Errorf("annotations must be none, errors or all, not %q", o.Annotations)
	}
	c := Config{
		Uses: uses, Repository: o.Repository, EventName: o.EventName, EventPath: o.EventPath,
		Actor: o.Actor, Node: o.Node, Annotations: o.Annotations, Debug: o.Debug,
	}
	if c.With, err = c.expand("with", o.With, lookupEnv); err != nil {
		return Config{}, err
	}
	if c.Env, err = c.expand("env", o.Env, lookupEnv); err != nil {
		return Config{}, err
	}
	if token, ok := lookupEnv(o.TokenEnv); ok && token != "" {
		c.Token = token
		c.Secrets = append(c.Secrets, token)
	}
	return c, nil
}

var (
	usesPattern      = regexp.MustCompile(`^([\w.-]+)/([\w.-]+)(?:/([^@]+))?@([0-9a-f]{40})$`)
	referencePattern = regexp.MustCompile(`^\$(?:([A-Za-z_]\w*)|\{([A-Za-z_]\w*)\})$`)
)

func ParseUses(s string) (Uses, error) {
	if s == "" {
		return Uses{}, errors.New("uses is required")
	}
	m := usesPattern.FindStringSubmatch(s)
	if m == nil {
		return Uses{}, fmt.Errorf("uses must be owner/repo@<full 40-character commit SHA>, not %q", s)
	}
	if m[3] != "" && (path.Clean(m[3]) != m[3] || strings.HasPrefix(m[3], "..") || path.IsAbs(m[3])) {
		return Uses{}, fmt.Errorf("invalid action path %q", m[3])
	}
	return Uses{Owner: m[1], Repo: m[2], Path: m[3], SHA: m[4]}, nil
}

func (c *Config) expand(section string, values map[string]any, lookupEnv func(string) (string, bool)) (map[string]string, error) {
	expanded := make(map[string]string, len(values))
	for name, value := range values {
		var text string
		switch v := value.(type) {
		case nil:
		case string:
			text = v
		case bool, json.Number:
			text = fmt.Sprint(v)
		default:
			return nil, fmt.Errorf("%s.%s must be a string, number or boolean", section, name)
		}
		if strings.Contains(text, "${{") {
			return nil, fmt.Errorf("%s.%s contains a ${{ }} expression, which is not evaluated here; use $$VARIABLE", section, name)
		}
		if m := referencePattern.FindStringSubmatch(text); m != nil {
			variable := m[1] + m[2]
			resolved, ok := lookupEnv(variable)
			if !ok {
				return nil, fmt.Errorf("%s.%s refers to %s, which is not set", section, name, variable)
			}
			text = resolved
			c.Secrets = append(c.Secrets, resolved)
		}
		expanded[name] = text
	}
	return expanded, nil
}
