package catalog

import (
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// duplicateBill is a create at one fixed room, so two calls with the same date
// differ only in their acts.
func duplicateBill(eventDate time.Time, artists ...contracts.CreateShowArtist) *contracts.CreateShowRequest {
	return &contracts.CreateShowRequest{
		Title: "Duplicate Code Bill", EventDate: eventDate, City: "Phoenix", State: "AZ",
		Venues:           []contracts.CreateShowVenue{{Name: "Duplicate Code Room", City: "Phoenix", State: "AZ"}},
		Artists:          artists,
		SubmitterIsAdmin: true,
	}
}

func statedAct(name, setType string) contracts.CreateShowArtist {
	return contracts.CreateShowArtist{Name: name, SetType: strPtr(setType)}
}

// The application guard refuses first, and names the show it matched.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_IdenticalShowIsADuplicateNamingTheExistingShow() {
	eventDate := suite.uniqueEventDate()
	bill := duplicateBill(eventDate, statedAct("Identical Headliner", contracts.SetTypeHeadliner))
	existing, err := suite.showService.CreateShow(bill)
	suite.Require().NoError(err)

	_, err = suite.showService.CreateShow(bill)

	dup, ok := apperrors.AsShowDuplicate(err)
	suite.Require().True(ok, "want SHOW_DUPLICATE, got %v", err)
	suite.Equal(existing.ID, dup.ShowID)
	suite.EqualValues(1, suite.countShows())
}

// A shared support act is outside what the application guard probes, so the
// derived dedup key is what refuses.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DedupKeyViolationIsADuplicate() {
	eventDate := suite.uniqueEventDate()
	existing, err := suite.showService.CreateShow(duplicateBill(eventDate,
		statedAct("Key Headliner A", contracts.SetTypeHeadliner), statedAct("Key Shared Opener", contracts.SetTypeOpener)))
	suite.Require().NoError(err)

	_, err = suite.showService.CreateShow(duplicateBill(eventDate,
		statedAct("Key Headliner B", contracts.SetTypeHeadliner), statedAct("KEY SHARED OPENER", contracts.SetTypeOpener)))

	dup, ok := apperrors.AsShowDuplicate(err)
	suite.Require().True(ok, "want SHOW_DUPLICATE, got %v", err)
	suite.Equal(existing.ID, dup.ShowID)
	suite.Equal("show_dedup_keys_artist_venue_date_uniq", shared.ViolatedConstraint(err))
	suite.EqualValues(1, suite.countShows())
}

// A show without its derived key rows is what the dedup migration left behind
// for pairs that already collided. The older index is then the one that refuses.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_OlderIndexViolationIsADuplicate() {
	eventDate := suite.uniqueEventDate()
	existing, err := suite.showService.CreateShow(duplicateBill(eventDate,
		statedAct("Index Headliner A", contracts.SetTypeHeadliner), statedAct("Index Shared Opener", contracts.SetTypeOpener)))
	suite.Require().NoError(err)
	suite.Require().NoError(suite.db.Exec(`DELETE FROM show_dedup_keys WHERE show_id = ?`, existing.ID).Error)

	_, err = suite.showService.CreateShow(duplicateBill(eventDate,
		statedAct("Index Headliner B", contracts.SetTypeHeadliner), statedAct("Index Shared Opener", contracts.SetTypeOpener)))

	_, ok := apperrors.AsShowDuplicate(err)
	suite.Require().True(ok, "want SHOW_DUPLICATE, got %v", err)
	suite.Equal("shows_artist_venue_eventdate_uniq", shared.ViolatedConstraint(err))
	suite.EqualValues(1, suite.countShows())
}

// Other failures keep out of the duplicate code: a bill the service refuses, and
// a database failure.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_OtherFailuresAreNotDuplicates() {
	twice := duplicateBill(suite.uniqueEventDate(),
		statedAct("Billed Twice", contracts.SetTypeHeadliner), statedAct("Billed Twice", contracts.SetTypeOpener))
	_, err := suite.showService.CreateShow(twice)
	var refusal *apperrors.ShowError
	suite.Require().True(errors.As(err, &refusal), "got %v", err)
	suite.Equal(apperrors.CodeShowValidationFailed, refusal.Code)

	tooLong := duplicateBill(suite.uniqueEventDate(), statedAct("Long State Act", contracts.SetTypeHeadliner))
	tooLong.State = strings.Repeat("x", 11)
	_, err = suite.showService.CreateShow(tooLong)
	var pgErr *pgconn.PgError
	suite.Require().True(errors.As(err, &pgErr), "got %v", err)
	suite.Equal("22001", pgErr.Code)
	_, ok := apperrors.AsShowDuplicate(err)
	suite.False(ok)
	suite.Zero(suite.countShows())
}

// A caller's mistake is a named refusal, which is what keeps it out of the error
// reports.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_CallerMistakesAreNamedRefusals() {
	missing := uint(999999)
	room := contracts.CreateShowVenue{Name: "Mistake Room", City: "Phoenix", State: "AZ"}
	act := statedAct("Mistake Act", contracts.SetTypeHeadliner)
	for name, bill := range map[string]struct {
		venues  []contracts.CreateShowVenue
		artists []contracts.CreateShowArtist
	}{
		"unknown venue id":     {[]contracts.CreateShowVenue{{ID: &missing}}, []contracts.CreateShowArtist{act}},
		"venue without a city": {[]contracts.CreateShowVenue{{Name: "Mistake Room"}}, []contracts.CreateShowArtist{act}},
		"venue listed twice":   {[]contracts.CreateShowVenue{room, room}, []contracts.CreateShowArtist{act}},
		"blank artist name":    {[]contracts.CreateShowVenue{room}, []contracts.CreateShowArtist{act, {Name: " "}}},
		"unknown artist id":    {[]contracts.CreateShowVenue{room}, []contracts.CreateShowArtist{act, {ID: &missing}}},
	} {
		req := duplicateBill(suite.uniqueEventDate(), bill.artists...)
		req.Venues = bill.venues
		_, err := suite.showService.CreateShow(req)
		var refusal *apperrors.ShowError
		suite.Require().True(errors.As(err, &refusal), "%s: got %v", name, err)
		suite.Equal(apperrors.CodeShowValidationFailed, refusal.Code, name)
	}
	suite.Zero(suite.countShows())
}

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_UnreadableFileIsANamedRefusal() {
	for name, content := range map[string]string{
		"no frontmatter": "# A show",
		"unclosed":       "---\nshow:",
		"bad yaml":       "---\n\t: [\n---\n",
		"bad date":       "---\nshow:\n  event_date: tomorrow\n---\n",
	} {
		_, err := suite.showService.ConfirmShowImport([]byte(content), true)
		var refusal *apperrors.ShowError
		suite.Require().True(errors.As(err, &refusal), "%s: got %v", name, err)
		suite.Equal(apperrors.CodeShowValidationFailed, refusal.Code, name)
	}
}
