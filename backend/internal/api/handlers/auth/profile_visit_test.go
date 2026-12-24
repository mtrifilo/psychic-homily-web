package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
)

type visitLog []uint

func (v *visitLog) RecordVisit(userID uint) { *v = append(*v, userID) }

// Only a served profile read, by a session, that the app did not mark as its
// own is a visit.
func TestGetProfileHandler_RecordsAVisit(t *testing.T) {
	user := &authm.User{ID: 7}
	session := testhelpers.CtxWithSession(user, time.Now())

	for _, tc := range []struct {
		name       string
		ctx        context.Context
		background bool
		profileErr error
		want       visitLog
	}{
		{name: "session", ctx: session, want: visitLog{7}},
		{name: "session, background read", ctx: session, background: true},
		{name: "API token", ctx: testhelpers.CtxWithAPIToken(user)},
		{name: "profile not served", ctx: session, profileErr: errors.New("db down")},
		{name: "no principal", ctx: context.Background()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var visits visitLog
			h := NewAuthHandler(&testhelpers.MockAuthService{
				GetUserProfileFn: func(uint) (*authm.User, error) { return user, tc.profileErr },
			}, nil, nil, nil, nil, nil, nil, testConfig()).WithVisitRecorder(&visits)

			_, _ = h.GetProfileHandler(tc.ctx, &GetProfileRequest{Background: tc.background})
			assert.Equal(t, tc.want, visits)
		})
	}
}
