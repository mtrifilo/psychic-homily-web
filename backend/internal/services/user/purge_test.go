package user

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/scoring"
	"psychic-homily-backend/internal/testutil"
)

// userForeignKey is one column that references users, as the catalog has it.
type userForeignKey struct {
	TableName  string
	ColumnName string
	// OnDelete is pg_constraint.confdeltype: a = no action, r = restrict,
	// c = cascade, n = set null, d = set default.
	OnDelete string
}

func (suite *UserServiceIntegrationTestSuite) userForeignKeys(database *gorm.DB) []userForeignKey {
	var keys []userForeignKey
	suite.Require().NoError(database.Raw(`
		SELECT c.conrelid::regclass::text AS table_name, a.attname AS column_name,
		       c.confdeltype::text AS on_delete
		FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass
		ORDER BY 1, 2`).Scan(&keys).Error)
	suite.Require().NotEmpty(keys)
	return keys
}

// A foreign key with no ON DELETE action on users, or on any table a users
// delete cascades into, stops an account that has a row there from ever being
// deleted.
func (suite *UserServiceIntegrationTestSuite) TestNoForeignKeyBlocksDeletingAnAccount() {
	var blocking []string
	suite.Require().NoError(suite.db.Raw(`
		WITH RECURSIVE deleted_with_user(oid) AS (
			SELECT 'users'::regclass::oid
			UNION
			SELECT c.conrelid FROM pg_constraint c
			JOIN deleted_with_user d ON c.confrelid = d.oid
			WHERE c.contype = 'f' AND c.confdeltype = 'c'
		)
		SELECT c.conrelid::regclass::text || ': ' || c.conname || ' ' || pg_get_constraintdef(c.oid)
		FROM pg_constraint c JOIN deleted_with_user d ON c.confrelid = d.oid
		WHERE c.contype = 'f' AND c.confdeltype IN ('a', 'r')
		ORDER BY 1`).Scan(&blocking).Error)
	suite.Empty(blocking, "each of these blocks deleting an account. Give it ON DELETE SET NULL "+
		"(on a nullable column) when the row is a contribution that stays without its person, or "+
		"ON DELETE CASCADE when the row is the person's own and goes with them")
}

// The owner's ruling on what a deleted account leaves behind.
func (suite *UserServiceIntegrationTestSuite) TestAccountDeleteKeepsContributionsAndDropsPersonalRows() {
	want := map[string]string{
		"comments.user_id":                  "n",
		"comments.hidden_by_user_id":        "n",
		"revisions.user_id":                 "n",
		"entity_tags.added_by_user_id":      "n",
		"pending_entity_edits.submitted_by": "n",
		"pending_entity_edits.reviewed_by":  "n",
		"requests.requester_id":             "n",
		"requests.fulfiller_id":             "n",
		"entity_requests.requester_id":      "n",
		"entity_requests.decided_by":        "n",
		"entity_reports.reviewed_by":        "n",
		"entity_reports.reported_by":        "c",
		"tag_votes.user_id":                 "c",
		"artist_relationship_votes.user_id": "c",
		"comment_votes.user_id":             "c",
		"request_votes.user_id":             "c",
		"comment_subscriptions.user_id":     "c",
		"comment_last_read.user_id":         "c",
	}
	got := map[string]string{}
	for _, k := range suite.userForeignKeys(suite.db) {
		name := k.TableName + "." + k.ColumnName
		if _, ok := want[name]; ok {
			got[name] = k.OnDelete
		}
	}
	suite.Equal(want, got)
}

