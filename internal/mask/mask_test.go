package mask

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestMaskHidesSecretAndEncodings(t *testing.T) {
	secret := `p@ss "word"&<more>/+stuff`
	m := New()
	m.Add(secret)
	quoted, _ := json.Marshal(secret)
	for name, text := range map[string]string{
		"raw":   secret,
		"json":  string(quoted),
		"query": url.QueryEscape(secret),
	} {
		if got := m.Mask("x " + text); strings.Contains(got, "ss") {
			t.Errorf("%s leaked: %s", name, got)
		}
	}
	for _, prefix := range []string{"", "a", "ab", "user:"} {
		encoded := base64.StdEncoding.EncodeToString([]byte(prefix + secret))
		if m.Mask(encoded) == encoded {
			t.Errorf("base64 after prefix %q was not masked", prefix)
		}
	}
}

func TestMaskLinesAndLongestFirst(t *testing.T) {
	m := New()
	m.Add("abc")
	m.Add("abcdef")
	m.Add("first line\n  second line\r\n")
	for text, want := range map[string]string{"abcdef": "***", "x second line": "x ***", "plain": "plain"} {
		if got := m.Mask(text); got != want {
			t.Errorf("Mask(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestMaskIgnoresBlank(t *testing.T) {
	m := New()
	m.Add("")
	m.Add(" \n ")
	if got := m.Mask("a b"); got != "a b" {
		t.Fatalf("got %q", got)
	}
}
