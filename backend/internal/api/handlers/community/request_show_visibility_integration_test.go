package community

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/suite"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
)

// Requests name shows, so they follow the shared show visibility rule both when
// a show is proposed and every time the request is read.
type RequestShowVisibilitySuite struct {
	suite.Suite
	deps    *testhelpers.IntegrationDeps
	handler *RequestHandler
}

func (s *RequestShowVisibilitySuite) SetupSuite() {
	s.deps = testhelpers.SetupIntegrationDeps(s.T())
	s.handler = NewRequestHandler(s.deps.RequestService, nil)
}

func (s *RequestShowVisibilitySuite) TearDownTest() {
	testhelpers.CleanupTables(s.deps.DB)
}

func (s *RequestShowVisibilitySuite) TearDownSuite() {
	s.deps.TestDB.Cleanup()
}

func TestRequestShowVisibilityIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(RequestShowVisibilitySuite))
}

var hiddenShowStatuses = []catalogm.ShowStatus{
	catalogm.ShowStatusPending,
	catalogm.ShowStatusPrivate,
	catalogm.ShowStatusRejected,
}

const missingShowID = uint(987654321)

func (s *RequestShowVisibilitySuite) createShow(submitter *authm.User, status catalogm.ShowStatus) *catalogm.Show {
	show := testhelpers.CreateApprovedShow(s.deps.DB, submitter.ID, fmt.Sprintf("Request Show %s", status))
	slug := fmt.Sprintf("request-show-%d", show.ID)
	s.Require().NoError(s.deps.DB.Model(show).Updates(map[string]any{"slug": slug, "status": status}).Error)
	return show
}

func (s *RequestShowVisibilitySuite) setStatus(show *catalogm.Show, status catalogm.ShowStatus) {
	s.Require().NoError(s.deps.DB.Model(show).Update("status", status).Error)
}

func (s *RequestShowVisibilitySuite) createShowRequest(requester *authm.User, showID *uint) uint {
	request, err := s.deps.RequestService.CreateRequest(requester.ID, "Add this show", "", communitym.RequestEntityShow, showID)
	s.Require().NoError(err)
	return request.ID
}

func (s *RequestShowVisibilitySuite) fulfill(user *authm.User, requestID, showID uint) error {
	req := &FulfillRequestHandlerRequest{RequestID: strconv.FormatUint(uint64(requestID), 10)}
	req.Body.FulfilledEntityID = &showID
	_, err := s.handler.FulfillRequestHandler(testhelpers.CtxWithUser(user), req)
	return err
}

func (s *RequestShowVisibilitySuite) get(ctx context.Context, requestID uint) *contracts.RequestResponse {
	resp, err := s.handler.GetRequestHandler(ctx, &GetRequestHandlerRequest{RequestID: strconv.FormatUint(uint64(requestID), 10)})
	s.Require().NoError(err)
	return resp.Body
}

func (s *RequestShowVisibilitySuite) list(ctx context.Context) *contracts.RequestResponse {
	resp, err := s.handler.ListRequestsHandler(ctx, &ListRequestsHandlerRequest{})
	s.Require().NoError(err)
	s.Require().Len(resp.Body.Requests, 1)
	return resp.Body.Requests[0]
}

func (s *RequestShowVisibilitySuite) assertNamesNoShow(got *contracts.RequestResponse, msg string) {
	s.Nil(got.RequestedEntityID, "%s: id", msg)
	s.Nil(got.RequestedEntitySlug, "%s: slug", msg)
	s.Nil(got.RequestedEntityName, "%s: name", msg)
}

func (s *RequestShowVisibilitySuite) assertNamesShow(got *contracts.RequestResponse, show *catalogm.Show, msg string) {
	s.Require().NotNil(got.RequestedEntityID, "%s: id", msg)
	s.Equal(show.ID, *got.RequestedEntityID, msg)
	s.Require().NotNil(got.RequestedEntitySlug, "%s: slug", msg)
	s.Require().NotNil(got.RequestedEntityName, "%s: name", msg)
	s.Equal(show.Title, *got.RequestedEntityName, msg)
}

// A show the caller cannot see is refused with the answer a show that does not
// exist gets, and the refusal leaves the request open.
func (s *RequestShowVisibilitySuite) TestFulfill_HiddenShowAnswersLikeAMissingOne() {
	requester := testhelpers.CreateTestUser(s.deps.DB)
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	stranger := testhelpers.CreateTestUser(s.deps.DB)
	requestID := s.createShowRequest(requester, nil)

	refusal := func(showID uint) (int, string) {
		err := s.fulfill(stranger, requestID, showID)
		s.Require().Error(err)
		var statusErr huma.StatusError
		s.Require().True(errors.As(err, &statusErr))
		return statusErr.GetStatus(), strings.Replace(err.Error(), fmt.Sprintf("entity %d ", showID), "entity <id> ", 1)
	}
	missingStatus, missingMessage := refusal(missingShowID)
	s.Equal(400, missingStatus)

	for _, status := range hiddenShowStatuses {
		show := s.createShow(submitter, status)
		gotStatus, gotMessage := refusal(show.ID)
		s.Equal(missingStatus, gotStatus, "%s", status)
		s.Equal(missingMessage, gotMessage, "%s", status)
	}

	stored, err := s.deps.RequestService.GetRequest(requestID)
	s.Require().NoError(err)
	s.Equal(communitym.RequestStatusPending, stored.Status)
	s.Nil(stored.RequestedEntityID)
	s.Nil(stored.FulfillerID)
}

