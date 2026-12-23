package config

import (
	"reflect"
	"strings"
	"testing"
)

const sha = "5bef64f19d7facfb25b37b414482c7164d639639"

func lookup(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { v, ok := values[name]; return v, ok }
}

func TestParse(t *testing.T) {
	c, err := Parse(`{"uses":"actions/stale@`+sha+`","with":{"days":30,"big":12345678901234567890,"dry":true,"key":"$KEY","other":"${OTHER}","text":"costs $5 and $KEY","none":null}}`,
		lookup(map[string]string{"GITHUB_TOKEN": "tok", "KEY": "k", "OTHER": "o"}))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"days": "30", "big": "12345678901234567890", "dry": "true", "key": "k", "other": "o", "text": "costs $5 and $KEY", "none": ""}
	if !reflect.DeepEqual(c.With, want) {
		t.Errorf("with = %#v", c.With)
	}
	if c.Token != "tok" || len(c.Secrets) != 3 {
		t.Errorf("token = %q, secrets = %q", c.Token, c.Secrets)
	}
}

func TestParseRejects(t *testing.T) {
	uses := `"uses":"actions/stale@` + sha + `"`
	for raw, want := range map[string]string{
		`{}`:                                             "uses is required",
		`{"uses":"actions/stale@v9"}`:                    "full 40-character",
		`{"uses":"a/b/../../c@` + sha + `"}`:             "invalid action path",
		`{` + uses + `,"wiht":{}}`:                       "unknown field",
		`{` + uses + `,"with":{"a":[1]}}`:                "must be a string",
		`{` + uses + `,"with":{"a":"${{ secrets.X }}"}}`: "not evaluated",
		`{` + uses + `,"with":{"a":"$MISSING"}}`:         "MISSING, which is not set",
		`{` + uses + `,"annotations":"some"}`:            "annotations must be",
	} {
		if _, err := Parse(raw, lookup(nil)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", raw, err, want)
		}
	}
}

func TestParseUsesWithPath(t *testing.T) {
	u, err := ParseUses("github/codeql-action/init@" + sha)
	if err != nil || u.Repository() != "github/codeql-action" || u.Path != "init" {
		t.Fatalf("got %+v, %v", u, err)
	}
}
