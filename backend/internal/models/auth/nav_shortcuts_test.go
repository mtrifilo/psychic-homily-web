package auth

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// The nav shortcuts document's rules. These are the whole 422 surface of the
// two endpoints, so each rejection is pinned here rather than only through the
// handler.

func chosenNavShortcuts() *NavShortcuts {
	return &NavShortcuts{
		Version:   NavShortcutsVersion,
		BottomBar: []string{"shows", "atlas", "browse"},
		TopBar:    []string{"shows", "atlas", "graph"},
	}
}

func TestNavShortcutsValidate_Accepts(t *testing.T) {
	longestID := strings.Repeat("a", navShortcutIDMaxLength)

	cases := []struct {
		name      string
		shortcuts *NavShortcuts
	}{
		{"both bars", chosenNavShortcuts()},
		// Each bar is optional on its own: a person who only ever changed
		// their phone tabs has no top bar list, and the reverse.
		{"bottom bar alone", &NavShortcuts{
			Version: NavShortcutsVersion, BottomBar: []string{"shows", "atlas", "browse"},
		}},
		{"top bar alone", &NavShortcuts{
			Version: NavShortcutsVersion, TopBar: []string{"atlas"},
		}},
		// Well formed, and it means what NULL means. It is stored as given
		// rather than normalised to NULL, so a reader must treat the two alike.
		{"neither bar", &NavShortcuts{Version: NavShortcutsVersion}},
		// No links is a real choice for the top bar.
		{"empty top bar", &NavShortcuts{Version: NavShortcutsVersion, TopBar: []string{}}},
		{"a full top bar", &NavShortcuts{
			Version: NavShortcutsVersion,
			TopBar:  []string{"a", "b", "c", "d", "e", "f"},
		}},
		// The no-duplicates rule is per bar.
		{"the same id on both bars", &NavShortcuts{
			Version:   NavShortcutsVersion,
			BottomBar: []string{"shows", "atlas", "radio"},
			TopBar:    []string{"atlas", "shows"},
		}},
		// The server holds no list of pages, so an id it has never seen is
		// stored as long as it is well formed.
		{"an id no page answers to", &NavShortcuts{
			Version: NavShortcutsVersion, TopBar: []string{"mixtapes_2031"},
		}},
		{"an id at the length cap", &NavShortcuts{
			Version: NavShortcutsVersion, TopBar: []string{longestID},
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.shortcuts.Validate(); err != nil {
				t.Fatalf("expected the document to validate, got %v", err)
			}
		})
	}
}

func TestNavShortcutsValidate_Rejections(t *testing.T) {
	bottom := func(ids ...string) *NavShortcuts {
		return &NavShortcuts{Version: NavShortcutsVersion, BottomBar: ids}
	}
	top := func(ids ...string) *NavShortcuts {
		return &NavShortcuts{Version: NavShortcutsVersion, TopBar: ids}
	}
	tooLong := strings.Repeat("a", navShortcutIDMaxLength+1)

	cases := []struct {
		name      string
		shortcuts *NavShortcuts
	}{
		{"nil document", nil},
		{"missing version", &NavShortcuts{TopBar: []string{"atlas"}}},
		{"unsupported version", &NavShortcuts{Version: 2, TopBar: []string{"atlas"}}},
		{"two bottom tabs", bottom("shows", "atlas")},
		{"four bottom tabs", bottom("shows", "atlas", "radio", "browse")},
		// A bottom bar named with no tabs is not "default": nil is.
		{"an empty bottom bar", &NavShortcuts{Version: NavShortcutsVersion, BottomBar: []string{}}},
		{"seven top links", top("a", "b", "c", "d", "e", "f", "g")},
		{"a tab twice on the bottom bar", bottom("shows", "atlas", "shows")},
		{"a link twice on the top bar", top("atlas", "shows", "atlas")},
		{"an empty id", top("atlas", "")},
		{"an id over the length cap", top(tooLong)},
		{"an uppercase id", top("Atlas")},
		{"a hyphenated id", top("scene-phoenix")},
		{"an id starting with a digit", top("9lives")},
		{"an id starting with an underscore", top("_atlas")},
		{"whitespace around an id", top(" atlas ")},
		{"a path where an id belongs", top("/atlas")},
		{"an id carrying a separator", top("atlas,shows")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.shortcuts.Validate()
			if err == nil {
				t.Fatalf("expected a rejection")
			}
			// The wrap is what the handler keys its 422 off, so it is part of
			// the contract, not an implementation detail.
			if !errors.Is(err, ErrInvalidNavShortcuts) {
				t.Errorf("rejection must wrap ErrInvalidNavShortcuts, got %v", err)
			}
		})
	}
}

