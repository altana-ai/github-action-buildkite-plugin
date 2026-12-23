// Package expr evaluates the subset of GitHub Actions expressions used in action definitions.
package expr

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Lookup resolves a path such as github.token to a nil, bool, float64 or string.
type Lookup func(path string) (any, error)

// Expression is a parsed expression. Its lookups and functions were all resolved by Parse.
type Expression struct {
	root           node
	usesStatusFunc bool
}

type node func(functions map[string]bool) any

var tokenPattern = regexp.MustCompile(`^(?:'(?:[^']|'')*'|&&|\|\||==|!=|[!()]|-?(?:0x[0-9a-fA-F]+|\d+(?:\.\d+)?)|[A-Za-z_][\w-]*(?:\.[A-Za-z_][\w-]*)*)`)

var statusFunctions = map[string]bool{"always": true, "success": true, "failure": true, "cancelled": true}

// Parse resolves every lookup eagerly, so an unsupported one fails before the action starts.
func Parse(text string, lookup Lookup) (Expression, error) {
	p := parser{lookup: lookup}
	for rest := strings.TrimSpace(text); rest != ""; rest = strings.TrimSpace(rest) {
		token := tokenPattern.FindString(rest)
		if token == "" {
			return Expression{}, fmt.Errorf("unsupported expression %q", text)
		}
		p.tokens = append(p.tokens, token)
		rest = rest[len(token):]
	}
	root, err := p.or()
	if err == nil && len(p.tokens) > 0 {
		err = fmt.Errorf("unexpected %q", p.tokens[0])
	}
	if err != nil {
		return Expression{}, fmt.Errorf("unsupported expression %q: %w", text, err)
	}
	return Expression{root: root, usesStatusFunc: p.usesStatusFunc}, nil
}

func (e Expression) String() string { return toString(e.root(nil)) }

// Condition applies GitHub's rule that a condition without a status function also requires success.
func (e Expression) Condition(functions map[string]bool) bool {
	return truthy(e.root(functions)) && (e.usesStatusFunc || functions["success"])
}

type parser struct {
	tokens         []string
	lookup         Lookup
	usesStatusFunc bool
}

func (p *parser) accept(tokens ...string) string {
	for _, token := range tokens {
		if len(p.tokens) > 0 && p.tokens[0] == token {
			p.tokens = p.tokens[1:]
			return token
		}
	}
	return ""
}

func (p *parser) or() (node, error) {
	left, err := p.and()
	for err == nil && p.accept("||") != "" {
		var right node
		a := left
		right, err = p.and()
		left = func(f map[string]bool) any {
			if v := a(f); truthy(v) {
				return v
			}
			return right(f)
		}
	}
	return left, err
}

func (p *parser) and() (node, error) {
	left, err := p.equality()
	for err == nil && p.accept("&&") != "" {
		var right node
		a := left
		right, err = p.equality()
		left = func(f map[string]bool) any {
			if v := a(f); !truthy(v) {
				return v
			}
			return right(f)
		}
	}
	return left, err
}

func (p *parser) equality() (node, error) {
	left, err := p.unary()
	for err == nil {
		operator := p.accept("==", "!=")
		if operator == "" {
			break
		}
		var right node
		a := left
		right, err = p.unary()
		left = func(f map[string]bool) any { return equal(a(f), right(f)) == (operator == "==") }
	}
	return left, err
}

func (p *parser) unary() (node, error) {
	if p.accept("!") == "" {
		return p.primary()
	}
	operand, err := p.unary()
	return func(f map[string]bool) any { return !truthy(operand(f)) }, err
}

func (p *parser) primary() (node, error) {
	if p.accept("(") != "" {
		inner, err := p.or()
		if err == nil && p.accept(")") == "" {
			err = errors.New("missing )")
		}
		return inner, err
	}
	if len(p.tokens) == 0 {
		return nil, errors.New("it ends early")
	}
	token := p.tokens[0]
	p.tokens = p.tokens[1:]
	switch {
	case token[0] == '\'':
		return constant(strings.ReplaceAll(token[1:len(token)-1], "''", "'")), nil
	case token[0] == '-' || (token[0] >= '0' && token[0] <= '9'):
		return constant(toNumber(token)), nil
	case !isNameStart(token[0]):
		return nil, fmt.Errorf("unexpected %q", token)
	case token == "true", token == "false":
		return constant(token == "true"), nil
	case token == "null":
		return constant(nil), nil
	case p.accept("(") != "":
		name := strings.ToLower(token)
		if !statusFunctions[name] || p.accept(")") == "" {
			return nil, fmt.Errorf("the %s function is not supported", token)
		}
		p.usesStatusFunc = true
		return func(f map[string]bool) any { return f[name] }, nil
	}
	value, err := p.lookup(token)
	return constant(value), err
}

func constant(v any) node { return func(map[string]bool) any { return v } }

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0 && !math.IsNaN(v)
	case string:
		return v != ""
	}
	return true
}

func equal(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	left, leftIsString := a.(string)
	right, rightIsString := b.(string)
	if leftIsString && rightIsString {
		return strings.EqualFold(left, right)
	}
	return toNumber(a) == toNumber(b)
}

func toNumber(v any) float64 {
	switch v := v.(type) {
	case nil:
		return 0
	case bool:
		if v {
			return 1
		}
		return 0
	case float64:
		return v
	case string:
		text := strings.TrimSpace(v)
		if text == "" {
			return 0
		}
		if digits, ok := strings.CutPrefix(text, "0x"); ok {
			if n, err := strconv.ParseUint(digits, 16, 32); err == nil {
				return float64(n)
			}
			return math.NaN()
		}
		if n, err := strconv.ParseFloat(text, 64); err == nil {
			return n
		}
	}
	return math.NaN()
}

func toString(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}
