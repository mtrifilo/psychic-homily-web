package shared

import (
	"fmt"
	"strings"
)

// UntitledShow names a show that has neither a title nor a bill.
const UntitledShow = "Untitled Show"

// ShowDisplayTitle names a show for a reader: its title, else its bill, else
// UntitledShow. It is the Go side of the rule frontend/lib/utils/showDisplayTitle.ts
// owns, and the two must agree.
//
// Most shows have no title. An ingested listing stores an empty one and is
// known by who is playing, so a surface that prints shows.title alone prints
// nothing for nearly every show.
//
// billNames is the bill in billing order (BatchResolveShowArtistNames). A
// billCap above zero names at most that many acts and counts the rest as
// "+N more"; zero or less names the whole bill. A whitespace-only title or
// name counts as absent.
func ShowDisplayTitle(title string, billNames []string, billCap int) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	names := make([]string, 0, len(billNames))
	for _, n := range billNames {
		if t := strings.TrimSpace(n); t != "" {
			names = append(names, t)
		}
	}
	if len(names) == 0 {
		return UntitledShow
	}
	if billCap > 0 && len(names) > billCap {
		return fmt.Sprintf("%s +%d more", strings.Join(names[:billCap], ", "), len(names)-billCap)
	}
	return strings.Join(names, ", ")
}
