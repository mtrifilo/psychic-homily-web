package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"sort"
	"strings"
)

const (
	// maxPayloadDepth bounds how deep walkPayload looks; a container that lies
	// deeper is visited as one tooDeep leaf.
	maxPayloadDepth = 8

	maxLoggedKeyPaths = 100
)

var (
	environmentPath = []string{"resource", "environment", "name"}

	plainKey       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	plainEventType = regexp.MustCompile(`^[A-Za-z]{1,40}\.[A-Za-z_]{1,40}$`)
)

// tooDeep is the leaf value that stands for a container below maxPayloadDepth.
type tooDeep struct{}

// payload is a decoded Railway webhook body. It stays a generic map because
// Railway documents the deployment shape only.
type payload map[string]any

// parsePayload decodes a body that holds exactly one JSON object.
func parsePayload(body []byte) (payload, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	// Numbers keep the spelling Railway sent.
	decoder.UseNumber()

	var p payload
	if err := decoder.Decode(&p); err != nil {
		return nil, errors.New("body is not a JSON object")
	}
	if p == nil {
		return nil, errors.New("body is JSON null")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("body has data after the JSON object")
	}
	return p, nil
}

// text returns the string at path, or "" when it is absent or not a string.
func (p payload) text(path ...string) string {
	var current any = map[string]any(p)
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[key]
	}
	value, _ := current.(string)
	return value
}

func (p payload) environment() string {
	return p.text(environmentPath...)
}

// loggableEventType returns the event type when it looks like one. Anything
// else could be arbitrary payload text, which never reaches the log.
func (p payload) loggableEventType() string {
	eventType := p.text("type")
	if !plainEventType.MatchString(eventType) {
		return "(unrecognized)"
	}
	return eventType
}

// keyPaths lists where the payload has values, without the values.
func (p payload) keyPaths() []string {
	seen := map[string]bool{}
	paths := []string{}
	walkPayload(p, func(path string, _ any) {
		if path == "" || seen[path] || len(paths) == maxLoggedKeyPaths {
			return
		}
		seen[path] = true
		paths = append(paths, path)
	})
	return paths
}

// walkPayload visits every leaf in a stable order. Array items share the path
// "name[]". An empty container is visited as a leaf with a nil value.
func walkPayload(p payload, visit func(path string, leaf any)) {
	walkValue(map[string]any(p), "", 0, visit)
}

func walkValue(value any, path string, depth int, visit func(path string, leaf any)) {
	switch typed := value.(type) {
	case map[string]any:
		if len(typed) == 0 {
			visit(path, nil)
			return
		}
		if depth == maxPayloadDepth {
			visit(path, tooDeep{})
			return
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			walkValue(typed[key], joinPath(path, key), depth+1, visit)
		}
	case []any:
		if len(typed) == 0 {
			visit(path+"[]", nil)
			return
		}
		if depth == maxPayloadDepth {
			visit(path+"[]", tooDeep{})
			return
		}
		for _, item := range typed {
			walkValue(item, path+"[]", depth+1, visit)
		}
	default:
		visit(path, value)
	}
}

// joinPath replaces a key that does not look like a field name, since such a
// key may itself be data.
func joinPath(path, key string) string {
	if !plainKey.MatchString(key) {
		key = "(key)"
	}
	if path == "" {
		return key
	}
	return strings.Join([]string{path, key}, ".")
}
