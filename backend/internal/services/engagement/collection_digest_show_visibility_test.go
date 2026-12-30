package engagement

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
)

func (s *CollectionDigestServiceIntegrationSuite) createDigestShow(title string, status catalogm.ShowStatus) *catalogm.Show {
	show := &catalogm.Show{Title: title, EventDate: time.Now().UTC(), Status: status}
	s.Require().NoError(s.db.Create(show).Error)
	s.T().Cleanup(func() { s.db.Delete(&catalogm.Show{}, show.ID) })
	return show
}

// A show the public may not see is not mailed, also when it was hidden only
// after it was added. A collection left with nothing is not in the email, and a
// subscriber left with nothing gets none.
func (s *CollectionDigestServiceIntegrationSuite) TestDigest_LeavesOutHiddenShows() {
	creator := s.createUser("hidden-show-creator")
	adder := s.createUser("hidden-show-adder")
	mixed := s.createCollection(creator, "Mixed", "digest-mixed")
	onlyHidden := s.createCollection(creator, "Only Hidden", "digest-only-hidden")

	both := s.createUserWithDigestPref("hidden-show-both", true)
	s.subscribe(mixed, both, nil, nil)
	s.subscribe(onlyHidden, both, nil, nil)
	nothing := s.createUserWithDigestPref("hidden-show-nothing", true)
	s.subscribe(onlyHidden, nothing, nil, nil)

	added := time.Now().Add(-time.Hour)
	visible := s.createDigestShow("Seen Bill", catalogm.ShowStatusApproved)
	s.addItem(mixed, adder, communitym.CollectionEntityShow, visible.ID, added)

	var withdrawn *catalogm.Show
	for _, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected,
	} {
		show := s.createDigestShow("Unseen Bill", catalogm.ShowStatusApproved)
		s.addItem(mixed, adder, communitym.CollectionEntityShow, show.ID, added)
		s.addItem(onlyHidden, adder, communitym.CollectionEntityShow, show.ID, added)
		s.Require().NoError(s.db.Model(show).Update("status", status).Error)
		withdrawn = show
	}

	s.svc.RunDigestCycleNow()

	s.Require().Len(s.mock.calls, 1)
	s.Equal(*both.Email, s.mock.calls[0].ToEmail)
	s.Require().Len(s.mock.calls[0].Groups, 1)
	s.Equal(mixed.Title, s.mock.calls[0].Groups[0].CollectionTitle)
	s.Require().Len(s.mock.calls[0].Groups[0].Items, 1)
	s.Equal(visible.Title, s.mock.calls[0].Groups[0].Items[0].EntityName)

	// A collection that was not mailed keeps its cursor, so its item goes out
	// once the show is approved again.
	s.mock.calls = nil
	s.Require().NoError(s.db.Model(withdrawn).Update("status", catalogm.ShowStatusApproved).Error)
	s.svc.RunDigestCycleNow()

	s.Require().Len(s.mock.calls, 2)
	for _, call := range s.mock.calls {
		s.Require().Len(call.Groups, 1)
		s.Equal(onlyHidden.Title, call.Groups[0].CollectionTitle)
		s.Len(call.Groups[0].Items, 1)
	}
}
