package shared_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	adminm "psychic-homily-backend/internal/models/admin"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
)

// The rule has one spelling in Go and the rest in SQL. They are only useful
// if they agree, and reading alike is not agreeing — the SQL forms are strings
// assembled by concatenation, and the one that decides a security boundary is
// the one Postgres parses, not the one a reviewer reads.
//
// So these tests enumerate the whole viewer x status matrix and run every
// spelling against a real database. The viewer-taking forms are checked
// against every viewer; the public-tier forms take no viewer and are
// checked against the anonymous row only, which is exactly what they claim to
// be; the recipient form takes its viewer from a row and is checked against the
// no-admin half of the table, which is what it claims to be. A change to one
// that the others do not follow fails here rather than in whichever route
// happens to use it.
//
// LoadedShowVisibleTo is the ONE Go spelling, and ShowVisibleTo is it with a
// lookup in front; both are checked, because a lookup that selected the wrong
// columns would disagree with the predicate it feeds. GET /shows/{id} evaluates
// the former, so the route the truth table below describes is inside the matrix
// rather than beside it.

// showCase is one row of the matrix: a show in some state, and who submitted it.
type showCase struct {
	name        string
	status      catalogm.ShowStatus
	bySubmitter bool
}

var showCases = []showCase{
	{"approved, submitted by the viewer", catalogm.ShowStatusApproved, true},
	{"approved, submitted by somebody else", catalogm.ShowStatusApproved, false},
	{"private, submitted by the viewer", catalogm.ShowStatusPrivate, true},
	{"private, submitted by somebody else", catalogm.ShowStatusPrivate, false},
	{"pending, submitted by the viewer", catalogm.ShowStatusPending, true},
	{"pending, submitted by somebody else", catalogm.ShowStatusPending, false},
	{"rejected, submitted by the viewer", catalogm.ShowStatusRejected, true},
	{"rejected, submitted by somebody else", catalogm.ShowStatusRejected, false},
}

// wantVisible is the rule, written out once as a truth table rather than as a
// second implementation. Every spelling is compared against THIS, so a shared
// bug in the implementations cannot make them agree with each other and be
// wrong together.
func wantVisible(c showCase, viewerIsSubmitter bool, isAdmin bool) bool {
	if isAdmin {
		return true
	}
	if c.status == catalogm.ShowStatusApproved {
		return true
	}
	return c.bySubmitter && viewerIsSubmitter
}

// absentShowID names no show in any fixture here.
const absentShowID = uint(99999999)

// unstorableShowID is past the range of the shows.id column.
const unstorableShowID = uint(3000000000)

// emptyFieldChanges satisfies the revisions.field_changes NOT NULL column. The
// matrix decides visibility from the show, never from the revision's contents.
var emptyFieldChanges = json.RawMessage(`[]`)

