package runner

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/altana-ai/github-action-buildkite-plugin/internal/command"
	"github.com/altana-ai/github-action-buildkite-plugin/internal/mask"
)

const stopCommands = "stop-commands"

type issue struct{ level, location, message string }

// output interprets the workflow commands an action prints and masks everything else.
type output struct {
	mu        sync.Mutex
	out       io.Writer
	masker    *mask.Masker
	agent     Agent
	label     string
	debug     bool
	handlers  map[string]func(command.Command) error
	stopToken string
	echo      bool
	// groupEnded defers a new section header until a line needs one, as Buildkite groups have no end marker.
	groupEnded     bool
	matcherSkipped bool
	failed         bool
	errorReported  bool
	issues         []issue
	state          map[string]string
	outputs        map[string]string
}

func newOutput(out io.Writer, masker *mask.Masker, agent Agent, label string, debug bool) *output {
	o := &output{out: out, masker: masker, agent: agent, label: label, debug: debug, state: map[string]string{}, outputs: map[string]string{}}
	issueHandler := func(c command.Command) error {
		o.report(c.Name, location(c.Properties), c.Data)
		return nil
	}
	disabled := func(c command.Command) error {
		return fmt.Errorf("the %s command is disabled; the action must write to its GITHUB_ENV or GITHUB_PATH file", c.Name)
	}
	o.handlers = map[string]func(command.Command) error{
		"add-mask": func(c command.Command) error { o.addMask(c.Data); return nil },
		"debug": func(c command.Command) error {
			o.debugf("%s", c.Data)
			return nil
		},
		"notice":  issueHandler,
		"warning": issueHandler,
		"error":   issueHandler,
		"group": func(c command.Command) error {
			o.groupEnded = false
			o.print("--- " + c.Data)
			return nil
		},
		"endgroup":       func(command.Command) error { o.groupEnded = true; return nil },
		"save-state":     func(c command.Command) error { return store(o.state, c) },
		"set-output":     func(c command.Command) error { return store(o.outputs, c) },
		"set-env":        disabled,
		"add-path":       disabled,
		"add-matcher":    func(command.Command) error { o.skipMatcher(); return nil },
		"remove-matcher": func(command.Command) error { return nil },
		"echo":           o.setEcho,
	}
	return o
}

func (o *output) handle(line string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	c, ok := command.Parse(line, o.isKnown)
	switch {
	case !ok:
		o.printLine(line)
	case o.stopToken != "":
		if c.Name == strings.ToLower(o.stopToken) {
			o.stopToken = ""
			return
		}
		o.printLine(line)
	case c.Name == stopCommands:
		if c.Data == "" || strings.EqualFold(c.Data, "pause-logging") || o.isKnown(strings.ToLower(c.Data)) {
			o.fail(fmt.Errorf("invalid stop-commands token"))
			return
		}
		o.stopToken = c.Data
		if len(c.Data) > 6 {
			o.masker.Add(c.Data)
		}
	default:
		if o.echo && c.Name != "add-mask" {
			o.printLine(line)
		}
		if err := o.handlers[c.Name](c); err != nil {
			o.fail(err)
		}
	}
}

func (o *output) isKnown(name string) bool {
	_, ok := o.handlers[name]
	return ok || name == stopCommands || (o.stopToken != "" && name == strings.ToLower(o.stopToken))
}

func (o *output) addMask(value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	o.masker.Add(value)
	if err := o.agent.Redact(value); err != nil {
		o.print("Warning: could not register a secret with the Buildkite redactor: " + err.Error())
	}
}

func (o *output) setEcho(c command.Command) error {
	switch strings.ToLower(strings.TrimSpace(c.Data)) {
	case "on":
		o.echo = true
	case "off":
		o.echo = false
	default:
		return fmt.Errorf("invalid echo command value")
	}
	return nil
}

func (o *output) skipMatcher() {
	if !o.matcherSkipped {
		o.matcherSkipped = true
		o.print("Problem matchers are not supported on Buildkite; ignoring.")
	}
}

func (o *output) report(level, location, message string) {
	o.issues = append(o.issues, issue{level, location, message})
	o.errorReported = o.errorReported || level == "error"
	color := map[string]string{"error": "31", "warning": "33", "notice": "36"}[level]
	if location != "" {
		message = location + ": " + message
	}
	o.printLine(fmt.Sprintf("\x1b[%sm%s:\x1b[0m %s", color, strings.ToUpper(level[:1])+level[1:], message))
}

func (o *output) fail(err error) {
	o.failed = true
	o.report("error", "", err.Error())
}

// failOnce adds no message when the action already explained its failure.
func (o *output) failOnce(err error) {
	if o.errorReported {
		o.failed = true
		return
	}
	o.fail(err)
}

func (o *output) debugf(format string, args ...any) {
	if o.debug {
		o.printLine("\x1b[2mDebug: " + fmt.Sprintf(format, args...) + "\x1b[0m")
	}
}

func (o *output) printLine(line string) {
	if o.groupEnded {
		o.groupEnded = false
		o.print("--- " + o.label)
	}
	o.print(line)
}

func (o *output) print(line string) {
	_, _ = fmt.Fprintln(o.out, o.masker.Mask(line))
}

func (o *output) locked(f func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	f()
}

func store(values map[string]string, c command.Command) error {
	name := c.Properties["name"]
	if name == "" {
		return fmt.Errorf("the %s command needs a name", c.Name)
	}
	values[name] = c.Data
	return nil
}

func location(properties map[string]string) string {
	if properties["file"] == "" {
		return ""
	}
	where := properties["file"]
	if properties["line"] != "" {
		where += ":" + properties["line"]
	}
	return where
}

// lineWriter passes complete lines to handle, holding back a partial one until flush.
type lineWriter struct {
	buffer bytes.Buffer
	handle func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buffer.Write(p)
	for {
		end := bytes.IndexByte(w.buffer.Bytes(), '\n')
		if end < 0 {
			return len(p), nil
		}
		line := string(w.buffer.Next(end + 1))
		w.handle(strings.TrimRight(line, "\r\n"))
	}
}

func (w *lineWriter) flush() {
	if w.buffer.Len() > 0 {
		w.handle(strings.TrimRight(w.buffer.String(), "\r"))
		w.buffer.Reset()
	}
}
