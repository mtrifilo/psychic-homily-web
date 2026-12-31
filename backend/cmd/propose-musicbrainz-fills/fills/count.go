package fills

// Count gives the counts of a report.
func Count(entries []Entry, leftOut []LeftOut) Counts {
	newGroup := func() Group {
		g := Group{ByKind: map[string]int{}, NotCompared: map[string]int{}, Links: map[string]map[Status]int{}, Places: map[Status]int{}}
		for _, field := range LinkFields {
			g.Links[field] = map[Status]int{}
		}
		return g
	}
	c := Counts{WithUpcomingShow: newGroup(), Others: newGroup(), LeftOut: map[string]int{SharedID: 0, UnknownID: 0, MergedID: 0}, LeftOutUpcoming: map[string]int{}}
	for _, l := range leftOut {
		c.LeftOut[l.Reason]++
		if l.NextShow != nil {
			c.LeftOutUpcoming[l.Reason]++
		}
	}
	for _, e := range entries {
		g := &c.Others
		if e.NextShow != nil {
			g = &c.WithUpcomingShow
		}
		g.Artists++
		if e.HasProposal() {
			g.WithProposal++
		}
		if e.MusicBrainz.NameDiffers {
			g.NameDiffers++
		}
		if len(e.Contradictions) > 0 {
			g.Contradicted++
		}
		for _, contradiction := range e.Contradictions {
			g.ByKind[contradiction.Kind]++
		}
		for _, field := range e.NotCompared {
			g.NotCompared[field]++
		}
		for _, l := range e.Links {
			g.Links[l.Field][l.Status]++
		}
		g.Places[e.Place.Status]++
		if e.OurPlace == "" {
			g.PlacesEmpty++
		}
		if e.Place.Status != Proposed {
			continue
		}
		switch {
		case e.Place.City != "":
			g.PlaceCities++
		case e.Place.State != "":
			g.PlaceStateOnly++
		default:
			g.PlaceCountryOnly++
		}
		if e.Place.BeganElsewhere {
			g.PlaceBeganElsewhere++
		}
		if e.Place.Birthplace {
			g.PlaceBirthplaces++
		}
	}
	return c
}