// The rejection text is echoed to the client and written to the log, and an
// id is the one input with no size bound of its own. An over-long id must be
// reported by its length, never quoted.
func TestNavShortcutsValidate_OverLongIDIsNotEchoed(t *testing.T) {
	huge := strings.Repeat("z", 4096)
	err := (&NavShortcuts{Version: NavShortcutsVersion, TopBar: []string{huge}}).Validate()
	if err == nil {
		t.Fatalf("expected a rejection")
	}
	if strings.Contains(err.Error(), strings.Repeat("z", navShortcutIDMaxLength+1)) {
		t.Errorf("rejection must not carry the over-long id, got %d bytes of text", len(err.Error()))
	}
}

// "This bar is at its default" (absent) and "this bar holds nothing" (empty)
// are different stored states, and the encoding is what keeps them apart on
// the way to the column and back.
func TestNavShortcutsJSON_AbsentAndEmptyStayApart(t *testing.T) {
	encode := func(s *NavShortcuts) string {
		t.Helper()
		encoded, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		return string(encoded)
	}

	if got, want := encode(&NavShortcuts{Version: NavShortcutsVersion}), `{"version":1}`; got != want {
		t.Errorf("a document naming neither bar\n got: %s\nwant: %s", got, want)
	}
	if got, want := encode(&NavShortcuts{Version: NavShortcutsVersion, TopBar: []string{}}),
		`{"version":1,"top_bar":[]}`; got != want {
		t.Errorf("an empty top bar must be stored as a list\n got: %s\nwant: %s", got, want)
	}

	var empty NavShortcuts
	if err := json.Unmarshal([]byte(`{"version":1,"top_bar":[]}`), &empty); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if empty.TopBar == nil || len(empty.TopBar) != 0 {
		t.Errorf("an empty top bar must read back as an empty list, got %#v", empty.TopBar)
	}
	if empty.BottomBar != nil {
		t.Errorf("an absent bottom bar must read back as nil, got %#v", empty.BottomBar)
	}

	// The generated client types the lists as nullable, so a client can send
	// null. It means the same as leaving the key out.
	var null NavShortcuts
	if err := json.Unmarshal([]byte(`{"version":1,"top_bar":null}`), &null); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if null.TopBar != nil {
		t.Errorf("a null top bar must read back as nil, got %#v", null.TopBar)
	}
}

// The JSON keys are a storage contract shared with the frontend and with every
// document already written, so they are pinned against an accidental rename.
func TestNavShortcutsJSONKeys(t *testing.T) {
	encoded, err := json.Marshal(chosenNavShortcuts())
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	const want = `{"version":1,"bottom_bar":["shows","atlas","browse"],"top_bar":["shows","atlas","graph"]}`
	if string(encoded) != want {
		t.Errorf("document shape drifted\n got: %s\nwant: %s", encoded, want)
	}
}

// Struct tags must be constant literals, so the sizes the OpenAPI schema
// advertises cannot be built from the constants Validate enforces. This test
// is the join: changing a bar's size without changing its tag would leave the
// transport layer refusing a document the service accepts, or the reverse.
func TestNavShortcutsSizeTagsMatchTheConstants(t *testing.T) {
	tag := func(fieldName, key string) string {
		t.Helper()
		field, ok := reflect.TypeOf(NavShortcuts{}).FieldByName(fieldName)
		if !ok {
			t.Fatalf("NavShortcuts.%s must exist", fieldName)
		}
		return field.Tag.Get(key)
	}

	exactly := strconv.Itoa(navShortcutsBottomBarLength)
	if got := tag("BottomBar", "minItems"); got != exactly {
		t.Errorf("bottom_bar minItems is %q, the bar holds exactly %s tabs", got, exactly)
	}
	if got := tag("BottomBar", "maxItems"); got != exactly {
		t.Errorf("bottom_bar maxItems is %q, the bar holds exactly %s tabs", got, exactly)
	}
	if got, want := tag("TopBar", "maxItems"), strconv.Itoa(navShortcutsTopBarMaxLength); got != want {
		t.Errorf("top_bar maxItems is %q, the bar holds at most %s links", got, want)
	}
	// An empty top bar is valid, so the schema must not set a floor on it.
	if got := tag("TopBar", "minItems"); got != "" {
		t.Errorf("top_bar must not advertise a minimum, got %q", got)
	}
}
