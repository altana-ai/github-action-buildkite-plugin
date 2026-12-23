package envfile

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := map[string]struct {
		lines []string
		want  []Pair
	}{
		"empty":              {nil, nil},
		"simple":             {[]string{"A=MY VALUE"}, []Pair{{"A", "MY VALUE"}}},
		"skips empty lines":  {[]string{"", "A=one", "", "B=two", ""}, []Pair{{"A", "one"}, {"B", "two"}}},
		"empty value":        {[]string{"A="}, []Pair{{"A", ""}}},
		"special characters": {[]string{"A==abc", "B=def=ghi", "C=jkl="}, []Pair{{"A", "=abc"}, {"B", "def=ghi"}, {"C", "jkl="}}},
		"heredoc":            {[]string{"A<<EOF", "one", "two", "three", "EOF"}, []Pair{{"A", "one\ntwo\nthree"}}},
		"heredoc empty":      {[]string{"A<<EOF", "EOF"}, []Pair{{"A", ""}}},
		"heredoc skips empty lines": {
			[]string{"", "A<<EOF", "hello", "world", "EOF", "", "B<<EOF", "HELLO", "AGAIN", "EOF", ""},
			[]Pair{{"A", "hello\nworld"}, {"B", "HELLO\nAGAIN"}},
		},
		"heredoc special characters": {
			[]string{"A<<=EOF", "hello", "one", "=EOF", "B<<<EOF", "hello", "two", "<EOF", "C<<EOF", "hello", "", "three", "", "EOF", "D<<EOF", "hello=four", "EOF", "E<<EOF", " EOF", "EOF"},
			[]Pair{{"A", "hello\none"}, {"B", "hello\ntwo"}, {"C", "hello\n\nthree\n"}, {"D", "hello=four"}, {"E", " EOF"}},
		},
		"value containing heredoc marker": {[]string{"A=x<<y"}, []Pair{{"A", "x<<y"}}},
		"byte order mark":                 {[]string{"\ufeffA=1"}, []Pair{{"A", "1"}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Parse(strings.Join(tt.lines, "\n"))
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, %v; want %#v", got, err, tt.want)
			}
		})
	}
}

func TestParseErrorsDoNotQuoteContent(t *testing.T) {
	for _, text := range []string{"hunter2", "=hunter2", "<<hunter2", "A<<", "A<<EOF\nhunter2\n", "A<<EOF\nhunter2 EOF"} {
		_, err := Parse(text)
		if err == nil {
			t.Errorf("Parse(%q) succeeded", text)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("Parse(%q) leaked content: %v", text, err)
		}
	}
}

func TestReadFileMissing(t *testing.T) {
	if pairs, err := ReadFile(filepath.Join(t.TempDir(), "missing")); pairs != nil || err != nil {
		t.Fatalf("got %v, %v", pairs, err)
	}
}
