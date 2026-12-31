package mbtool

import (
	"regexp"
	"slices"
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

// businessWords can stand at the end of a label's name on one side and be missing
// on the other.
var businessWords = []string{"records", "record", "recordings", "recording", "rec", "co", "company", "inc", "ltd", "llc", "label"}

// ShortLabelName is a label's NameKey without the business words at its end.
func ShortLabelName(name string) string {
	words := strings.Fields(NameKey(name))
	for len(words) > 1 && slices.Contains(businessWords, strings.Trim(words[len(words)-1], ".,")) {
		words = words[:len(words)-1]
	}
	return strings.Trim(strings.Join(words, " "), ".,")
}

// notRecordLabels are the kinds of MusicBrainz label that release nothing under
// their own name.
var notRecordLabels = []string{"Distributor", "Holding", "Publisher", "Rights Society", "Manufacturer", "Creative Agency", "Broadcaster", "Bootleg Production"}

// IsRecordLabel reports whether a MusicBrainz label is no placeholder such as [no
// label], and no company that releases nothing under its own name.
func IsRecordLabel(name, kind string) bool {
	return !IsLabelPlaceholder(name) && !StandsForNoLabel(name) && !IsDistributorPlaceholder(name) && !slices.Contains(notRecordLabels, kind)
}
