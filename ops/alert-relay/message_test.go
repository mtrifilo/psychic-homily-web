package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestRenderDocumentedDeployment(t *testing.T) {
	got := renderAlert(mustParse(t, deploymentPayload("production")))
	want := strings.Join([]string{
		"**Railway alert** `Deployment.failed`",
		"Severity: `WARNING`",
		"Environment: `production`",
		"Service: `api`",
		"Project: `Example project`",
		"Time: `2025-11-21T23:48:42.311Z`",
		"Commit: `Fix the build Longer text`",
	}, "\n")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The payloads below are invented: they stand for any shape the relay does not
// know, not for what Railway sends.
func TestRenderListsValuesOfUndocumentedEvents(t *testing.T) {
	for _, eventType := range []string{"VolumeAlert.triggered", "Monitor.triggered", "Monitor.resolved", "Something.new"} {
		t.Run(eventType, func(t *testing.T) {
			got := renderAlert(mustParse(t, `{"type":"`+eventType+`","resource":{
				"environment":{"id":"e-1","name":"production"},"volume":{"name":"data"},"disk":{"id":"disk-1"}},
				"details":{"percent":71.50,"over":true,"tags":["a","b"],"none":null}}`))
			for _, line := range []string{
				"**Railway alert** `" + eventType + "`",
				"Environment: `production`",
				"Volume: `data`",
				"`details.percent`: `71.50`",
				"`details.over`: `true`",
				"`details.tags[]`: `a`",
				"`details.tags[]`: `b`",
				"`resource.disk.id`: `disk-1`",
			} {
				if !strings.Contains(got, line) {
					t.Errorf("missing %q in:\n%s", line, got)
				}
			}
			if strings.Contains(got, "e-1") || strings.Contains(got, "none") {
				t.Errorf("the id of a named object or an empty value is shown in:\n%s", got)
			}
			if strings.Count(got, "data`") != 1 {
				t.Errorf("a labelled value is repeated in:\n%s", got)
			}
		})
	}
}

func TestRenderSaysWhenBasicsAreMissing(t *testing.T) {
	got := renderAlert(mustParse(t, `{"message":"disk"}`))
	for _, want := range []string{"no event type in the payload", "Environment: not in the payload", "`message`: `disk`"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestRenderListsValuesOfDocumentedEventsWithoutEnvironment(t *testing.T) {
	got := renderAlert(mustParse(t, `{"type":"Deployment.failed","resource":{"env":"stage"}}`))
	if !strings.Contains(got, "`resource.env`: `stage`") {
		t.Errorf("the value that shows where the environment went is missing:\n%s", got)
	}
}

func TestRenderSaysWhenValuesAreNestedTooDeep(t *testing.T) {
	deep := strings.Repeat(`{"a":`, maxPayloadDepth+1) + `1` + strings.Repeat(`}`, maxPayloadDepth+1)
	if got := renderAlert(mustParse(t, deep)); !strings.Contains(got, "nested too deep to show") {
		t.Errorf("the message does not mention the hidden value:\n%s", got)
	}
}

func TestRenderKeepsPayloadTextInert(t *testing.T) {
	got := renderAlert(mustParse(t, `{"type":"Deployment.failed","resource":{"environment":{"name":"production"}},
		"details":{"commitMessage":"@everyone `+"`"+` [click](https://example.com)\n# big\u202e"}}`))
	want := "Commit: `@everyone ' [click](https://example.com) # big`"
	if !strings.HasSuffix(got, want) {
		t.Errorf("got:\n%s\nwant it to end with:\n%s", got, want)
	}
}

func TestMessagesStayWithinDiscordLimit(t *testing.T) {
	for name, long := range map[string]string{
		"one unit":  strings.Repeat("x", 5000),
		"two units": strings.Repeat("😀", 5000),
	} {
		t.Run(name, func(t *testing.T) {
			labelled := `"type":"` + long + `","severity":"` + long + `","timestamp":"` + long + `",
				"resource":{"environment":{"name":"` + long + `"},"service":{"name":"` + long + `"},
				"volume":{"name":"` + long + `"},"project":{"name":"` + long + `"}}`
			var extra strings.Builder
			for i := range 100 {
				fmt.Fprintf(&extra, `,"extra%d":"%s"`, i, long)
			}

			got := renderAlert(mustParse(t, `{`+labelled+extra.String()+`,"details":{"commitMessage":"`+long+`"}}`))
			checkLength(t, got)
			for _, f := range alertFields {
				if !strings.Contains(got, f.label+": `") {
					t.Errorf("%s is missing", f.label)
				}
			}
			if !strings.Contains(got, "(100 more values not shown)") {
				t.Errorf("the message does not say that values are missing:\n%s", got)
			}

			checkLength(t, renderAlert(mustParse(t, `{"type":"X"`+extra.String()+`}`)))
			checkLength(t, renderUnreadable([]byte(long)))
		})
	}
}

func checkLength(t *testing.T, message string) {
	t.Helper()
	if length := textLength(message); length > discordContentLimit {
		t.Errorf("message has %d units, limit %d", length, discordContentLimit)
	}
}

func TestRenderListsAtMostMaxExtraFields(t *testing.T) {
	var fields strings.Builder
	for i := range maxExtraFields + 3 {
		fmt.Fprintf(&fields, `,"extra%d":%d`, i, i)
	}
	got := renderAlert(mustParse(t, `{"type":"X"`+fields.String()+`}`))
	if count := strings.Count(got, "`extra"); count != maxExtraFields {
		t.Errorf("%d extra fields shown, want %d", count, maxExtraFields)
	}
	if !strings.Contains(got, "(3 more values not shown)") {
		t.Errorf("the message does not count the rest:\n%s", got)
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		in    string
		limit int
		want  string
	}{
		{"abcde", 5, "abcde"},
		{"abcdef", 5, "abcd…"},
		{"😀😀😀", 5, "😀😀…"},
		{"😀😀😀", 4, "😀…"},
	}
	for _, tt := range tests {
		if got := truncate(tt.in, tt.limit); got != tt.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.in, tt.limit, got, tt.want)
		}
	}
}
