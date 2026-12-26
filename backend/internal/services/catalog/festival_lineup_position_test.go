package catalog

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

func TestOpenPosition(t *testing.T) {
	at := func(positions ...int) []lineupSlot {
		rows := make([]lineupSlot, len(positions))
		for i, p := range positions {
			rows[i].Position = p
		}
		return rows
	}
	for _, tc := range []struct {
		name            string
		rows            []lineupSlot
		index           int
		position, shift int
	}{
		{"empty lineup", at(), 0, 0, 0},
		{"first, place taken", at(0, 1), 0, 0, 1},
		{"first, room before", at(3, 4), 0, 0, 0},
		{"first, negative position", at(-2, 0), 0, -2, 1},
		{"middle, no gap", at(0, 1, 2), 1, 1, 1},
		{"middle, gap", at(0, 5), 1, 1, 0},
		{"middle of a tie", at(4, 4, 4), 1, 5, 2},
		{"last", at(0, 7), 2, 8, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			position, shift := openPosition(tc.rows, tc.index)
			assert.Equal(t, tc.position, position)
			assert.Equal(t, tc.shift, shift)
		})
	}
}

// slot is one act of a set-time lineup in these tests; day and at may be "".
type slot struct {
	name, day, at string
	tier          string
	position      *int
}

func (s *FestivalMultiDaySuite) setTimeFestival(name, start, end string) uint {
	f, err := s.svc.CreateFestival(&contracts.CreateFestivalRequest{
		Name: name, SeriesSlug: name, EditionYear: 2026,
		StartDate: start, EndDate: end, LineupOrder: "set_time",
	})
	s.Require().NoError(err)
	return f.ID
}

// addSlot adds a text-only act, which is placed like any other.
func (s *FestivalMultiDaySuite) addSlot(festivalID uint, act slot) *contracts.FestivalArtistResponse {
	row, err := s.tryAddSlot(festivalID, act)
	s.Require().NoError(err)
	return row
}

func (s *FestivalMultiDaySuite) tryAddSlot(festivalID uint, act slot) (*contracts.FestivalArtistResponse, error) {
	req := &contracts.AddFestivalArtistRequest{ActName: act.name, BillingTier: act.tier, Position: act.position}
	if act.day != "" {
		req.DayDate = &act.day
	}
	if act.at != "" {
		req.SetTime = &act.at
	}
	return s.svc.AddFestivalArtist(festivalID, req)
}

// imported gives acts their index as position, as a bulk creation does.
func imported(acts ...slot) []slot {
	for i := range acts {
		acts[i].position = intPtr(i)
	}
	return acts
}

