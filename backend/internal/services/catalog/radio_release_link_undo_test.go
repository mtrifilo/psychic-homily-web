package catalog

import (
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
)

// applied turns a live run's report into the changes its undo takes.
func applied(report *RadioReleaseLinkReport) []RadioReleaseLinkApplied {
	changes := make([]RadioReleaseLinkApplied, len(report.Changes))
	for i, c := range report.Changes {
		changes[i] = RadioReleaseLinkApplied{
			PlayID: c.PlayID, EpisodeID: c.EpisodeID, ArtistID: c.ArtistID,
			FromReleaseID: c.CurrentReleaseID, FromSource: c.CurrentReleaseLinkSource, ToReleaseID: c.NewReleaseID,
		}
	}
	return changes
}

func (suite *RadioMatchingIntegrationTestSuite) TestBackfillReleaseLinks_ReviewedLinksAreKept() {
	f := suite.seedReleaseLinkFixture()
	suite.Require().NoError(suite.db.Model(&catalogm.RadioPlay{}).Where("id = ?", f.keptCredited).
		Update("release_link_source", catalogm.RadioPlayReleaseLinkSourceAdmin).Error)
	const gonePlay = 99999999
	reviewed := map[uint]uint{
		f.notCredited:     f.niceNiceChrome,
		f.keptCredited:    f.tmbgFlood,
		f.relinkCredited:  f.tySegallRemixes,
		f.withoutRelease:  f.niceNiceChrome,
		gonePlay:          f.niceNiceChrome,
		f.removedUnlinked: f.borisFlood,
	}
	before := suite.releaseLinkState()

	report, err := BackfillRadioReleaseLinks(suite.db, RadioReleaseLinkBackfillOptions{Reviewed: reviewed})
	suite.Require().NoError(err)

	suite.Equal(3, report.Counts[RadioReleaseLinkKeptReviewed], "a listed link counts as reviewed also when an admin chose it")
	suite.Zero(report.Counts[RadioReleaseLinkKeptAdmin])
	suite.Equal([]RadioReleaseLinkStaleReview{
		{PlayID: f.relinkCredited, ReviewedReleaseID: f.tySegallRemixes, CurrentReleaseID: &f.borisFlood},
		{PlayID: f.withoutRelease, ReviewedReleaseID: f.niceNiceChrome},
		{PlayID: gonePlay, ReviewedReleaseID: f.niceNiceChrome, PlayGone: true},
	}, report.StaleReviews)

	after := suite.releaseLinkState()
	for _, playID := range []uint{f.notCredited, f.keptCredited, f.removedUnlinked, f.withoutRelease} {
		suite.Equal(before[playID], after[playID], "play %d", playID)
	}
	suite.Equal(&f.tmbgFlood, after[f.relinkCredited].ReleaseID, "a play whose entry is stale is judged as usual")
	suite.Nil(after[f.adminSet].ReleaseID, "a play that is not listed is judged as usual")
}

func (suite *RadioMatchingIntegrationTestSuite) TestBackfillReleaseLinks_ReviewedEntryBeyondLimitIsNotStale() {
	f := suite.seedReleaseLinkFixture()

	report, err := BackfillRadioReleaseLinks(suite.db, RadioReleaseLinkBackfillOptions{
		DryRun: true, Limit: 1, Reviewed: map[uint]uint{f.relinkCredited: f.borisFlood},
	})
	suite.Require().NoError(err)
	suite.Equal(1, report.Scanned)
	suite.Zero(report.Counts[RadioReleaseLinkKeptReviewed])
	suite.Empty(report.StaleReviews)
}

