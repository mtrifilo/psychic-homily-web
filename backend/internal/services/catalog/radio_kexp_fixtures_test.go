package catalog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// kexpBoundaryPlays copies the trackplays KEXP's /v2/plays served around the
// 2026-05-22 Morning Show (broadcast 66783, start 07:01:46 PDT) to Midday Show
// (broadcast 66784, start 10:00:06 PDT) handover: ids, air times, `show` ids,
// artists and songs as served (airbreaks 3658003, 3658006 and 3658010 left
// out). Play 3658007 airs at 10:00:40, after 66784 started, and KEXP files it
// under 66783.
func kexpBoundaryPlays() []map[string]interface{} {
	play := func(id int, airdate string, show int, artist, song string) map[string]interface{} {
		return map[string]interface{}{
			"id": id, "play_type": "trackplay", "airdate": airdate,
			"show": show, "show_uri": fmt.Sprintf("https://api.kexp.org/v2/shows/%d/", show),
			"artist": artist, "song": song,
		}
	}
	return []map[string]interface{}{
		play(3658004, "2026-05-22T09:48:23-07:00", 66783, "Nick Cave & The Bad Seeds", "Red Right Hand"),
		play(3658005, "2026-05-22T09:55:10-07:00", 66783, "The Jesus and Mary Chain", "Happy When It Rains"),
		play(3658007, "2026-05-22T10:00:40-07:00", 66783, "Garbage", "Cities in Dust"),
		play(3658008, "2026-05-22T10:05:12-07:00", 66784, "Boy Harsher", "Give Me a Reason"),
		play(3658009, "2026-05-22T10:09:06-07:00", 66784, "Safe Mind", "6' Pole"),
	}
}

// newKEXPBoundaryServer serves the two broadcasts' details without end_time
// (KEXP's detail responses for both carry no end_time key) and, on one page,
// the boundary plays whose air time is in [airdate_after, airdate_before) of the
// request, so the fetch range and the filing are both exercised. playsQuery, when non-nil,
// receives the last plays request's raw query.
func newKEXPBoundaryServer(t *testing.T, playsQuery *string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	for id, start := range map[int]string{66783: "2026-05-22T07:01:46-07:00", 66784: "2026-05-22T10:00:06-07:00"} {
		body := map[string]interface{}{"id": id, "start_time": start}
		mux.HandleFunc(fmt.Sprintf("/v2/shows/%d/", id), func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(body)
		})
	}
	mux.HandleFunc("/v2/plays/", func(w http.ResponseWriter, r *http.Request) {
		if playsQuery != nil {
			*playsQuery = r.URL.RawQuery
		}
		after, errA := time.Parse(time.RFC3339, r.URL.Query().Get("airdate_after"))
		before, errB := time.Parse(time.RFC3339, r.URL.Query().Get("airdate_before"))
		if errA != nil || errB != nil {
			http.Error(w, "airdate_after and airdate_before required", http.StatusBadRequest)
			return
		}
		results := []map[string]interface{}{}
		for _, p := range kexpBoundaryPlays() {
			aired, err := time.Parse(time.RFC3339, p["airdate"].(string))
			if err == nil && !aired.Before(after) && aired.Before(before) {
				results = append(results, p)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"next": nil, "results": results})
	})
	return httptest.NewServer(mux)
}
