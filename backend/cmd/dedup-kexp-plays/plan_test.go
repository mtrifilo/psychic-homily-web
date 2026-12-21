package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validPlan() planFile {
	return planFile{
		Command: planCommand, FormatVersion: planFormatVersion,
		Plays: []plannedPlay{{
			StationID: 1, ProviderPlayID: "p", Rule: ruleFiling,
			Kept: rowRef{RowID: 1, EpisodeID: 10}, Removed: []rowRef{{RowID: 2, EpisodeID: 20}},
			MatchMove: &matchMove{Artist: &artistMove{FromRowID: 2, ArtistID: 3, MatchState: "matched"}},
		}},
	}
}

func TestValidatePlan(t *testing.T) {
	p := validPlan()
	require.NoError(t, validatePlan(&p))
	tests := []struct {
		name   string
		mutate func(*planFile)
	}{
		{"wrong command", func(p *planFile) { p.Command = "other" }},
		{"wrong format", func(p *planFile) { p.FormatVersion = 2 }},
		{"no removed row", func(p *planFile) { p.Plays[0].Removed = nil }},
		{"kept row also removed", func(p *planFile) { p.Plays[0].Removed[0].RowID = 1 }},
		{"two rows under one episode", func(p *planFile) { p.Plays[0].Removed[0].EpisodeID = 10 }},
		{"blank play id", func(p *planFile) { p.Plays[0].ProviderPlayID = " " }},
		{"unknown rule", func(p *planFile) { p.Plays[0].Rule = "guess" }},
		{"row in two plays", func(p *planFile) {
			p.Plays = append(p.Plays, plannedPlay{StationID: 1, ProviderPlayID: "q", Rule: ruleClock, Kept: rowRef{RowID: 3, EpisodeID: 10}, Removed: []rowRef{{RowID: 2, EpisodeID: 20}}})
		}},
		{"play listed twice", func(p *planFile) {
			p.Plays = append(p.Plays, plannedPlay{StationID: 1, ProviderPlayID: "p", Rule: ruleClock, Kept: rowRef{RowID: 3, EpisodeID: 10}, Removed: []rowRef{{RowID: 4, EpisodeID: 20}}})
		}},
		{"move from the kept row", func(p *planFile) { p.Plays[0].MatchMove.Artist.FromRowID = 1 }},
		{"unknown match_state", func(p *planFile) { p.Plays[0].MatchMove.Artist.MatchState = "maybe" }},
		{"unknown release source", func(p *planFile) {
			p.Plays[0].MatchMove.Release = &releaseMove{FromRowID: 2, ReleaseID: 4, LinkSource: sptr("guess")}
		}},
		{"unknown MusicBrainz column", func(p *planFile) {
			p.Plays[0].MatchMove.MBFills = []mbFill{{Column: "dedup_key", Value: "x", FromRowID: 2}}
		}},
		{"empty move", func(p *planFile) { p.Plays[0].MatchMove = &matchMove{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validPlan()
			tt.mutate(&p)
			assert.Error(t, validatePlan(&p))
		})
	}
}

func TestReadPlanFile_RejectsUnknownFieldsAndTrailingData(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	require.NoError(t, writePlanFile(good, validPlan()))
	_, err := readPlanFile(good)
	require.NoError(t, err)
	assert.Error(t, writePlanFile(good, validPlan()), "an existing plan file is never overwritten")

	raw, err := os.ReadFile(good)
	require.NoError(t, err)
	trailing := filepath.Join(dir, "trailing.json")
	require.NoError(t, os.WriteFile(trailing, append(raw, []byte("{}")...), 0o644))
	_, err = readPlanFile(trailing)
	assert.Error(t, err)

	unknown := filepath.Join(dir, "unknown.json")
	require.NoError(t, os.WriteFile(unknown, []byte(`{"command":"dedup-kexp-plays","format_version":1,"delete_everything":true}`), 0o644))
	_, err = readPlanFile(unknown)
	assert.Error(t, err)
}
