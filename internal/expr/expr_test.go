package expr

import (
	"fmt"
	"testing"
)

func lookup(path string) (any, error) {
	values := map[string]any{"github.token": "tok", "github.server_url": "https://github.com", "runner.debug": nil, "github.event.number": 12.0}
	v, ok := values[path]
	if !ok {
		return nil, fmt.Errorf("%s is not available", path)
	}
	return v, nil
}

func TestString(t *testing.T) {
	for text, want := range map[string]string{
		"github.token":        "tok",
		"runner.debug":        "",
		"runner.debug == '1'": "false",
		"github.server_url == 'https://github.com' && github.token || ''": "tok",
		"github.server_url == 'https://ghe' && github.token || 'none'":    "none",
		"'It''s'":                "It's",
		"'ABC' == 'abc'":         "true",
		"null == 0":              "true",
		"null == ''":             "true",
		"true == 1":              "true",
		"'1' == 1":               "true",
		"'x' == 0":               "false",
		"'0x10' == 16":           "true",
		"github.event.number":    "12",
		"!(true && false)":       "true",
		"true || false && false": "true",
		"!github.token != true":  "true",
		"1.50":                   "1.5",
	} {
		e, err := Parse(text, lookup)
		if err != nil || e.String() != want {
			t.Errorf("%s: got %v, want %q", text, err, want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, text := range []string{"", "a.b", "github.token ||", "(true", "true)", "toJSON(github.token)", "1 < 2", "github.event.commits[0]", "false && a.b", "true true"} {
		if _, err := Parse(text, lookup); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
}

func TestCondition(t *testing.T) {
	ok := map[string]bool{"always": true, "success": true}
	failed := map[string]bool{"always": true, "failure": true}
	for text, want := range map[string][2]bool{
		"always()":                            {true, true},
		"success()":                           {true, false},
		"failure()":                           {false, true},
		"!cancelled()":                        {true, true},
		"github.token == 'tok'":               {true, false},
		"always() && github.token == 'other'": {false, false},
	} {
		e, err := Parse(text, lookup)
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]bool{e.Condition(ok), e.Condition(failed)}; got != want {
			t.Errorf("%s = %v, want %v", text, got, want)
		}
	}
}
