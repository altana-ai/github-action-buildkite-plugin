package command

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	known := func(name string) bool { return name == "do-something" }
	type props = map[string]string
	tests := map[string]struct {
		line string
		want Command
		ok   bool
	}{
		"property and data":        {"::do-something k1=v1,::msg", Command{"do-something", props{"k1": "v1"}, "msg"}, true},
		"bare":                     {"::do-something::", Command{"do-something", props{}, ""}, true},
		"escapes":                  {"::do-something k1=;=%2C=%0D=%0A=]=%3A,::;-%0D-%0A-]-:-,", Command{"do-something", props{"k1": ";=,=\r=\n=]=:"}, ";-\r-\n-]-:-,"}, true},
		"double escapes":           {"::do-something k1=;=%252C=%250D=%250A=]=%253A,::;-%250D-%250A-]-:-,", Command{"do-something", props{"k1": ";=%2C=%0D=%0A=]=%3A"}, ";-%0D-%0A-]-:-,"}, true},
		"empty properties":         {"::do-something k1=,k2=,::", Command{"do-something", props{}, ""}, true},
		"leading space":            {"   ::do-something k1=v1,::msg", Command{"do-something", props{"k1": "v1"}, "msg"}, true},
		"leading text":             {"   >>>   ::do-something k1=v1,::msg", Command{}, false},
		"case insensitive name":    {"::Do-Something::x", Command{"do-something", props{}, "x"}, true},
		"unknown":                  {"::other::x", Command{}, false},
		"unterminated":             {"::do-something", Command{}, false},
		"legacy":                   {"##[do-something k1=v1;]msg", Command{"do-something", props{"k1": "v1"}, "msg"}, true},
		"legacy bare":              {"##[do-something]", Command{"do-something", props{}, ""}, true},
		"legacy escapes":           {"##[do-something k1=%3B=%0D=%0A=%5D;]%3B-%0D-%0A-%5D", Command{"do-something", props{"k1": ";=\r=\n=]"}, ";-\r-\n-]"}, true},
		"legacy double escapes":    {"##[do-something k1=%253B=%250D=%250A=%255D;]%253B-%250D-%250A-%255D", Command{"do-something", props{"k1": "%3B=%0D=%0A=%5D"}, "%3B-%0D-%0A-%5D"}, true},
		"legacy empty properties":  {"##[do-something k1=;k2=;]", Command{"do-something", props{}, ""}, true},
		"legacy with leading text": {">>>   ##[do-something k1=v1;]msg", Command{"do-something", props{"k1": "v1"}, "msg"}, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := Parse(tt.line, known)
			if ok != tt.ok || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Parse(%q) = %#v, %v; want %#v, %v", tt.line, got, ok, tt.want, tt.ok)
			}
		})
	}
}
