package catalog

// mbLookupQueue hands a pass the artists to look up, each at most once. Most
// come in lookup order. An extra is an artist asked out of turn because the
// other artist of one of its links was asked and did not list the link.
//
// Extras take places of the pass's limit, at most maxExtras of them, so at
// least places-maxExtras artists come in lookup order. Every pass therefore
// moves through the order however many extras the same links ask for each
// time.
type mbLookupQueue struct {
	order  []mbArtistRow
	next   int
	places int
	taken  map[uint]struct{}

	extras     []mbArtistRow
	extrasLeft int
	byID       map[uint]mbArtistRow
	// inTurn holds the artists this pass reaches in lookup order whatever the
	// extras take.
	inTurn map[uint]struct{}
}

func newMBLookupQueue(order []mbArtistRow, places, maxExtras int) *mbLookupQueue {
	q := &mbLookupQueue{
		order: order, places: places, extrasLeft: maxExtras,
		taken:  make(map[uint]struct{}, places),
		byID:   make(map[uint]mbArtistRow, len(order)),
		inTurn: make(map[uint]struct{}, places),
	}
	// With a place for every artist, all of them come in turn.
	inTurn := places
	if places < len(order) {
		inTurn -= maxExtras
	}
	for i, a := range order {
		q.byID[a.ID] = a
		if i < inTurn {
			q.inTurn[a.ID] = struct{}{}
		}
	}
	return q
}

// addExtra asks for artistID to be looked up in this pass. It does nothing for
// an artist already taken, reached in turn anyway, or without a MusicBrainz id.
func (q *mbLookupQueue) addExtra(artistID uint) {
	_, taken := q.taken[artistID]
	_, inTurn := q.inTurn[artistID]
	row, eligible := q.byID[artistID]
	if taken || inTurn || !eligible {
		return
	}
	q.extras = append(q.extras, row)
}

// pop returns the next artist and whether it is an extra; ok is false once
// every place is used or every artist was taken.
func (q *mbLookupQueue) pop() (row mbArtistRow, extra, ok bool) {
	if q.places == 0 {
		return mbArtistRow{}, false, false
	}
	for q.extrasLeft > 0 && len(q.extras) > 0 {
		row, q.extras = q.extras[0], q.extras[1:]
		if q.take(row) {
			q.extrasLeft--
			return row, true, true
		}
	}
	for q.next < len(q.order) {
		row = q.order[q.next]
		q.next++
		if q.take(row) {
			return row, false, true
		}
	}
	return mbArtistRow{}, false, false
}

func (q *mbLookupQueue) take(row mbArtistRow) bool {
	if _, taken := q.taken[row.ID]; taken {
		return false
	}
	q.taken[row.ID] = struct{}{}
	q.places--
	return true
}