func TestShowVisibilitySpellingsAgree(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	// Real user rows: shows.submitted_by carries a foreign key, and a matrix
	// built on invented ids would fail to insert rather than exercise the rule.
	//
	// THREE users, not two. The stranger has to be somebody who submitted
	// nothing: reusing the "somebody else" submitter as the stranger makes the
	// stranger the owner on half the matrix, and those rows then pass for the
	// wrong reason.
	viewerID := testhelpers.CreateTestUser(td.DB).ID
	otherID := testhelpers.CreateTestUser(td.DB).ID
	strangerID := testhelpers.CreateTestUser(td.DB).ID
	// A REAL admin row. VisibleShowRecipientsSQL reads the admin tier from the
	// users table rather than from a ShowViewer, so a viewer struct claiming
	// IsAdmin cannot exercise that branch — only a row with is_admin set can.
	adminID := testhelpers.CreateAdminUser(td.DB).ID

	collection := testhelpers.CreateCollection(t, td.DB, otherID, "Matrix", "matrix", true)

	viewers := []struct {
		name   string
		viewer contracts.ShowViewer
		isSelf bool
	}{
		{"anonymous", contracts.ShowViewer{}, false},
		{"an authenticated stranger", contracts.ShowViewer{UserID: strangerID}, false},
		{"the submitter", contracts.ShowViewer{UserID: viewerID}, true},
		{"an admin", contracts.ShowViewer{UserID: strangerID, IsAdmin: true}, false},
	}

	for i, c := range showCases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			submitter := otherID
			if c.bySubmitter {
				submitter = viewerID
			}
			show := &catalogm.Show{
				Title:       fmt.Sprintf("Matrix Show %d", i),
				EventDate:   time.Now().UTC().AddDate(0, 0, 7),
				Status:      c.status,
				SubmittedBy: &submitter,
			}
			if err := td.DB.Create(show).Error; err != nil {
				t.Fatalf("create show: %v", err)
			}

			// One revision on this show, so the revisions spellings have a row to
			// decide about. from_gated_show stays false: the merge-stamp case is
			// separate and is covered in the revision service's own tests.
			revision := &adminm.Revision{
				EntityType:   shared.RevisionEntityTypeShow,
				EntityID:     show.ID,
				UserID:       &submitter,
				FieldChanges: &emptyFieldChanges,
			}
			if err := td.DB.Create(revision).Error; err != nil {
				t.Fatalf("create revision: %v", err)
			}

			item := &communitym.CollectionItem{
				CollectionID: collection.ID, EntityType: communitym.CollectionEntityShow, EntityID: show.ID,
				AddedByUserID: &otherID,
			}
			if err := td.DB.Create(item).Error; err != nil {
				t.Fatalf("create collection item: %v", err)
			}

			// Read back what the database actually STORED, rather than what the
			// fixture asked for, so a column default or a hook that rewrites
			// either fact is exercised by the row-holding spelling below. Read
			// once: it depends on the show, not on the viewer.
			var stored catalogm.Show
			if err := td.DB.Select("status", "submitted_by").
				First(&stored, show.ID).Error; err != nil {
				t.Fatalf("reload show: %v", err)
			}

			for _, v := range viewers {
				want := wantVisible(c, v.isSelf, v.viewer.IsAdmin)

				if got := shared.ShowVisibleTo(td.DB, show.ID, v.viewer); got != want {
					t.Errorf("ShowVisibleTo for %s = %v, want %v", v.name, got, want)
				}

				// The row-holding spelling, which is what GET /shows/{id}
				// evaluates, handed the values the database actually stored.
				if got := shared.LoadedShowVisibleTo(
					stored.Status, stored.SubmittedBy, v.viewer); got != want {
					t.Errorf("LoadedShowVisibleTo for %s = %v, want %v", v.name, got, want)
				}

				predSQL, predArgs := shared.VisibleShowPredicateSQL("shows", v.viewer)
				if got := countShowsMatching(t, td.DB, show.ID, predSQL, predArgs); (got > 0) != want {
					t.Errorf("VisibleShowPredicateSQL for %s matched %d rows, want visible=%v", v.name, got, want)
				}

				ids, err := shared.VisibleShowIDs(td.DB, []uint{show.ID, absentShowID, unstorableShowID}, v.viewer)
				if err != nil {
					t.Fatalf("VisibleShowIDs for %s: %v", v.name, err)
				}
				if ids[show.ID] != want || ids[absentShowID] || ids[unstorableShowID] {
					t.Errorf("VisibleShowIDs for %s = %v, want visible=%v and no missing show", v.name, ids, want)
				}

				itemSQL, itemArgs := shared.VisibleCollectionItemForViewerSQL("collection_items", v.viewer)
				if got := countItemsMatching(t, td.DB, item.ID, itemSQL, itemArgs); (got > 0) != want {
					t.Errorf("VisibleCollectionItemForViewerSQL for %s matched %d rows, want visible=%v", v.name, got, want)
				}

				// Asked from the collections table, which holds no item, so the
				// id is all the condition has.
				notHiddenSQL, notHiddenArgs := shared.CollectionItemNotHiddenSQL(fmt.Sprint(item.ID), v.viewer)
				if got := countCollectionsMatching(t, td.DB, collection.ID, notHiddenSQL, notHiddenArgs); (got > 0) != want {
					t.Errorf("CollectionItemNotHiddenSQL for %s matched %d rows, want visible=%v", v.name, got, want)
				}
				goneSQL, goneArgs := shared.CollectionItemNotHiddenSQL("99999999", v.viewer)
				if got := countCollectionsMatching(t, td.DB, collection.ID, goneSQL, goneArgs); got != 1 {
					t.Errorf("CollectionItemNotHiddenSQL refused a missing item for %s", v.name)
				}

				existsSQL, existsArgs := shared.VisibleShowExistsSQL("revisions.entity_id", v.viewer)
				if got := countRevisionsMatching(t, td.DB, revision.ID, existsSQL, existsArgs); (got > 0) != want {
					t.Errorf("VisibleShowExistsSQL for %s matched %d rows, want visible=%v", v.name, got, want)
				}

				revSQL, revArgs := shared.VisibleShowRevisionsSQL(shared.RevisionsTable, v.viewer)
				if got := countRevisionsMatching(t, td.DB, revision.ID, revSQL, revArgs); (got > 0) != want {
					t.Errorf("VisibleShowRevisionsSQL for %s matched %d rows, want visible=%v", v.name, got, want)
				}

				entitySQL, entityArgs := shared.VisibleShowCommentEntitySQL("e.entity_type", "e.entity_id", v.viewer)
				if got := countEntityRowMatching(t, td.DB, shared.CommentEntityTypeShow, show.ID, entitySQL, entityArgs); (got > 0) != want {
					t.Errorf("VisibleShowCommentEntitySQL for %s matched %d rows, want visible=%v", v.name, got, want)
				}
				// The other half of the polymorphic form: a row naming a
				// non-show entity passes for everyone, whatever the show with
				// that id happens to be. A gate that read the id without the
				// type would hide an artist's comments because a private show
				// shares its number.
				if got := countEntityRowMatching(t, td.DB, "artist", show.ID, entitySQL, entityArgs); got != 1 {
					t.Errorf("VisibleShowCommentEntitySQL withheld an ARTIST row from %s", v.name)
				}

				// The recipient form fixes the show and varies the viewer, and it
				// reads BOTH viewer facts out of the row rather than out of a
				// ShowViewer. So the expected answer here is driven by what the
				// USERS TABLE says, not by what v.viewer claims: all three users
				// in this matrix are ordinary rows, so even the viewer that
				// carries IsAdmin gets the non-admin answer. The real admin row
				// is checked separately below.
				//
				// The anonymous viewer is skipped rather than expected to fail:
				// this form reads a user id out of a row, and there is no row
				// for nobody. A fan-out has recipients or it does not run.
				if v.viewer.UserID != 0 {
					recipientSQL, recipientArgs := shared.VisibleShowRecipientsSQL(show.ID, "users.id", "users.is_admin")
					wantRecipient := wantVisible(c, v.isSelf, false)
					if got := countUsersMatching(t, td.DB, v.viewer.UserID, recipientSQL, recipientArgs); (got > 0) != wantRecipient {
						t.Errorf("VisibleShowRecipientsSQL for %s matched %d rows, want visible=%v",
							v.name, got, wantRecipient)
					}
				}
			}

			// The admin ROW: is_admin comes off the users table, so this is the
			// only way to exercise that branch. An admin is a recipient for every
			// show state, which is what keeps a fan-out from permanently
			// disagreeing with the read gates that do grant them the show.
			recipientSQL, recipientArgs := shared.VisibleShowRecipientsSQL(show.ID, "users.id", "users.is_admin")
			if got := countUsersMatching(t, td.DB, adminID, recipientSQL, recipientArgs); got != 1 {
				t.Errorf("VisibleShowRecipientsSQL withheld a %s show from an ADMIN recipient", c.name)
			}
			// ...and with no admin expression the branch disappears entirely,
			// which is what a call site with no users table in scope gets.
			noAdminSQL, noAdminArgs := shared.VisibleShowRecipientsSQL(show.ID, "users.id", "")
			if got := countUsersMatching(t, td.DB, adminID, noAdminSQL, noAdminArgs); (got > 0) != wantVisible(c, false, false) {
				t.Errorf("VisibleShowRecipientsSQL with no admin expression matched %d rows for %s", got, c.name)
			}

			// The public-tier forms take no viewer, so they are
			// compared against the anonymous answer only. That IS what they claim
			// to be: the public tier, for every caller.
			publicWant := wantVisible(c, false, false)
			if got := countShowsMatching(t, td.DB, show.ID,
				shared.PublicShowPredicateSQL("shows"), nil); (got > 0) != publicWant {
				t.Errorf("PublicShowPredicateSQL matched %d rows, want visible=%v", got, publicWant)
			}
			if got := countRevisionsMatching(t, td.DB, revision.ID,
				shared.PublicShowRevisionsSQL(shared.RevisionsTable), nil); (got > 0) != publicWant {
				t.Errorf("PublicShowRevisionsSQL matched %d rows, want visible=%v", got, publicWant)
			}
			publicItemSQL, publicItemArgs := shared.VisibleCollectionItemSQL("collection_items")
			if got := countItemsMatching(t, td.DB, item.ID, publicItemSQL, publicItemArgs); (got > 0) != publicWant {
				t.Errorf("VisibleCollectionItemSQL matched %d rows, want visible=%v", got, publicWant)
			}
		})
	}
}

