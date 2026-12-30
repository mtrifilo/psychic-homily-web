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

// A show hidden while a cycle is sending is not in the emails still to go out,
// and a subscription left with nothing keeps its cursor.
func (s *CollectionDigestServiceIntegrationSuite) TestDigest_LeavesOutAShowHiddenMidCycle() {
	creator := s.createUser("mid-cycle-creator")
	adder := s.createUser("mid-cycle-adder")
	mixed := s.createCollection(creator, "Mid Mixed", "digest-mid-mixed")
	onlyShow := s.createCollection(creator, "Mid Only", "digest-mid-only")

	// Mailed in user id order, so the show is hidden after the first email.
	first := s.createUserWithDigestPref("mid-cycle-first", true)
	second := s.createUserWithDigestPref("mid-cycle-second", true)
	third := s.createUserWithDigestPref("mid-cycle-third", true)
	s.subscribe(onlyShow, first, nil, nil)
	s.subscribe(mixed, second, nil, nil)
	s.subscribe(onlyShow, second, nil, nil)
	s.subscribe(onlyShow, third, nil, nil)

	added := time.Now().Add(-time.Hour)
	kept := s.createDigestShow("Kept Bill", catalogm.ShowStatusApproved)
	hidden := s.createDigestShow("Withdrawn Bill", catalogm.ShowStatusApproved)
	s.addItem(mixed, adder, communitym.CollectionEntityShow, kept.ID, added)
	s.addItem(mixed, adder, communitym.CollectionEntityShow, hidden.ID, added)
	s.addItem(onlyShow, adder, communitym.CollectionEntityShow, hidden.ID, added)

	s.mock.onSend = func() {
		s.Require().NoError(s.db.Model(hidden).Update("status", catalogm.ShowStatusPrivate).Error)
	}
	defer func() { s.mock.onSend = nil }()
	s.svc.RunDigestCycleNow()

	s.Require().Len(s.mock.calls, 2)
	s.Equal(*first.Email, s.mock.calls[0].ToEmail)
	s.Equal(*second.Email, s.mock.calls[1].ToEmail)
	s.Require().Len(s.mock.calls[1].Groups, 1)
	s.Require().Len(s.mock.calls[1].Groups[0].Items, 1)
	s.Equal(kept.Title, s.mock.calls[1].Groups[0].Items[0].EntityName)

	var unsent []uint
	s.Require().NoError(s.db.Model(&communitym.CollectionSubscriber{}).
		Where("collection_id = ? AND last_digest_sent_at IS NULL", onlyShow.ID).
		Order("user_id").Pluck("user_id", &unsent).Error)
	s.Equal([]uint{second.ID, third.ID}, unsent)
}