func (s *RequestShowVisibilitySuite) TestFulfill_AcceptsAShowTheCallerCanSee() {
	requester := testhelpers.CreateTestUser(s.deps.DB)
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	stranger := testhelpers.CreateTestUser(s.deps.DB)
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	approved := s.createShow(submitter, catalogm.ShowStatusApproved)
	s.NoError(s.fulfill(stranger, s.createShowRequest(requester, nil), approved.ID))

	pending := s.createShow(submitter, catalogm.ShowStatusPending)
	s.NoError(s.fulfill(submitter, s.createShowRequest(requester, nil), pending.ID))
	s.NoError(s.fulfill(admin, s.createShowRequest(requester, nil), pending.ID))
	s.Error(s.fulfill(admin, s.createShowRequest(requester, nil), missingShowID))
}

// A show can be hidden after the request was fulfilled with it, so each read
// decides again. The request itself stays readable.
func (s *RequestShowVisibilitySuite) TestRead_FollowsTheShowsCurrentStatus() {
	requester := testhelpers.CreateTestUser(s.deps.DB)
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	stranger := testhelpers.CreateTestUser(s.deps.DB)
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	show := s.createShow(submitter, catalogm.ShowStatusApproved)

	requestID := s.createShowRequest(requester, nil)
	s.Require().NoError(s.fulfill(stranger, requestID, show.ID))
	s.Require().NoError(s.deps.RequestService.ApproveFulfillment(requestID, requester.ID, false))

	anonymous := context.Background()
	refused := map[string]context.Context{
		"anonymous": anonymous,
		"stranger":  testhelpers.CtxWithUser(stranger),
		"requester": testhelpers.CtxWithUser(requester),
	}
	allowed := map[string]context.Context{
		"submitter": testhelpers.CtxWithUser(submitter),
		"admin":     testhelpers.CtxWithUser(admin),
	}

	for _, status := range hiddenShowStatuses {
		s.setStatus(show, status)
		for who, ctx := range refused {
			msg := fmt.Sprintf("%s, %s", status, who)
			got := s.get(ctx, requestID)
			s.assertNamesNoShow(got, msg)
			s.Equal(communitym.RequestStatusFulfilled, got.Status, msg)
			s.Nil(s.list(ctx).RequestedEntityID, "list: %s", msg)
		}
		for who, ctx := range allowed {
			msg := fmt.Sprintf("%s, %s", status, who)
			s.assertNamesShow(s.get(ctx, requestID), show, msg)
			// The list is shared, so it does not vary by viewer.
			s.Nil(s.list(ctx).RequestedEntityID, "list: %s", msg)
		}
	}

	s.setStatus(show, catalogm.ShowStatusApproved)
	s.assertNamesShow(s.get(anonymous, requestID), show, "approved again")
	s.Equal(&show.ID, s.list(anonymous).RequestedEntityID)
}

// A request can name a show from the start. Whether that id is a hidden show or
// nothing at all must not be readable from any response.
func (s *RequestShowVisibilitySuite) TestRead_HiddenAndMissingShowsAnswerAlike() {
	requester := testhelpers.CreateTestUser(s.deps.DB)
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(requester)
	hidden := s.createShow(submitter, catalogm.ShowStatusPending)

	for name, showID := range map[string]uint{"hidden": hidden.ID, "missing": missingShowID} {
		create := &CreateRequestHandlerRequest{}
		create.Body.Title = "Names a show"
		create.Body.EntityType = communitym.RequestEntityShow
		create.Body.RequestedEntityID = &showID
		created, err := s.handler.CreateRequestHandler(ctx, create)
		s.Require().NoError(err)
		s.assertNamesNoShow(created.Body, name+": create")
		s.assertNamesNoShow(s.get(ctx, created.Body.ID), name+": get")

		update := &UpdateRequestHandlerRequest{RequestID: strconv.FormatUint(uint64(created.Body.ID), 10)}
		title := "Names a show, renamed"
		update.Body.Title = &title
		updated, err := s.handler.UpdateRequestHandler(ctx, update)
		s.Require().NoError(err)
		s.assertNamesNoShow(updated.Body, name+": update")
	}
}

// Only shows have the rule: any other entity keeps its id and its link, also when
// a hidden show happens to share the number.
func (s *RequestShowVisibilitySuite) TestRead_OtherEntityTypesAreUnaffected() {
	requester := testhelpers.CreateTestUser(s.deps.DB)
	sharedID := uint(7_000_001)
	s.Require().NoError(s.deps.DB.Create(&catalogm.Artist{ID: sharedID, Name: "Requested Artist"}).Error)
	s.Require().NoError(s.deps.DB.Create(&catalogm.Show{
		ID: sharedID, Title: "Hidden", EventDate: time.Now().UTC(), Status: catalogm.ShowStatusPending,
	}).Error)

	request, err := s.deps.RequestService.CreateRequest(requester.ID, "An artist", "", communitym.RequestEntityArtist, &sharedID)
	s.Require().NoError(err)

	got := s.get(context.Background(), request.ID)
	s.Equal(&sharedID, got.RequestedEntityID)
	s.Require().NotNil(got.RequestedEntityName)
	s.Equal("Requested Artist", *got.RequestedEntityName)
	s.Equal(&sharedID, s.list(context.Background()).RequestedEntityID)
}
