package pagerefresh

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"psychic-homily-backend/internal/config"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The receiver's contract, relative to this package's directory.
const (
	frontendReceiverPath = "../../../../frontend/lib/internal-revalidate.ts"
	frontendPathsPath    = "../../../../frontend/lib/revalidation-paths.ts"
	frontendRoutePath    = "../../../../frontend/app/api/internal/revalidate/route.ts"
)

var (
	frontendMaxEntities     = regexp.MustCompile(`(?m)^export const MAX_ENTITIES_PER_REQUEST = (\d+)$`)
	frontendMaxSlugLength   = regexp.MustCompile(`(?m)^const MAX_SLUG_LENGTH = (\d+)$`)
	frontendSlugPattern     = regexp.MustCompile(`(?m)^const SLUG_PATTERN = /(.+)/$`)
	frontendSecretHeader    = regexp.MustCompile(`(?m)^export const SECRET_HEADER = '([^']+)'$`)
	frontendMinSecretLength = regexp.MustCompile(`(?m)^export const MIN_PAGE_REFRESH_SECRET_LENGTH = (\d+)$`)
	frontendMaxBodyBytes    = regexp.MustCompile(`(?m)^export const MAX_BODY_BYTES = (\d+) \* (\d+)$`)
	frontendSegmentTable    = regexp.MustCompile(`(?s)export const SINGULAR_TO_SEGMENT[^=]*= \{(.*?)\}`)
	frontendOutOfBandTable  = regexp.MustCompile(`(?s)export const OUT_OF_BAND_SEGMENTS[^=]*= \{(.*?)\}`)
	frontendSegmentKey      = regexp.MustCompile(`(?m)^\s*(\w+):`)
)

// The sender mirrors the receiver's limits, slug rule, header, secret floor
// and entity names. Neither the compiler nor the API types see the pair, and
// drift fails quietly: a lowered limit or a stricter slug rule turns requests
// into 400s that exhaust their attempts, and a renamed entity key makes the
// receiver answer 200 while skipping every entry, so the facts finish as sent.
func TestContractMatchesTheFrontendReceiver(t *testing.T) {
	receiver := readFrontend(t, frontendReceiverPath)

	if got := frontendInt(t, receiver, frontendMaxEntities, "MAX_ENTITIES_PER_REQUEST"); got != maxEntriesPerRequest {
		t.Errorf("MAX_ENTITIES_PER_REQUEST is %d, the sender batches %d", got, maxEntriesPerRequest)
	}
	if got := frontendInt(t, receiver, frontendMaxSlugLength, "MAX_SLUG_LENGTH"); got != maxSlugLength {
		t.Errorf("MAX_SLUG_LENGTH is %d, the sender allows %d", got, maxSlugLength)
	}
	if got := frontendString(t, receiver, frontendSlugPattern, "SLUG_PATTERN"); got != slugPattern.String() {
		t.Errorf("SLUG_PATTERN is %q, the sender uses %q", got, slugPattern.String())
	}
	if got := frontendString(t, receiver, frontendSecretHeader, "SECRET_HEADER"); got != secretHeader {
		t.Errorf("SECRET_HEADER is %q, the sender sends %q", got, secretHeader)
	}
	if got := frontendInt(t, receiver, frontendMinSecretLength, "MIN_PAGE_REFRESH_SECRET_LENGTH"); got != config.MinInternalSecretLength {
		t.Errorf("MIN_PAGE_REFRESH_SECRET_LENGTH is %d, the sender's floor is %d", got, config.MinInternalSecretLength)
	}

	// The largest request the sender can build must fit the receiver's body
	// limit, or a full request is refused whole and its facts exhaust their
	// attempts.
	body := frontendMaxBodyBytes.FindSubmatch(receiver)
	if body == nil {
		t.Fatalf("no MAX_BODY_BYTES declaration of the form A * B found in the receiver")
	}
	a, _ := strconv.Atoi(string(body[1]))
	b, _ := strconv.Atoi(string(body[2]))
	largest := make([]entry, maxEntriesPerRequest)
	for i := range largest {
		largest[i] = entry{Type: catalogm.PageRefreshEntityRelease, Slug: strings.Repeat("a", maxSlugLength), Renamed: true}
	}
	payload, err := json.Marshal(struct {
		Entities []entry `json:"entities"`
	}{largest})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) > a*b {
		t.Errorf("the largest request is %d bytes, over the receiver's MAX_BODY_BYTES of %d", len(payload), a*b)
	}

	paths := readFrontend(t, frontendPathsPath)
	keys := map[string]bool{}
	for _, pattern := range []*regexp.Regexp{frontendSegmentTable, frontendOutOfBandTable} {
		table := pattern.FindSubmatch(paths)
		if table == nil {
			t.Fatalf("no table matching %s found in %s", pattern, frontendPathsPath)
		}
		for _, key := range frontendSegmentKey.FindAllSubmatch(table[1], -1) {
			keys[string(key[1])] = true
		}
	}
	sent := []string{
		catalogm.PageRefreshEntityRelease, catalogm.PageRefreshEntityArtist, catalogm.PageRefreshEntityLabel,
	}
	for _, pages := range accountPageQueries {
		sent = append(sent, pages.entryType)
	}
	for _, entityType := range sent {
		if !keys[entityType] {
			t.Errorf("entity type %q is not a key of OUT_OF_BAND_SEGMENTS", entityType)
		}
	}

	if _, err := os.Stat(frontendRoutePath); err != nil {
		t.Errorf("the sender posts to %s, but %s is missing: %v", revalidatePath, frontendRoutePath, err)
	}
}

// Every catalog entity type the queue records has a table to read its current
// slug from; one without would finish every fact unsent as "no usable slug". An
// account has no page of its own and is not one of them.
func TestEveryQueueEntityTypeHasASlugTable(t *testing.T) {
	for _, entityType := range []string{
		catalogm.PageRefreshEntityRelease, catalogm.PageRefreshEntityArtist, catalogm.PageRefreshEntityLabel,
	} {
		if slugTables[entityType] == "" {
			t.Errorf("entity type %q has no slug table", entityType)
		}
	}
}

func readFrontend(t *testing.T, path string) []byte {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read %s: %v\n"+
			"This test pins the sender to the receiver's contract. "+
			"If that module moved, repoint the path; do not delete the pin.", path, err)
	}
	return source
}

func frontendString(t *testing.T, source []byte, pattern *regexp.Regexp, name string) string {
	t.Helper()
	m := pattern.FindSubmatch(source)
	if m == nil {
		t.Fatalf("no %s declaration found in the receiver", name)
	}
	return string(m[1])
}

func frontendInt(t *testing.T, source []byte, pattern *regexp.Regexp, name string) int {
	t.Helper()
	n, err := strconv.Atoi(frontendString(t, source, pattern, name))
	if err != nil {
		t.Fatalf("%s is not an integer: %v", name, err)
	}
	return n
}