// Every column that references users, read from the catalog, holds a row of the
// account when it is purged. The purge succeeds, a CASCADE row is gone, and a
// SET NULL row is still there with its column empty.
//
// It has a database of its own because the fixture rows are committed without
// their parents: Postgres skips the foreign key check on a column an update
// leaves alone only when the row predates the transaction.
func (suite *UserServiceIntegrationTestSuite) TestPermanentlyDeleteUser_WithARowInEveryTable() {
	testDB := testutil.SetupTestPostgres(suite.T())
	defer testDB.Cleanup()
	database := testDB.DB

	victim := &authm.User{Email: stringPtr("purge-every-table@example.com"), IsActive: true}
	bystander := &authm.User{Email: stringPtr("purge-bystander@example.com"), IsActive: true}
	suite.Require().NoError(database.Create(victim).Error)
	suite.Require().NoError(database.Create(bystander).Error)

	keys := suite.userForeignKeys(database)
	before := map[string]int64{}
	kept := map[string]int64{}
	suite.Require().NoError(database.Transaction(func(tx *gorm.DB) error {
		restoreChecks := suite.dropChecks(tx, keys)
		// Foreign keys and triggers are off for the inserts, so a fixture needs
		// no real parent rows.
		suite.Require().NoError(tx.Exec(`SET LOCAL session_replication_role = replica`).Error)
		for i, k := range keys {
			if _, seen := before[k.TableName]; !seen {
				before[k.TableName] = suite.rowCount(tx, k.TableName, "TRUE")
			}
			suite.insertRowNaming(tx, k, victim.ID, bystander.ID, i+1)
			if k.OnDelete == "n" {
				kept[k.TableName]++
			}
		}
		restoreChecks()
		return nil
	}))

	suite.Require().NoError(NewUserService(database).PermanentlyDeleteUser(victim.ID))

	suite.Zero(suite.rowCount(database, "users", fmt.Sprintf("id = %d", victim.ID)))
	for _, k := range keys {
		suite.Zero(suite.rowCount(database, k.TableName, fmt.Sprintf("%s = %d", k.ColumnName, victim.ID)),
			"%s.%s still names the deleted account", k.TableName, k.ColumnName)
	}
	for table, n := range before {
		suite.Equal(n+kept[table], suite.rowCount(database, table, "TRUE"),
			"%s: the rows that name the account in a SET NULL column stay, and only those", table)
	}
}

// dropChecks drops the CHECK constraints of the tables in keys, so a generated
// row need not know each table's vocabulary. The returned function puts back,
// unvalidated, the ones that read a column referencing users: an update is held
// to an unvalidated CHECK, so one that refuses an emptied column still fails
// the purge.
func (suite *UserServiceIntegrationTestSuite) dropChecks(tx *gorm.DB, keys []userForeignKey) func() {
	var checks []struct {
		TableName, Name, Definition string
		ReadsUser                   bool
	}
	tables := make([]string, len(keys))
	for i, k := range keys {
		tables[i] = k.TableName
	}
	suite.Require().NoError(tx.Raw(`
		SELECT c.conrelid::regclass::text AS table_name, quote_ident(c.conname) AS name,
		       pg_get_constraintdef(c.oid) AS definition,
		       EXISTS (SELECT 1 FROM pg_constraint f
		               WHERE f.conrelid = c.conrelid AND f.contype = 'f'
		                 AND f.confrelid = 'users'::regclass AND f.confdeltype = 'n'
		                 AND f.conkey && c.conkey) AS reads_user
		FROM pg_constraint c
		WHERE c.contype = 'c' AND c.conrelid::regclass::text IN ?`, tables).Scan(&checks).Error)
	for _, c := range checks {
		suite.Require().NoError(tx.Exec(
			"ALTER TABLE " + c.TableName + " DROP CONSTRAINT " + c.Name).Error)
	}
	return func() {
		for _, c := range checks {
			if c.ReadsUser {
				suite.Require().NoError(tx.Exec("ALTER TABLE " + c.TableName + " ADD CONSTRAINT " +
					c.Name + " " + strings.TrimSuffix(c.Definition, " NOT VALID") + " NOT VALID").Error)
			}
		}
	}
}