// TestUncancelledShowPredicateSQL pins the fragment against Postgres rather
// than against its own string: a cancelled show is outside it whatever its
// status, and an uncancelled one is inside it.
//
// It is NOT a visibility gate, so it is tested on its own rather than folded
// into the matrix above: a surface composes it WITH a visibility predicate, and
// a row this keeps can still be one no stranger may see.
func TestUncancelledShowPredicateSQL(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	submitter := testhelpers.CreateTestUser(td.DB).ID

	for _, tc := range []struct {
		name      string
		cancelled bool
		want      int64
	}{
		{"a show that is still going ahead", false, 1},
		{"a cancelled show", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			show := &catalogm.Show{
				Title:       "Cancellation Fixture",
				EventDate:   time.Now().UTC().AddDate(0, 0, 7),
				Status:      catalogm.ShowStatusApproved,
				SubmittedBy: &submitter,
				IsCancelled: tc.cancelled,
			}
			if err := td.DB.Create(show).Error; err != nil {
				t.Fatalf("create show: %v", err)
			}
			// Written explicitly after the insert: a false bool is GORM's zero
			// value on Create, so the uncancelled half would otherwise be the
			// column default rather than a value this test set.
			if err := td.DB.Model(&catalogm.Show{}).Where("id = ?", show.ID).
				Update("is_cancelled", tc.cancelled).Error; err != nil {
				t.Fatalf("set is_cancelled: %v", err)
			}
			if got := countShowsMatching(t, td.DB, show.ID,
				shared.UncancelledShowPredicateSQL("shows"), nil); got != tc.want {
				t.Errorf("UncancelledShowPredicateSQL matched %d rows, want %d", got, tc.want)
			}
		})
	}
}

