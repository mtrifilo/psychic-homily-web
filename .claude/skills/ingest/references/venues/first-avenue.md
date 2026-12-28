# First Avenue (MN)

**Calendar:** `https://first-avenue.com/shows/`

## Source

**Scripted: kind `first-avenue-shows`** for First Avenue, 7th Street Entry, Fine Line, Turf Club, Palace Theatre, Amsterdam Bar & Hall, Surly Brewing Festival Field, The Cedar Cultural Center, The Fitzgerald Theater and icehouse MPLS; Armory and State Theatre are `wordpress-html`, which no script reads: this calendar lists only some of their shows, so one missing here is not cancelled. WordPress, server-rendered: plain `curl`, no browser.

Rechecked 2026-12-26: the January 2027 page answered 200 and its heading and cards agree (62 shows).

## Pages

GET `?start_date=YYYYMM01`, one month at a time

## Rooms

First Avenue / 7th St Entry / Fine Line / The Cedar Cultural Center / Orpheum Theatre / Surly Brewing Festival Field / Armory / State Theatre / icehouse MPLS → **Minneapolis, MN**; Turf Club / Palace Theatre / The Fitzgerald Theater / Amsterdam Bar & Hall / Grand Casino Arena → **St. Paul, MN**

## Reading the events

Card `.show_list_item`; headliner `.show_name h4`, tour title `.show_name h6`, supports `.show_name h5` (names are the text-nodes between `<em>` connectors), venue `.venue_name`, date `.date .month`+`.day`.

**Note the abbreviated name "7th St Entry" dedups to the existing "7th Street Entry".** List view has no per-show price/age.

## Door and music times

- **The source states:** nothing, the list view carries no time on any card
- **Emit:** neither
