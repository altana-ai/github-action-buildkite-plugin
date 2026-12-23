// Package envfile parses the files behind GITHUB_OUTPUT, GITHUB_ENV and GITHUB_STATE.
package envfile

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

type Pair struct{ Key, Value string }

func ReadFile(path string) ([]Pair, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(string(raw))
}

// Parse returns the pairs read before any error. Its errors never quote file
// content, which may be secret.
func Parse(text string) ([]Pair, error) {
	rest := strings.TrimPrefix(text, "\ufeff")
	var pairs []Pair
	for number := 1; rest != ""; number++ {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		if line == "" {
			continue
		}
		equals, heredoc := strings.Index(line, "="), strings.Index(line, "<<")
		switch {
		case equals >= 0 && (heredoc < 0 || equals < heredoc):
			if equals == 0 {
				return pairs, fmt.Errorf("line %d: name must not be empty", number)
			}
			pairs = append(pairs, Pair{line[:equals], line[equals+1:]})
		case heredoc >= 0:
			key, delimiter := line[:heredoc], line[heredoc+2:]
			if key == "" || delimiter == "" {
				return pairs, fmt.Errorf("line %d: name and delimiter must not be empty", number)
			}
			value, remaining, lines, err := readHeredoc(rest, delimiter)
			if err != nil {
				return pairs, fmt.Errorf("line %d: %w", number, err)
			}
			pairs = append(pairs, Pair{key, value})
			rest, number = remaining, number+lines
		default:
			return pairs, fmt.Errorf("line %d: expected NAME=value or NAME<<delimiter", number)
		}
	}
	return pairs, nil
}

func readHeredoc(text, delimiter string) (value, rest string, lines int, err error) {
	var body []string
	for text != "" {
		line, remaining, terminated := strings.Cut(text, "\n")
		lines++
		if line == delimiter {
			return strings.Join(body, "\n"), remaining, lines, nil
		}
		if !terminated {
			return "", "", lines, errors.New("matching delimiter not found before the last line, which has no newline")
		}
		body, text = append(body, line), remaining
	}
	return "", "", lines, errors.New("matching delimiter not found")
}