// insertRowNaming inserts one row into k's table with victimID in k's column.
// Every other column that must have a value gets one made from its type and n;
// one that references users gets otherID.
func (suite *UserServiceIntegrationTestSuite) insertRowNaming(tx *gorm.DB, k userForeignKey, victimID, otherID uint, n int) {
	var columns []struct {
		Name, Type     string
		Length         int
		Label          *string
		ReferencesUser bool
	}
	suite.Require().NoError(tx.Raw(`
		SELECT a.attname AS name, t.typname AS type, GREATEST(a.atttypmod - 4, 0) AS length,
		       (SELECT enumlabel FROM pg_enum e WHERE e.enumtypid = t.oid ORDER BY enumsortorder LIMIT 1) AS label,
		       EXISTS (SELECT 1 FROM pg_constraint f
		               WHERE f.conrelid = a.attrelid AND f.contype = 'f'
		                 AND f.confrelid = 'users'::regclass AND a.attnum = ANY (f.conkey)) AS references_user
		FROM pg_attribute a JOIN pg_type t ON t.oid = a.atttypid
		WHERE a.attrelid = ?::regclass AND a.attnum > 0 AND NOT a.attisdropped
		  AND (a.attname = ? OR (a.attnotnull AND NOT a.atthasdef AND a.attidentity = ''))`,
		k.TableName, k.ColumnName).Scan(&columns).Error)

	names := make([]string, len(columns))
	values := make([]string, len(columns))
	for i, c := range columns {
		names[i] = c.Name
		switch {
		case c.Name == k.ColumnName:
			values[i] = fmt.Sprint(victimID)
		case c.ReferencesUser:
			values[i] = fmt.Sprint(otherID)
		case c.Label != nil:
			values[i] = "'" + *c.Label + "'"
		default:
			values[i] = suite.sqlValueOfType(k.TableName+"."+c.Name, c.Type, c.Length, n)
		}
	}
	suite.Require().NoError(tx.Exec(fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		k.TableName, strings.Join(names, ", "), strings.Join(values, ", "))).Error,
		"insert a row naming the account in %s.%s", k.TableName, k.ColumnName)
}

func (suite *UserServiceIntegrationTestSuite) sqlValueOfType(column, typ string, length, n int) string {
	switch typ {
	case "int2", "int4", "int8", "numeric", "float4", "float8":
		return fmt.Sprint(n)
	case "text", "varchar", "bpchar", "citext":
		v := fmt.Sprintf("v%d", n)
		if length > 0 && len(v) > length {
			v = v[:length]
		}
		return "'" + v + "'"
	case "bool":
		return "false"
	case "timestamptz", "timestamp", "date":
		return "now()"
	case "json", "jsonb":
		return "'{}'"
	case "uuid":
		return "gen_random_uuid()"
	case "bytea":
		return fmt.Sprintf("'\\x%08x'::bytea", n)
	}
	if strings.HasPrefix(typ, "_") {
		return "'{}'"
	}
	suite.FailNow("no fixture value for a column type", "%s is %s; add it to sqlValueOfType", column, typ)
	return ""
}

func (suite *UserServiceIntegrationTestSuite) rowCount(tx *gorm.DB, table, where string) int64 {
	var n int64
	suite.Require().NoError(tx.Raw("SELECT COUNT(*) FROM " + table + " WHERE " + where).Scan(&n).Error)
	return n
}

