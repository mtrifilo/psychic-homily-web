package main

// clean removes the tool rows of one instance, or of every instance, with
// everything that hangs off them: the shows' venue and artist links, text-only
// names and alert batch rows (by cascade), the link and the community label
// derived from a bill two test artists share, and the test accounts' bookmarks
// and venue alerts.
// It refuses, deleting nothing, when any row it did not create points at one
// of them (see foreignRefs).
func (s *seeder) clean(doomed rowSet) error {
	if doomed.empty() {
		s.printf("clean: no tool rows in scope\n")
		return nil
	}
	s.printf("clean: %d venues %v, %d artists %v, %d shows\n",
		len(doomed.venues), doomed.venues, len(doomed.artists), doomed.artists, len(doomed.shows))
	return s.remove(doomed)
}
