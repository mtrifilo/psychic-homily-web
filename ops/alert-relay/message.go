package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Lengths are in UTF-16 units. A character is one or two units, so staying
// within Discord's limit in units also stays within it in characters.
const (
	discordContentLimit = 2000

	fieldLimit         = 200
	commitMessageLimit = 300
	rawBodyLimit       = 1000

	// maxExtraFields keeps an alert with an unknown shape readable on a phone.
	maxExtraFields = 15
)

// field is one labelled payload value of an alert.
type field struct {
	label string
	path  []string
	limit int
}

// alertFields are shown in this order, each only when the payload has it.
// Railway does not document the volume and monitor shapes; the volume path
// follows the way it documents a service.
var alertFields = []field{
	{"Severity", []string{"severity"}, fieldLimit},
	{"Environment", environmentPath, fieldLimit},
	{"Service", []string{"resource", "service", "name"}, fieldLimit},
	{"Volume", []string{"resource", "volume", "name"}, fieldLimit},
	{"Project", []string{"resource", "project", "name"}, fieldLimit},
	{"Time", []string{"timestamp"}, fieldLimit},
	{"Commit", []string{"details", "commitMessage"}, commitMessageLimit},
}

// documentedEvents are the events whose payload shape Railway documents. The
// message for any other event, and for any payload without an environment name,
// also lists the values it has no label for: the shape is then not the one
// alertFields expects.
var documentedEvents = map[string]bool{
	"Deployment.crashed":    true,
	"Deployment.oom_killed": true,
	"Deployment.failed":     true,
}

// renderAlert writes the Discord message for a payload.
func renderAlert(p payload) string {
	var m messageBuilder

	eventType := p.text("type")
	heading := "**Railway alert**"
	if shown := codeSpan(eventType, fieldLimit); shown != "" {
		heading += " " + shown
	} else {
		heading += " (no event type in the payload)"
	}
	m.add(heading)

	shownPaths := map[string]bool{"type": true}
	hasEnvironment := codeSpan(p.environment(), fieldLimit) != ""
	for _, f := range alertFields {
		value := codeSpan(p.text(f.path...), f.limit)
		if value != "" {
			m.add(f.label + ": " + value)
			shownPaths[strings.Join(f.path, ".")] = true
		} else if f.label == "Environment" {
			m.add("Environment: not in the payload")
		}
	}

	if !documentedEvents[eventType] || !hasEnvironment {
		addExtraFields(&m, p, shownPaths)
	}
	return m.String()
}

// addExtraFields lists the payload's other values by path. An id is left out
// when a name stands next to it, since the name says more to a reader.
func addExtraFields(m *messageBuilder, p payload, shownPaths map[string]bool) {
	present := map[string]bool{}
	walkPayload(p, func(path string, _ any) { present[path] = true })
	hasNameBesideID := func(path string) bool {
		if path != "id" && !strings.HasSuffix(path, ".id") {
			return false
		}
		return present[strings.TrimSuffix(path, "id")+"name"]
	}

	listed, omitted := 0, 0
	walkPayload(p, func(path string, leaf any) {
		if shownPaths[path] || hasNameBesideID(path) {
			return
		}
		value := codeSpan(leafText(leaf), fieldLimit)
		if value == "" {
			return
		}
		if listed == maxExtraFields || !m.add(codeSpan(path, fieldLimit)+": "+value) {
			omitted++
			return
		}
		listed++
	})
	if omitted > 0 {
		m.addLast(fmt.Sprintf("(%d more values not shown)", omitted))
	}
}

// renderUnreadable writes the Discord message for a body that is not a JSON
// object.
func renderUnreadable(body []byte) string {
	var m messageBuilder
	m.add("**Railway alert** (the payload is not a JSON object)")
	if excerpt := codeSpan(string(body), rawBodyLimit); excerpt != "" {
		m.add("Payload: " + excerpt)
	} else {
		m.add("The payload is empty.")
	}
	return m.String()
}

func leafText(leaf any) string {
	switch typed := leaf.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		return fmt.Sprint(typed)
	case tooDeep:
		return "(nested too deep to show)"
	default:
		return ""
	}
}

// codeSpan returns value on one line, cut to limit, inside Discord inline
// code, where markdown, links and mentions stay plain text. It returns "" when
// value has nothing visible.
func codeSpan(value string, limit int) string {
	visible := strings.Map(func(r rune) rune {
		switch {
		case r == '`':
			// A backtick would end the span.
			return '\''
		case !unicode.IsGraphic(r):
			return ' '
		default:
			return r
		}
	}, value)
	oneLine := strings.Join(strings.Fields(visible), " ")
	if oneLine == "" {
		return ""
	}
	return "`" + truncate(oneLine, limit) + "`"
}

// truncate cuts s to at most limit UTF-16 units, an ellipsis included.
func truncate(s string, limit int) string {
	if textLength(s) <= limit {
		return s
	}
	const ellipsis = "…"
	used := textLength(ellipsis)
	for i, r := range s {
		used += utf16.RuneLen(r)
		if used > limit {
			return s[:i] + ellipsis
		}
	}
	return s
}

func textLength(s string) int {
	length := 0
	for _, r := range s {
		length += utf16.RuneLen(r)
	}
	return length
}

// closingLineReserve is the room messageBuilder.add leaves for addLast.
const closingLineReserve = 60

// messageBuilder joins lines and never exceeds discordContentLimit.
type messageBuilder struct {
	lines []string
	used  int
}

// add appends line, or reports false when it does not fit.
func (m *messageBuilder) add(line string) bool {
	return m.addWithin(line, discordContentLimit-closingLineReserve)
}

// addLast appends a closing line, which may use the reserve.
func (m *messageBuilder) addLast(line string) bool {
	return m.addWithin(line, discordContentLimit)
}

func (m *messageBuilder) addWithin(line string, limit int) bool {
	length := textLength(line) + 1 // the newline
	if m.used+length > limit {
		return false
	}
	m.lines = append(m.lines, line)
	m.used += length
	return true
}

func (m *messageBuilder) String() string {
	return strings.Join(m.lines, "\n")
}