func (suite *RadioMatchingIntegrationTestSuite) TestUndoReleaseLinks_GivesBackEveryRow() {
	f := suite.seedReleaseLinkFixture()
	suite.Require().NoError(suite.db.Model(&catalogm.RadioPlay{}).Where("id IN ?", []uint{f.notCredited, f.relinkCredited}).
		Update("release_link_source", catalogm.RadioPlayReleaseLinkSourceMatcher).Error)
	suite.Require().NoError(suite.db.Model(&catalogm.RadioPlay{}).Where("id = ?", f.relinkUnique).
		Update("release_link_source", catalogm.RadioPlayReleaseLinkSourceBackfill).Error)
	before := suite.releaseLinkState()
	run, err := BackfillRadioReleaseLinks(suite.db, RadioReleaseLinkBackfillOptions{})
	suite.Require().NoError(err)
	suite.Require().Len(run.Changes, 7)
	afterRun := suite.releaseLinkState()

	dry, err := UndoRadioReleaseLinks(suite.db, applied(run), true)
	suite.Require().NoError(err)
	suite.Equal(applied(run), dry.Restorable)
	suite.Empty(dry.Skipped)
	suite.Empty(dry.ArtistChanged)
	suite.Equal(afterRun, suite.releaseLinkState(), "a dry run changes no play")

	recorder := testutil.NewSQLRecorder()
	undo, err := UndoRadioReleaseLinks(suite.db.Session(&gorm.Session{Logger: recorder}), applied(run), false)
	suite.Require().NoError(err)
	suite.Len(undo.Restorable, 7)
	updates := 0
	for _, stmt := range recorder.Statements() {
		if strings.HasPrefix(stmt, "UPDATE radio_plays") {
			updates++
		}
	}
	suite.Equal(1, updates, "one statement restores every play, so the row locks are short")
	suite.Equal(before, suite.releaseLinkState(), "every column of every play is as before the run")
}

func (suite *RadioMatchingIntegrationTestSuite) TestUndoReleaseLinks_SkipsWhatTheRunNoLongerDecides() {
	f := suite.seedReleaseLinkFixture()
	run, err := BackfillRadioReleaseLinks(suite.db, RadioReleaseLinkBackfillOptions{})
	suite.Require().NoError(err)

	exec := func(sql string, args ...any) {
		suite.Require().NoError(suite.db.Exec(sql, args...).Error)
	}
	const setLink = "UPDATE radio_plays SET release_id = ?, release_link_source = ? WHERE id = ?"
	exec("DELETE FROM radio_plays WHERE id = ?", f.adminSet)
	// The same release, chosen again by another writer.
	exec(setLink, f.tmbgFlood, catalogm.RadioPlayReleaseLinkSourceMatcher, f.relinkCredited)
	// A link given after the run removed the old one.
	exec(setLink, f.tySegallRemixes, catalogm.RadioPlayReleaseLinkSourceMatcher, f.severalCredited)
	// Already back to the earlier link.
	exec(setLink, f.niceNiceChrome, nil, f.notCredited)
	// Deleting a release nulls the plays on it and keeps their source.
	exec("DELETE FROM releases WHERE id = ?", f.niceNiceUnique)
	exec("DELETE FROM releases WHERE id = ?", f.borisFlood)
	before := suite.releaseLinkState()

	report, err := UndoRadioReleaseLinks(suite.db, applied(run), false)
	suite.Require().NoError(err)

	reasons := make(map[uint]RadioReleaseLinkUndoSkipReason)
	for _, s := range report.Skipped {
		reasons[s.Change.PlayID] = s.Reason
	}
	suite.Equal(map[uint]RadioReleaseLinkUndoSkipReason{
		f.adminSet:        RadioReleaseLinkUndoPlayGone,
		f.relinkCredited:  RadioReleaseLinkUndoPlayChanged,
		f.severalCredited: RadioReleaseLinkUndoPlayChanged,
		f.relinkUnique:    RadioReleaseLinkUndoPlayChanged,
		f.notCredited:     RadioReleaseLinkUndoAlreadyDone,
		f.removedUnlinked: RadioReleaseLinkUndoReleaseGone,
	}, reasons)
	suite.Len(report.Restorable, 1)
	after := suite.releaseLinkState()
	suite.Equal(&f.niceNiceChrome, after[f.adminSetOtherRelease].ReleaseID)
	for playID := range reasons {
		suite.Equal(before[playID], after[playID], "skipped play %d", playID)
	}
}

