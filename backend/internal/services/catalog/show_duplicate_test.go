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
	_, err := suite.showService.CreateShow(duplicateBill(eventDate,
		statedAct("Key Headliner A", contracts.SetTypeHeadliner), statedAct("Key Shared Opener", contracts.SetTypeOpener)))
	suite.Require().NoError(err)

	_, err = suite.showService.CreateShow(duplicateBill(eventDate,
		statedAct("Key Headliner B", contracts.SetTypeHeadliner), statedAct("Key Shared Opener", contracts.SetTypeOpener)))

	dup, ok := apperrors.AsShowDuplicate(err)
	suite.Require().True(ok, "want SHOW_DUPLICATE, got %v", err)
	suite.Zero(dup.ShowID, "the constraint does not name the show")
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

// Other failures keep out of the duplicate code, including a unique violation
// that is not about an existing show.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_OtherFailuresAreNotDuplicates() {
	twice := duplicateBill(suite.uniqueEventDate(),
		statedAct("Billed Twice", contracts.SetTypeHeadliner), statedAct("Billed Twice", contracts.SetTypeOpener))
	_, err := suite.showService.CreateShow(twice)
	suite.Require().Error(err)
	suite.Equal("show_artists_pkey", shared.ViolatedConstraint(err))
	_, ok := apperrors.AsShowDuplicate(err)
	suite.False(ok, "one act billed twice is not an existing show: %v", err)

	tooLong := duplicateBill(suite.uniqueEventDate(), statedAct("Long State Act", contracts.SetTypeHeadliner))
	tooLong.State = strings.Repeat("x", 11)
	_, err = suite.showService.CreateShow(tooLong)
	var pgErr *pgconn.PgError
	suite.Require().True(errors.As(err, &pgErr), "got %v", err)
	suite.Equal("22001", pgErr.Code)
	_, ok = apperrors.AsShowDuplicate(err)
	suite.False(ok)
	suite.Zero(suite.countShows())
}