// The names run against the schedule, so an A to Z read cannot pass for it.
func (s *FestivalMultiDaySuite) TestSetTimeLineup_PlacesANewAct() {
	twoDays := func() []slot {
		return imported(
			slot{name: "Z Fri 18", day: friday, at: "18:00"},
			slot{name: "Y Fri 20", day: friday, at: "20:00"},
			slot{name: "X Fri 0030", day: friday, at: "00:30"},
			slot{name: "W Sat 14", day: saturday, at: "14:00"},
			slot{name: "V Sat 16", day: saturday, at: "16:00"},
		)
	}
	for i, tc := range []struct {
		name string
		rows []slot
		add  slot
		want []string
	}{
		{"first of its day", twoDays(), slot{day: saturday, at: "13:00"},
			[]string{"Z Fri 18", "Y Fri 20", "X Fri 0030", "NEW", "W Sat 14", "V Sat 16"}},
		{"first of the festival", twoDays(), slot{day: friday, at: "06:00"},
			[]string{"NEW", "Z Fri 18", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16"}},
		{"between two acts", twoDays(), slot{day: friday, at: "19:00"},
			[]string{"Z Fri 18", "NEW", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16"}},
		{"last of its day", twoDays(), slot{day: friday, at: "01:30"},
			[]string{"Z Fri 18", "Y Fri 20", "X Fri 0030", "NEW", "W Sat 14", "V Sat 16"}},
		{"last of the festival", twoDays(), slot{day: saturday, at: "05:59"},
			[]string{"Z Fri 18", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16", "NEW"}},
		{"before a set after midnight", twoDays(), slot{day: friday, at: "23:59"},
			[]string{"Z Fri 18", "Y Fri 20", "NEW", "X Fri 0030", "W Sat 14", "V Sat 16"}},
		{"equal times go after", twoDays(), slot{day: friday, at: "18:00"},
			[]string{"Z Fri 18", "NEW", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16"}},
		{"no set time", twoDays(), slot{day: friday},
			[]string{"Z Fri 18", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16", "NEW"}},
		{"a day after every other", twoDays(), slot{day: sunday, at: "12:00"},
			[]string{"Z Fri 18", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16", "NEW"}},
		{"no day", twoDays(), slot{at: "12:00"},
			[]string{"Z Fri 18", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16", "NEW"}},
		{"a given position is kept", twoDays(), slot{day: friday, at: "01:30", position: intPtr(0)},
			[]string{"NEW", "Z Fri 18", "Y Fri 20", "X Fri 0030", "W Sat 14", "V Sat 16"}},
		{"empty lineup", nil, slot{day: friday, at: "19:00"}, []string{"NEW"}},

		{"a day between two others", imported(
			slot{name: "Z Fri", day: friday, at: "18:00"},
			slot{name: "Y Sun", day: sunday, at: "14:00"},
			slot{name: "X Fri untimed", day: friday},
		), slot{day: saturday, at: "15:00"}, []string{"Z Fri", "NEW", "Y Sun", "X Fri untimed"}},

		{"an untimed act stays behind the timed ones", imported(
			slot{name: "Z 18", day: friday, at: "18:00"},
			slot{name: "Y untimed", day: friday},
		), slot{day: friday, at: "22:00"}, []string{"Z 18", "NEW", "Y untimed"}},

		{"before a day's untimed acts", imported(
			slot{name: "Z Fri untimed", day: friday},
			slot{name: "Y Sat untimed", day: saturday},
			slot{name: "X no day"},
		), slot{day: saturday, at: "15:00"}, []string{"Z Fri untimed", "NEW", "Y Sat untimed", "X no day"}},

		{"among the acts with no day", imported(
			slot{name: "Z Fri", day: friday, at: "18:00"},
			slot{name: "Y no day", at: "13:00"},
			slot{name: "X no day", at: "15:00"},
		), slot{at: "14:00"}, []string{"Z Fri", "Y no day", "NEW", "X no day"}},

		{"a headliner goes among the headliners", imported(
			slot{name: "Z", day: friday, at: "18:00"},
			slot{name: "Y Head 20", day: friday, at: "20:00", tier: "headliner"},
			slot{name: "X", day: friday, at: "21:00"},
			slot{name: "W Head 23", day: friday, at: "23:00", tier: "headliner"},
		), slot{day: friday, at: "22:00", tier: "headliner"}, []string{"Y Head 20", "NEW", "W Head 23", "Z", "X"}},

		{"a headliner decides nothing for the others", imported(
			slot{name: "Z", day: friday, at: "18:00"},
			slot{name: "Y Head 17", day: friday, at: "17:00", tier: "headliner"},
			slot{name: "X", day: friday, at: "21:00"},
		), slot{day: friday, at: "16:00"}, []string{"Y Head 17", "NEW", "Z", "X"}},

		{"acts that share a position keep the order they read in", []slot{
			{name: "A 18", day: friday, at: "18:00", position: intPtr(4)},
			{name: "B 20", day: friday, at: "20:00", position: intPtr(4)},
			{name: "C 22", day: friday, at: "22:00", position: intPtr(4)},
			{name: "D 23", day: friday, at: "23:00", position: intPtr(5)},
		}, slot{day: friday, at: "19:00"}, []string{"A 18", "NEW", "B 20", "C 22", "D 23"}},

		{"positions that restart each day", []slot{
			{name: "A Fri 18", day: friday, at: "18:00", position: intPtr(0)},
			{name: "B Sat 14", day: saturday, at: "14:00", position: intPtr(0)},
			{name: "C Fri 20", day: friday, at: "20:00", position: intPtr(1)},
			{name: "D Sat 16", day: saturday, at: "16:00", position: intPtr(1)},
		}, slot{day: friday, at: "19:00"}, []string{"A Fri 18", "B Sat 14", "NEW", "C Fri 20", "D Sat 16"}},
	} {
		s.Run(tc.name, func() {
			fest := s.setTimeFestival(fmt.Sprintf("place-fest-%d", i), friday, sunday)
			for _, row := range tc.rows {
				s.addSlot(fest, row)
			}
			tc.add.name = "NEW"
			added := s.addSlot(fest, tc.add)
			s.Equal(tc.want, s.lineupNames(fest))
			if tc.add.position != nil {
				s.Equal(*tc.add.position, added.Position)
			}
		})
	}
}

func (s *FestivalMultiDaySuite) positions(festivalID uint) map[string]int {
	lineup, err := s.svc.GetFestivalArtists(festivalID, nil)
	s.Require().NoError(err)
	out := make(map[string]int, len(lineup))
	for _, row := range lineup {
		out[row.ArtistName] = row.Position
	}
	return out
}

func (s *FestivalMultiDaySuite) TestSetTimeLineup_MovesOnlyWhatItMust() {
	fest := s.setTimeFestival("gap-fest", friday, sunday)
	s.addSlot(fest, slot{name: "Zed", day: friday, at: "18:00", position: intPtr(0)})
	s.addSlot(fest, slot{name: "Yak", day: friday, at: "20:00", position: intPtr(2)})
	other := s.setTimeFestival("other-fest", friday, sunday)
	s.addSlot(other, slot{name: "Elsewhere", day: friday, at: "20:00", position: intPtr(5)})

	s.addSlot(fest, slot{name: "Fills The Gap", day: friday, at: "19:00"})
	s.Equal(map[string]int{"Zed": 0, "Fills The Gap": 1, "Yak": 2}, s.positions(fest))
	early := s.addSlot(fest, slot{name: "Opener", day: friday, at: "17:00"})
	s.Equal(map[string]int{"Opener": 0, "Zed": 1, "Fills The Gap": 2, "Yak": 3}, s.positions(fest))
	s.Equal(map[string]int{"Elsewhere": 5}, s.positions(other))

	late := "23:00"
	_, err := s.svc.UpdateLineupEntry(fest, early.ID, &contracts.UpdateLineupEntryRequest{SetTime: &late})
	s.Require().NoError(err)
	s.Equal(0, s.positions(fest)["Opener"], "editing a set time does not move the act")
}

// With one day, an act whose day was left out can only be on it.
func (s *FestivalMultiDaySuite) TestSetTimeLineup_OneDayFestivalNeedsNoDay() {
	fest := s.setTimeFestival("one-day-fest", friday, friday)
	s.addSlot(fest, slot{name: "Zed 18", day: friday, at: "18:00"})
	s.addSlot(fest, slot{name: "Yak 20", at: "20:00"})
	s.addSlot(fest, slot{name: "Xylo 19", at: "19:00"})
	row := s.addSlot(fest, slot{name: "Wren 1930", day: friday, at: "19:30"})
	s.Equal([]string{"Zed 18", "Xylo 19", "Wren 1930", "Yak 20"}, s.lineupNames(fest))

	s.Require().NotNil(row.DayDate)
	lineup, err := s.svc.GetFestivalArtists(fest, nil)
	s.Require().NoError(err)
	s.Nil(lineup[1].DayDate, "the day is read, never written")
}

func (s *FestivalMultiDaySuite) TestSetTimeLineup_OtherOrdersIgnoreTheSetTime() {
	for order, want := range map[string]int{"source": 1, "unknown": 0} {
		fest := s.setTimeFestival("order-"+order, friday, sunday)
		s.Require().NoError(s.db.Exec("UPDATE festivals SET lineup_order = ? WHERE id = ?", order, fest).Error)
		s.addSlot(fest, slot{name: "Zed", day: friday, at: "18:00", position: intPtr(0)})
		s.Equal(want, s.addSlot(fest, slot{name: "Early", day: friday, at: "12:00"}).Position, order)
		s.Equal(0, s.positions(fest)["Zed"], order)
	}
}

// Every add lands in order, whichever goes first, and no two share a position.
func (s *FestivalMultiDaySuite) TestSetTimeLineup_ConcurrentAdds() {
	fest := s.setTimeFestival("race-fest", friday, sunday)
	const acts = 12
	want := make([]string, acts)
	errs := make([]error, acts)
	var wg sync.WaitGroup
	for i := range acts {
		// Names run against the times.
		act := slot{name: fmt.Sprintf("Act %02d", acts-i), day: friday, at: fmt.Sprintf("%02d:00", 10+i)}
		want[i] = act.name
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.tryAddSlot(fest, act)
		}()
	}
	wg.Wait()
	s.Require().NoError(errors.Join(errs...))

	s.Equal(want, s.lineupNames(fest))
	taken := map[int]bool{}
	for _, position := range s.positions(fest) {
		taken[position] = true
	}
	s.Len(taken, acts)
}

// An add waits for a position edit in progress and then places the act by the
// edited order, instead of by the one it would have read before waiting.
func (s *FestivalMultiDaySuite) TestSetTimeLineup_WaitsForAnEditInProgress() {
	fest := s.setTimeFestival("edit-race-fest", friday, sunday)
	s.addSlot(fest, slot{name: "Zed 18", day: friday, at: "18:00", position: intPtr(0)})
	yak := s.addSlot(fest, slot{name: "Yak 20", day: friday, at: "20:00", position: intPtr(1)})

	added := make(chan error, 1)
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		err := tx.Model(&catalogm.FestivalArtist{}).Where("id = ?", yak.ID).Update("position", 9).Error
		if err != nil {
			return err
		}
		go func() {
			_, err := s.tryAddSlot(fest, slot{name: "Xylo 22", day: friday, at: "22:00"})
			added <- err
		}()
		select {
		case err := <-added:
			added <- err
			s.Fail("the add did not wait for the edit")
		case <-time.After(300 * time.Millisecond):
		}
		return nil
	}))
	s.Require().NoError(<-added)
	s.Equal(map[string]int{"Zed 18": 0, "Yak 20": 9, "Xylo 22": 10}, s.positions(fest))
}