// The totals stored beside votes are recounted without the deleted votes. The
// score of a computed relationship comes from data, not votes, and is left as
// it was.
func (suite *UserServiceIntegrationTestSuite) TestPermanentlyDeleteUser_RecountsStoredVoteTotals() {
	tx := suite.db.Begin()
	suite.Require().NoError(tx.Error)
	defer tx.Rollback()

	author := &authm.User{Email: stringPtr("recount-author@example.com"), IsActive: true}
	victim := &authm.User{Email: stringPtr("recount-victim@example.com"), IsActive: true}
	voter := &authm.User{Email: stringPtr("recount-voter@example.com"), IsActive: true}
	for _, u := range []*authm.User{author, victim, voter} {
		suite.Require().NoError(tx.Create(u).Error)
	}

	comment := &engagementm.Comment{
		EntityType: "artist", EntityID: 1, Kind: "comment", UserID: &author.ID,
		Body: "x", BodyHTML: "x", Visibility: "visible", ReplyPermission: "anyone",
		Ups: 1, Downs: 1, Score: scoring.WilsonScore(1, 1),
	}
	suite.Require().NoError(tx.Create(comment).Error)
	suite.Require().NoError(tx.Exec(
		`INSERT INTO comment_votes (comment_id, user_id, direction) VALUES (?, ?, 1), (?, ?, -1)`,
		comment.ID, voter.ID, comment.ID, victim.ID).Error)

	var requestID uint
	suite.Require().NoError(tx.Raw(
		`INSERT INTO requests (title, entity_type, requester_id, upvotes, downvotes, vote_score)
		 VALUES ('Recount', 'artist', ?, 2, 0, 2) RETURNING id`, author.ID).Scan(&requestID).Error)
	suite.Require().NoError(tx.Exec(
		`INSERT INTO request_votes (request_id, user_id, vote) VALUES (?, ?, 1), (?, ?, 1)`,
		requestID, voter.ID, requestID, victim.ID).Error)

	a := &catalogm.Artist{Name: "Recount A"}
	b := &catalogm.Artist{Name: "Recount B"}
	suite.Require().NoError(tx.Create(a).Error)
	suite.Require().NoError(tx.Create(b).Error)
	var rel catalogm.ArtistRelationship
	for _, r := range []struct {
		relType     string
		score       float32
		autoDerived bool
	}{
		{catalogm.RelationshipTypeSimilar, float32(rel.WilsonScore(1, 1)), false},
		{catalogm.RelationshipTypeSharedBills, 0.75, true},
	} {
		suite.Require().NoError(tx.Exec(
			`INSERT INTO artist_relationships (source_artist_id, target_artist_id, relationship_type, score, auto_derived)
			 VALUES (?, ?, ?, ?, ?)`, a.ID, b.ID, r.relType, r.score, r.autoDerived).Error)
		suite.Require().NoError(tx.Exec(
			`INSERT INTO artist_relationship_votes (source_artist_id, target_artist_id, relationship_type, user_id, direction)
			 VALUES (?, ?, ?, ?, 1), (?, ?, ?, ?, -1)`,
			a.ID, b.ID, r.relType, voter.ID, a.ID, b.ID, r.relType, victim.ID).Error)
	}

	suite.Require().NoError(NewUserService(tx).PermanentlyDeleteUser(victim.ID))

	var after engagementm.Comment
	suite.Require().NoError(tx.First(&after, comment.ID).Error)
	suite.Equal(1, after.Ups)
	suite.Equal(0, after.Downs)
	suite.InDelta(scoring.WilsonScore(1, 0), after.Score, 1e-9)

	var request struct{ Upvotes, Downvotes, VoteScore int }
	suite.Require().NoError(tx.Raw(
		`SELECT upvotes, downvotes, vote_score FROM requests WHERE id = ?`, requestID).Scan(&request).Error)
	suite.Equal(1, request.Upvotes)
	suite.Equal(0, request.Downvotes)
	suite.Equal(1, request.VoteScore)

	score := func(relType string) float32 {
		var got float32
		suite.Require().NoError(tx.Raw(
			`SELECT score FROM artist_relationships WHERE source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?`,
			a.ID, b.ID, relType).Scan(&got).Error)
		return got
	}
	suite.InDelta(rel.WilsonScore(1, 0), score(catalogm.RelationshipTypeSimilar), 1e-6)
	suite.InDelta(0.75, score(catalogm.RelationshipTypeSharedBills), 1e-6)
}

// The privacy policy says the active days go with the account, so they go even
// when the rest of the purge fails and rolls back.
func (suite *UserServiceIntegrationTestSuite) TestPermanentlyDeleteUser_ActiveDaysGoWhenTheDeleteFails() {
	user := &authm.User{Email: stringPtr("permdelete-fails@example.com"), IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO user_active_days (user_id, day) VALUES (?, '2026-12-23')`, user.ID).Error)
	suite.Require().NoError(suite.db.Exec(
		`CREATE TABLE blocks_user_delete (user_id INTEGER REFERENCES users(id))`).Error)
	defer suite.db.Exec(`DROP TABLE blocks_user_delete`)
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO blocks_user_delete VALUES (?)`, user.ID).Error)

	suite.Require().Error(suite.userService.PermanentlyDeleteUser(user.ID))

	days, err := activeDaysOf(suite.db, user.ID)
	suite.Require().NoError(err)
	suite.Empty(days)
	suite.Equal(int64(1), suite.rowCount(suite.db, "users", fmt.Sprintf("id = %d", user.ID)))
}
