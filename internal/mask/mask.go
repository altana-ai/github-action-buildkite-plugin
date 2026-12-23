// Package mask hides registered secrets, and common encodings of them, in text.
package mask

import (
	"encoding/base64"
	"encoding/json"
	"html"
	"net/url"
	"sort"
	"strings"
	"sync"
)

type Masker struct {
	mu       sync.RWMutex
	values   map[string]struct{}
	replacer *strings.Replacer
}

func New() *Masker {
	return &Masker{values: map[string]struct{}{}, replacer: strings.NewReplacer()}
}

// Add registers the secret and each of its lines, since output is masked line by line.
func (m *Masker) Add(secret string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addEncodings(secret)
	for _, line := range strings.FieldsFunc(secret, func(r rune) bool { return r == '\r' || r == '\n' }) {
		m.addEncodings(strings.TrimSpace(line))
	}

	// Longest first, so a secret containing a shorter one is hidden whole.
	values := make([]string, 0, len(m.values))
	for v := range m.values {
		values = append(values, v)
	}
	sort.Slice(values, func(i, j int) bool {
		if len(values[i]) != len(values[j]) {
			return len(values[i]) > len(values[j])
		}
		return values[i] < values[j]
	})
	pairs := make([]string, 0, 2*len(values))
	for _, v := range values {
		pairs = append(pairs, v, "***")
	}
	m.replacer = strings.NewReplacer(pairs...)
}

func (m *Masker) Mask(s string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.replacer.Replace(s)
}

func (m *Masker) addEncodings(secret string) {
	if strings.TrimSpace(secret) == "" {
		return
	}
	quoted, _ := json.Marshal(secret)
	for _, v := range []string{
		secret,
		string(quoted[1 : len(quoted)-1]),
		jsonWithoutHTMLEscapes(secret),
		url.QueryEscape(secret),
		strings.ReplaceAll(url.QueryEscape(secret), "+", "%20"),
		html.EscapeString(secret),
		base64.StdEncoding.EncodeToString([]byte(secret)),
		shiftedBase64(secret, 1),
		shiftedBase64(secret, 2),
	} {
		if v != "" {
			m.values[v] = struct{}{}
		}
	}
}

func jsonWithoutHTMLEscapes(secret string) string {
	var b strings.Builder
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(secret)
	quoted := strings.TrimSuffix(b.String(), "\n")
	return quoted[1 : len(quoted)-1]
}

// shiftedBase64 finds secrets encoded after a prefix, as in base64("user:password").
func shiftedBase64(secret string, shift int) string {
	if len(secret) <= shift {
		return ""
	}
	return base64.StdEncoding.EncodeToString([]byte(secret[shift:]))
}
