package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbadapter"
	"psychic-homily-backend/internal/services/mbdump"
)

// runFromDump plans the links from an unpacked MusicBrainz download and, with
// --confirm, writes exactly the plan --expect-plan names, in one transaction.
//
// Beside where the links come from it differs from a run against MusicBrainz in
// this: a link a person made is not written at all, the artists' last answers
// are not recorded, and a plan that removes more than
// MBArtistLinkPlan.RemovalLimit is refused without --allow-many-removals.
//
// It also finds one link more: the one between two artists who both hold an
// old, merged id. MusicBrainz's answers name only current ids, so a full run
// against it does not find that link and removes it again.
//
// An artist whose id the download does not have blocks every removal of the
// run, as a "not found" from MusicBrainz does.
func runFromDump(ctx context.Context, database *gorm.DB, target string, opts options, w io.Writer) error {
	if err := opts.validate(); err != nil {
		return err
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return err
	}
	identity, err := databaseIdentity(database)
	if err != nil {
		return err
	}
	target += ", " + identity
	mode := "DRY RUN"
	if opts.confirm {
		mode = "LIVE"
	}
	say(w, "=== Artist Member / Side-Project Edges from a MusicBrainz download (%s) ===\n", mode)
	say(w, "Target: %s\nDownload: %s, exported %s\n\n", target, opts.dumpDir, dump.ExportedAt.UTC().Format(time.RFC3339))

	err = catalog.NewArtistRelationshipService(database).ReviewMusicBrainzArtistLinks(ctx, catalog.MBArtistLinkReview{
		Load: func(ctx context.Context, mbids []string) (catalog.MBArtistRelsLookups, error) {
			links, err := dump.LoadArtistLinks(ctx, mbids)
			if err != nil {
				return nil, err
			}
			say(w, "Rows read:")
			for _, t := range links.Rows {
				say(w, "  %s %d", t.Table, t.Rows)
			}
			say(w, "\n\n")
			return mbadapter.NewDumpArtistRels(links), nil
		},
		Apply: opts.confirm,
		Review: func(plan catalog.MBArtistLinkPlan) error {
			digest, err := planDigest(target, plan)
			if err != nil {
				return err
			}
			printPlan(w, plan, digest, dump.ExportedAt)
			tooMany := len(plan.Remove) > plan.RemovalLimit()
			if !opts.confirm {
				say(w, "DRY RUN: nothing was written. To apply exactly this plan, re-run with\n  --confirm --expect-plan %s", digest)
				if tooMany {
					say(w, " --allow-many-removals")
				}
				say(w, "\n")
				return nil
			}
			if digest != opts.expectPlan {
				return fmt.Errorf("the plan is now %s, not the reviewed %s", digest, opts.expectPlan)
			}
			if tooMany && !opts.allowManyRemovals {
				return fmt.Errorf("the plan removes %d of %d stored links, over the limit of %d; --allow-many-removals accepts that",
					len(plan.Remove), plan.StoredComputed, plan.RemovalLimit())
			}
			return nil
		},
	})
	switch {
	case errors.Is(err, catalog.ErrMBArtistLinksCommitUnknown):
		return fmt.Errorf("%w (a dry run shows which)", err)
	case err != nil && opts.confirm:
		return fmt.Errorf("not applied, nothing was written: %w", err)
	case err != nil:
		return err
	}
	if opts.confirm {
		say(w, "LIVE: committed.\n")
	}
	return nil
}

// planDigest names the writes of a plan against one database: the counts, then
// a hash of every link written or removed. A plan reviewed on one database
// cannot authorize writes on another.
func planDigest(target string, p catalog.MBArtistLinkPlan) (string, error) {
	doc, err := json.Marshal(struct {
		Target               string
		Add, Refresh, Remove []catalog.MBArtistLink
	}{target, p.Add, p.Refresh, p.Remove})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(doc)
	return fmt.Sprintf("add%d-refresh%d-remove%d-%s", len(p.Add), len(p.Refresh), len(p.Remove), hex.EncodeToString(sum[:8])), nil
}

func printPlan(w io.Writer, p catalog.MBArtistLinkPlan, digest string, exportedAt time.Time) {
	say(w, "Artists with a MusicBrainz id: %d\nStored computed links:         %d\n\n", p.ArtistsWithID, p.StoredComputed)
	printLinks(w, "Links to add", p.Add, exportedAt)
	printLinks(w, "Links to refresh: the stored evidence, score or source record is out of date", p.Refresh, exportedAt)
	printLinks(w, "Links to remove", p.Remove, exportedAt)
	if len(p.NotFound) > 0 {
		say(w, "Artists whose MusicBrainz id the download does not have: %d. While there are any, no link is removed.\n", len(p.NotFound))
		for _, a := range p.NotFound {
			say(w, "  artist %d  %s  %s\n", a.ID, clean(a.Name), clean(a.MusicBrainzArtistID))
		}
		say(w, "\n")
		printLinks(w, "Links the download does not give, kept for that reason", p.Held, exportedAt)
	}
	if len(p.Kept) > 0 {
		printLinks(w, "Links the download does not give, kept because a person or another source has them", p.Kept, exportedAt)
	}
	say(w, "Removals: %d, limit without --allow-many-removals: %d\nPlan digest: %s\n\n", len(p.Remove), p.RemovalLimit(), digest)
}

// printLinks marks what was learned after the download was made: the download
// cannot know it, so the plan may undo something newer than itself.
func printLinks(w io.Writer, title string, links []catalog.MBArtistLink, exportedAt time.Time) {
	say(w, "%s: %d\n", title, len(links))
	for _, l := range links {
		note := ""
		switch {
		case l.Ended:
			note = "  (ended)"
		case l.StoredEnded:
			note = "  (stored as ended, will be current)"
		}
		if l.StoredAt.After(exportedAt) {
			note += "  STORED AFTER THIS DOWNLOAD WAS MADE, on " + l.StoredAt.UTC().Format(time.DateOnly)
		}
		if l.AnsweredAt.After(exportedAt) {
			note += "  MUSICBRAINZ ANSWERED WITHOUT THIS LINK AFTER THIS DOWNLOAD WAS MADE, on " + l.AnsweredAt.UTC().Format(time.DateOnly)
		}
		say(w, "  %-12s  %s (%d) / %s (%d)%s\n", l.Type, clean(l.SourceArtistName), l.SourceArtistID, clean(l.TargetArtistName), l.TargetArtistID, note)
	}
	say(w, "\n")
}

// databaseIdentity names the connected database as the server reports it, so a
// dump restored into a new cluster or database behind the same address counts
// as another database. A restored disk snapshot or base backup keeps both
// identifiers and does not. The cluster's is "unknown" to a role that may not
// read it.
func databaseIdentity(database *gorm.DB) (string, error) {
	var oid string
	if err := database.Raw(`SELECT oid::text FROM pg_database WHERE datname = current_database()`).Scan(&oid).Error; err != nil {
		return "", fmt.Errorf("read the database's oid: %w", err)
	}
	var cluster string
	if err := database.Raw(`SELECT system_identifier::text FROM pg_control_system()`).Scan(&cluster).Error; err != nil || cluster == "" {
		cluster = "unknown"
	}
	return fmt.Sprintf("oid %s, cluster %s", oid, cluster), nil
}

// clean drops characters that could rewrite or reorder the report a person
// reads before confirming.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s)
}

func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
