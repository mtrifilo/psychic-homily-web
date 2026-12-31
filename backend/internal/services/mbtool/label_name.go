package mbtool

import (
	"regexp"
	"strings"
)

// noLabel holds names that stand for no label, or for a service that anyone
// can release through.
var noLabel = map[string]bool{
	"n/a": true, "none": true, "no label": true, "not on label": true, "independent": true, "unsigned": true,
	"self-released": true, "self released": true, "self-release": true, "self release": true,
	"distrokid": true, "tunecore": true, "cd baby": true, "cdbaby": true, "bandcamp": true,
}

// StandsForNoLabel reports whether a label's name says that there is none, in
// words. IsLabelPlaceholder knows those in brackets.
func StandsForNoLabel(name string) bool { return noLabel[NameKey(name)] }

// IsLabelPlaceholder reports whether a label's name is in square brackets, as
// MusicBrainz's [no label] is. Such an entry stands for no label.
func IsLabelPlaceholder(name string) bool {
	name = strings.TrimSpace(name)
	return len(name) >= 2 && strings.HasPrefix(name, "[") && strings.HasSuffix(name, "]")
}

// distributorPlaceholder is five or more digits, then "Records", optionally a
// two-letter suffix.
var distributorPlaceholder = regexp.MustCompile(`(?i)^\d{5,}\s+records(?:\s+[a-z]{2})?$`)

// IsDistributorPlaceholder reports whether a label's name is one a distributor
// makes up for a release without a label.
func IsDistributorPlaceholder(name string) bool {
	return distributorPlaceholder.MatchString(strings.TrimSpace(name))
}
