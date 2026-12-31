package mbtool

import (
	"strings"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
)

// JoinKind says what the text between two names of a credit makes of the second.
type JoinKind int

const (
	// JoinUnclear is any text that is in none of the lists.
	JoinUnclear JoinKind = iota
	// JoinEqual joins equals.
	JoinEqual
	// JoinGuest makes everybody after it a guest.
	JoinGuest
	// JoinUnconfirmed looks like one that joins equals, but is not part of the
	// decided rule. It gives no credit until it is.
	JoinUnconfirmed
)

// joinKinds is a product decision, by the form JoinWord gives, and not a guess
// to extend: a word that is not here is for a person to read.
var joinKinds = map[string]JoinKind{
	"&": JoinEqual, ",": JoinEqual, "/": JoinEqual, "and": JoinEqual, "vs.": JoinEqual,
	"x": JoinEqual, "×": JoinEqual, "+": JoinEqual, "meets": JoinEqual,
	"feat.": JoinGuest, "featuring": JoinGuest, "ft.": JoinGuest,
	"|": JoinUnconfirmed, ";": JoinUnconfirmed,
}

// JoinWord is a join phrase in lower case, without the space around it and with
// single spaces inside.
func JoinWord(phrase string) string {
	return strings.ToLower(strings.Join(strings.Fields(phrase), " "))
}

// KindOfJoin reads a word as JoinWord gives it.
func KindOfJoin(word string) JoinKind { return joinKinds[word] }

// CreditRole is what a credit says of one of its artists.
type CreditRole struct {
	Role catalogm.ArtistReleaseRole
	// Word is the joining word that decides the role: for a guest the guest word
	// before the name, for anybody else the word before it, and for the first name
	// the word after it. It is empty for the only name.
	Word string
}

// CreditReading is a credit read by the joining words.
type CreditReading struct {
	// Roles has one entry for each name, and is nil when Unclear is set.
	Roles []CreditRole
	// Unclear is set when a joining word is unclear: then the credit gives nobody
	// a role, since one unclear word can change what the names around it mean.
	Unclear     bool
	UnclearWord string
	// Unconfirmed is the first JoinUnconfirmed word, if any. Roles then reads it
	// as joining equals.
	Unconfirmed string
}

// ReadCredit gives each artist of a credit a role. Text after the last name is
// a joining word without a second name, and makes the credit unclear.
func ReadCredit(credits []mbdump.CreditedArtist) CreditReading {
	var r CreditReading
	guest := ""
	for i, c := range credits {
		word, last := JoinWord(c.JoinPhrase), i == len(credits)-1
		role := CreditRole{Role: catalogm.ArtistReleaseRoleMain, Word: word}
		switch {
		case guest != "":
			role = CreditRole{Role: catalogm.ArtistReleaseRoleFeatured, Word: guest}
		case i > 0:
			role.Word = JoinWord(credits[i-1].JoinPhrase)
		}
		r.Roles = append(r.Roles, role)
		if last && word == "" {
			break
		}
		kind := KindOfJoin(word)
		switch {
		case last || kind == JoinUnclear:
			return CreditReading{Unclear: true, UnclearWord: word}
		case kind == JoinGuest && guest == "":
			guest = word
		case kind == JoinUnconfirmed && r.Unconfirmed == "":
			r.Unconfirmed = word
		}
	}
	return r
}
