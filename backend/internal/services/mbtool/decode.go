package mbtool

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// DecodeStrict reads one JSON document and nothing after it. It refuses a field
// that into does not have, and one given twice, where a person may read the
// first and the decoder keeps the last.
func DecodeStrict(from io.Reader, into any) error {
	raw, err := io.ReadAll(from)
	if err != nil {
		return err
	}
	if err := refuseRepeatedKeys(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more follows the first document")
	}
	return nil
}

// refuseRepeatedKeys walks one JSON value. Keys that differ in letter case only
// are the same field to the decoder.
func refuseRepeatedKeys(from *json.Decoder) error {
	open, err := from.Token()
	if err != nil {
		return err
	}
	if open != json.Delim('{') && open != json.Delim('[') {
		return nil
	}
	keys := map[string]bool{}
	for from.More() {
		if open == json.Delim('{') {
			key, err := from.Token()
			if err != nil {
				return err
			}
			name := strings.ToLower(key.(string))
			if keys[name] {
				return fmt.Errorf("field %q is there twice", key)
			}
			keys[name] = true
		}
		if err := refuseRepeatedKeys(from); err != nil {
			return err
		}
	}
	_, err = from.Token()
	return err
}
