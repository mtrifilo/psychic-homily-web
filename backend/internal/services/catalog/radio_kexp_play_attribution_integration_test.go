package catalog

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// Two back-to-back KEXP broadcasts imported through the sweep's episode path:
// both have no end_time, so each 5-hour fallback window holds the other's plays.
// Every play is stored under exactly one episode, the broadcast KEXP files it
// under, including the boundary play that aired after the second broadcast
// started.
func (s *RadioSyncSuite) TestKEXPImport_BackToBackBroadcastsStoreEachPlayOnce() {
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	morning := s.seedShowFor(st.ID, "The Morning Show", "kexp-attribution-morning", "9016")
	midday := s.seedShowFor(st.ID, "The Midday Show", "kexp-attribution-midday", "9017")

	server := newKEXPBoundaryServer(s.T(), nil)
	defer server.Close()
	provider := NewKEXPProviderWithClient(server.Client(), server.URL)
	defer provider.Close()

	broadcast := func(id, showExt, start string) RadioEpisodeImport {
		startsAt, err := time.Parse(time.RFC3339, start)
		s.Require().NoError(err)
		return RadioEpisodeImport{
			ExternalID: id, ShowExternalID: showExt, AirDate: "2026-05-22", StartsAt: &startsAt,
		}
	}
	_, err := s.svc.importEpisode(morning.ID, broadcast("66783", "9016", "2026-05-22T07:01:46-07:00"), provider)
	s.Require().NoError(err)
	_, err = s.svc.importEpisode(midday.ID, broadcast("66784", "9017", "2026-05-22T10:00:06-07:00"), provider)
	s.Require().NoError(err)

	var rows []struct {
		ProviderPlayID string
		ExternalID     string
		Position       int
	}
	s.Require().NoError(s.db.Table("radio_plays AS p").
		Select("p.provider_play_id, e.external_id, p.position").
		Joins("JOIN radio_episodes e ON e.id = p.episode_id").
		Order("p.provider_play_id").
		Scan(&rows).Error)

	episodesByPlay := map[string][]string{}
	positionsByEpisode := map[string][]int{}
	for _, r := range rows {
		episodesByPlay[r.ProviderPlayID] = append(episodesByPlay[r.ProviderPlayID], r.ExternalID)
		positionsByEpisode[r.ExternalID] = append(positionsByEpisode[r.ExternalID], r.Position)
	}
	s.Equal(map[string][]string{
		"3658004": {"66783"},
		"3658005": {"66783"},
		"3658007": {"66783"},
		"3658008": {"66784"},
		"3658009": {"66784"},
	}, episodesByPlay, "each play is stored once, under the broadcast KEXP files it under")
	s.Equal([]int{0, 1, 2}, positionsByEpisode["66783"])
	s.Equal([]int{0, 1}, positionsByEpisode["66784"])

	var playCounts []int
	s.Require().NoError(s.db.Model(&catalogm.RadioEpisode{}).
		Where("external_id IN ?", []string{"66783", "66784"}).
		Order("external_id").Pluck("play_count", &playCounts).Error)
	s.Equal([]int{3, 2}, playCounts, "play_count counts only the plays filed under the episode")
}
