package pagerefresh

import (
	"fmt"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

func (s *SenderSuite) createUser() uint {
	s.seq++
	return s.insertID(`INSERT INTO users (email, is_active) VALUES (?, TRUE)`, fmt.Sprintf("refresh-%d@example.com", s.seq))
}

func (s *SenderSuite) clearAccounts() {
	for _, table := range []string{"entity_tags", "tags", "collections", "shows", "users", "page_refresh_queue"} {
		s.exec("DELETE FROM " + table)
	}
}

// Closing an account queues one fact, and the run turns it into every cached
// page that names the person. Recovering it does the same.
func (s *SenderSuite) TestAccountCloseAndRecovery_SendThePagesThatNameThePerson() {
	defer s.clearAccounts()
	person, other := s.createUser(), s.createUser()
	collection := func(slug string, creator uint, public bool, forkedFrom *uint) uint {
		return s.insertID(`INSERT INTO collections (title, slug, creator_id, is_public, forked_from_collection_id, updated_at)
			VALUES (?, ?, ?, ?, ?, NOW() - make_interval(secs => ?))`, slug, slug, creator, public, forkedFrom, s.seq)
	}
	own := collection("own", person, true, nil)
	s.seq++
	collection("fork-of-own", other, true, &own)
	s.seq++
	shared := collection("holds-their-item", other, true, nil)
	collection("private", person, false, nil)
	collection("unrelated", other, true, nil)
	s.exec(`INSERT INTO collection_items (collection_id, entity_type, entity_id, added_by_user_id) VALUES (?, 'artist', 1, ?)`,
		shared, person)
	tag := func(slug string, creator uint, usage int) uint {
		return s.insertID(`INSERT INTO tags (name, slug, category, created_by_user_id, usage_count) VALUES (?, ?, 'other', ?, ?)`,
			slug, slug, creator, usage)
	}
	applied := tag("applied-tag", other, 3)
	tag("created-tag", person, 1)
	tag("unrelated-tag", other, 9)
	s.exec(`INSERT INTO entity_tags (tag_id, entity_type, entity_id, added_by_user_id) VALUES (?, 'artist', 1, ?)`, applied, person)
	show := func(slug string, submitter uint, status string) {
		s.exec(`INSERT INTO shows (title, slug, event_date, status, submitted_by) VALUES ('', ?, NOW(), ?::show_status, ?)`,
			slug, status, submitter)
	}
	show("their-show", person, "approved")
	show("their-pending-show", person, "pending")
	show("unrelated-show", other, "approved")
	want := []entry{
		{Type: "collection", Slug: "own"},
		{Type: "collection", Slug: "fork-of-own"},
		{Type: "collection", Slug: "holds-their-item"},
		{Type: "tag", Slug: "applied-tag"},
		{Type: "tag", Slug: "created-tag"},
		{Type: "show", Slug: "their-show"},
	}

	for _, change := range []string{
		`UPDATE users SET is_active = FALSE, deleted_at = NOW() WHERE id = ?`,
		`UPDATE users SET is_active = TRUE, deleted_at = NULL WHERE id = ?`,
	} {
		s.clearFacts()
		s.exec(change, person)
		s.Require().Len(s.rows(), 1)
		s.settle()

		stub, sender := s.okSender()
		stats := s.run(sender)

		s.Equal(want, sentEntries(stub), change)
		s.Equal(1, stats.sent)
	}
}

// An account past the bound sends maxAccountPagesPerKind pages, the soonest and
// most recent shows first, and the fact is done: the rest wait for their own
// cache lifetime.
func (s *SenderSuite) TestAccountOverThePageLimit_SendsTheFirstPagesOnly() {
	defer s.clearAccounts()
	person := s.createUser()
	s.exec(`INSERT INTO shows (title, slug, event_date, status, submitted_by)
		SELECT '', 'show-' || n, NOW() - make_interval(days => n), 'approved', ?
		FROM generate_series(1, ?) AS n`, person, maxAccountPagesPerKind+7)
	s.clearFacts()
	s.exec(`UPDATE users SET is_active = FALSE WHERE id = ?`, person)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	entries := sentEntries(stub)
	s.Require().Len(entries, maxAccountPagesPerKind)
	s.Equal("show-1", entries[0].Slug)
	s.Equal(maxAccountPagesPerKind/maxEntriesPerRequest, stats.requests)
	s.Equal(catalogm.PageRefreshStatusDone, s.rows()[0].Status)
}

// An account no page names finishes without a request.
func (s *SenderSuite) TestAccountWithNoPages_SendsNothing() {
	defer s.clearAccounts()
	person := s.createUser()
	s.clearFacts()
	s.exec(`UPDATE users SET is_active = FALSE WHERE id = ?`, person)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Empty(stub.received())
	s.Equal(1, stats.skipped)
}