// A show id nobody has used must be invisible to every non-admin, because
// "hidden" and "absent" have to answer the same on every route that uses this.
func TestShowVisibilityFailsClosedOnAMissingShow(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	for _, v := range []struct {
		name   string
		viewer contracts.ShowViewer
	}{
		{"anonymous", contracts.ShowViewer{}},
		{"an authenticated caller", contracts.ShowViewer{UserID: 7}},
	} {
		if shared.ShowVisibleTo(td.DB, absentShowID, v.viewer) {
			t.Errorf("a show id that does not exist is visible to %s", v.name)
		}
		predSQL, predArgs := shared.VisibleShowPredicateSQL("shows", v.viewer)
		if got := countShowsMatching(t, td.DB, absentShowID, predSQL, predArgs); got != 0 {
			t.Errorf("VisibleShowPredicateSQL matched %d rows for a missing show as %s", got, v.name)
		}
	}
}

// Show id 0 is the zero value a caller reaches this with when an id failed to
// parse or was never set. It is never a real row, and answering "visible"
// for it would open every route that gates on this to an unset parameter.
func TestShowVisibilityRefusesTheZeroID(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	if shared.ShowVisibleTo(td.DB, 0, contracts.ShowViewer{UserID: 5}) {
		t.Error("show id 0 is visible")
	}
}