func (suite *RadioMatchingIntegrationTestSuite) TestUndoReleaseLinks_ConcurrentChangeRollsBack() {
	f := suite.seedReleaseLinkFixture()
	run, err := BackfillRadioReleaseLinks(suite.db, RadioReleaseLinkBackfillOptions{})
	suite.Require().NoError(err)

	var restoreErr error
	err = withReleaseLinkBackfillTx(suite.db, false, func(tx *gorm.DB) error {
		report, err := evaluateReleaseLinkUndo(tx, applied(run))
		if err != nil {
			return err
		}
		// Another session changes a play between the evaluation and the write.
		if err := suite.db.Exec("UPDATE radio_plays SET release_id = ? WHERE id = ?", f.tySegallRemixes, f.notCredited).Error; err != nil {
			return err
		}
		restoreErr = applyReleaseLinkUndo(tx, report.Restorable)
		return restoreErr
	})
	suite.Require().Error(err)
	suite.True(shared.IsSerializationFailure(restoreErr), "got %v", restoreErr)
	suite.Equal(&f.tySegallRemixes, suite.reloadPlay(f.notCredited).ReleaseID, "the other session's change stands")
	suite.Equal(&f.tmbgFlood, suite.reloadPlay(f.relinkCredited).ReleaseID, "nothing from the undo is applied")
}

func (suite *RadioMatchingIntegrationTestSuite) TestUndoReleaseLinks_ApplyRefusesAPlayTheRunDidNotLeave() {
	f := suite.seedReleaseLinkFixture()
	before := suite.releaseLinkState()

	err := withReleaseLinkBackfillTx(suite.db, false, func(tx *gorm.DB) error {
		return applyReleaseLinkUndo(tx, []RadioReleaseLinkApplied{{PlayID: f.keptCredited, FromReleaseID: f.borisFlood}})
	})
	suite.Require().ErrorContains(err, "0 rows matched, expected 1")
	suite.Equal(before, suite.releaseLinkState())
}

func (suite *RadioMatchingIntegrationTestSuite) TestUndoReleaseLinks_ListsRestoredPlaysWithAnotherArtist() {
	f := suite.seedReleaseLinkFixture()
	run, err := BackfillRadioReleaseLinks(suite.db, RadioReleaseLinkBackfillOptions{})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.db.Exec("UPDATE radio_plays SET artist_id = ? WHERE id = ?", f.tySegall, f.removedUnlinked).Error)

	report, err := UndoRadioReleaseLinks(suite.db, applied(run), false)
	suite.Require().NoError(err)
	suite.Len(report.Restorable, 7)
	suite.Require().Len(report.ArtistChanged, 1)
	suite.Equal(f.removedUnlinked, report.ArtistChanged[0].PlayID)
	suite.Equal(&f.borisFlood, suite.reloadPlay(f.removedUnlinked).ReleaseID, "only release_id and its source decide whether a link goes back")
}

func (suite *RadioMatchingIntegrationTestSuite) TestUndoReleaseLinks_RefusesChangesOfAnotherDatabase() {
	f := suite.seedReleaseLinkFixture()
	before := suite.releaseLinkState()
	episodeID := before[f.withoutRelease].EpisodeID

	for _, dryRun := range []bool{true, false} {
		_, err := UndoRadioReleaseLinks(suite.db, []RadioReleaseLinkApplied{
			{PlayID: f.withoutRelease, EpisodeID: episodeID + 1, FromReleaseID: f.borisFlood},
		}, dryRun)
		suite.Require().ErrorIs(err, ErrRadioReleaseLinkOtherDatabase)
	}
	suite.Equal(before, suite.releaseLinkState())
}
