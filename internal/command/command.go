// Package command parses GitHub Actions workflow commands such as ::add-mask::.
package command

import "strings"

type Command struct {
	Name       string
	Properties map[string]string
	Data       string
}

// The order matters: %25 is decoded last so that %250A yields the text %0A.
var (
	dataUnescaper     = []string{"%0D", "\r", "%0A", "\n", "%25", "%"}
	propertyUnescaper = []string{"%0D", "\r", "%0A", "\n", "%3A", ":", "%2C", ",", "%25", "%"}
	legacyUnescaper   = []string{"%3B", ";", "%0D", "\r", "%0A", "\n", "%5D", "]", "%25", "%"}
)

// Parse recognizes both the ::name:: and the legacy ##[name] forms.
func Parse(line string, known func(name string) bool) (Command, bool) {
	if c, ok := parseCurrent(line, known); ok {
		return c, true
	}
	return parseLegacy(line, known)
}

func parseCurrent(line string, known func(string) bool) (Command, bool) {
	rest, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), "::")
	if !ok {
		return Command{}, false
	}
	info, data, ok := strings.Cut(rest, "::")
	if !ok {
		return Command{}, false
	}
	return build(info, data, ",", known, propertyUnescaper, dataUnescaper)
}

func parseLegacy(line string, known func(string) bool) (Command, bool) {
	_, rest, ok := strings.Cut(line, "##[")
	if !ok {
		return Command{}, false
	}
	info, data, ok := strings.Cut(rest, "]")
	if !ok {
		return Command{}, false
	}
	return build(info, data, ";", known, legacyUnescaper, legacyUnescaper)
}

func build(info, data, separator string, known func(string) bool, propertyPairs, dataPairs []string) (Command, bool) {
	name, properties, _ := strings.Cut(info, " ")
	name = strings.ToLower(name)
	if !known(name) {
		return Command{}, false
	}
	c := Command{Name: name, Properties: map[string]string{}, Data: unescape(data, dataPairs)}
	for _, property := range strings.Split(strings.TrimSpace(properties), separator) {
		key, value, _ := strings.Cut(property, "=")
		if key != "" && value != "" {
			c.Properties[strings.ToLower(key)] = unescape(value, propertyPairs)
		}
	}
	return c, true
}

func unescape(s string, pairs []string) string {
	for i := 0; i < len(pairs); i += 2 {
		s = strings.ReplaceAll(s, pairs[i], pairs[i+1])
	}
	return s
}