// A nil handle is a construction bug, and the safe answer to a construction bug
// on a security boundary is "no".
func TestShowVisibilityFailsClosedWithoutADatabase(t *testing.T) {
	if shared.ShowVisibleTo(nil, 1, contracts.ShowViewer{UserID: 5}) {
		t.Error("a nil database answered visible")
	}
	var svc *shared.ShowVisibilityService
	if svc.ShowVisibleTo(1, contracts.ShowViewer{UserID: 5}) {
		t.Error("a nil ShowVisibilityService answered visible")
	}
}

func countShowsMatching(t *testing.T, db *gorm.DB, showID uint, cond string, args []interface{}) int64 {
	t.Helper()
	var count int64
	q := db.Model(&catalogm.Show{}).Where("id = ?", showID)
	if err := q.Where(cond, args...).Count(&count).Error; err != nil {
		t.Fatalf("count shows with %q: %v", cond, err)
	}
	return count
}

// countEntityRowMatching runs a polymorphic (entity_type, entity_id) condition
// against a one-row synthetic table rather than against comments or
// comment_subscriptions.
//
// The condition under test reads exactly two columns and nothing else, so a real
// table would add foreign keys, a moderation status and an author to a fixture
// whose only job is to carry a type beside an id. The alias is `e`, which is
// what the caller above qualifies the expressions with.
func countEntityRowMatching(t *testing.T, db *gorm.DB, entityType string, entityID uint, cond string, args []interface{}) int64 {
	t.Helper()
	sqlArgs := append([]interface{}{entityType, entityID}, args...)
	var count int64
	if err := db.Raw(
		"SELECT COUNT(*) FROM (SELECT ?::text AS entity_type, ?::bigint AS entity_id) e WHERE "+cond,
		sqlArgs...,
	).Scan(&count).Error; err != nil {
		t.Fatalf("count entity rows with %q: %v", cond, err)
	}
	return count
}

// countUsersMatching runs a recipient condition against one real user row, which
// is what the fan-out queries it over.
func countUsersMatching(t *testing.T, db *gorm.DB, userID uint, cond string, args []interface{}) int64 {
	t.Helper()
	var count int64
	q := db.Table("users").Where("users.id = ?", userID)
	if err := q.Where(cond, args...).Count(&count).Error; err != nil {
		t.Fatalf("count users with %q: %v", cond, err)
	}
	return count
}

func countRevisionsMatching(t *testing.T, db *gorm.DB, revisionID uint, cond string, args []interface{}) int64 {
	t.Helper()
	var count int64
	q := db.Model(&adminm.Revision{}).Where("revisions.id = ?", revisionID)
	if err := q.Where(cond, args...).Count(&count).Error; err != nil {
		t.Fatalf("count revisions with %q: %v", cond, err)
	}
	return count
}

func countItemsMatching(t *testing.T, db *gorm.DB, itemID uint, cond string, args []interface{}) int64 {
	t.Helper()
	var count int64
	q := db.Model(&communitym.CollectionItem{}).Where("collection_items.id = ?", itemID)
	if err := q.Where(cond, args...).Count(&count).Error; err != nil {
		t.Fatalf("count collection items with %q: %v", cond, err)
	}
	return count
}
