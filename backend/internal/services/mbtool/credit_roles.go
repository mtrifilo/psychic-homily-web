package mbtool

import (
	"strings"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
)

// joinKind says what the text between two names of a credit makes of the second.
type joinKind int

const (
	// joinUnclear is any text that is in none of the lists.
	joinUnclear joinKind = iota
	// joinEqual joins equals.
	joinEqual
	// joinGuest makes everybody after it a guest.
	joinGuest
	// joinUnconfirmed looks like one that joins equals, but is not part of the
	// decided rule. It gives no credit until it is.
	joinUnconfirmed
)

// joinKinds is a product decision, by the form joinWord gives, and not a guess
// to extend: a word that is not here is for a person to read.
var joinKinds = map[string]joinKind{
	"&": joinEqual, ",": joinEqual, "/": joinEqual, "and": joinEqual, "vs.": joinEqual,
	"x": joinEqual, "×": joinEqual, "+": joinEqual, "meets": joinEqual,
	"feat.": joinGuest, "featuring": joinGuest, "ft.": joinGuest,
	"|": joinUnconfirmed, ";": joinUnconfirmed,
}

// joinWord is a join phrase in lower case, without the space around it and with
// single spaces inside.
func joinWord(phrase string) string {
	return strings.ToLower(strings.Join(strings.Fields(phrase), " "))
}

// JoinsNames reports whether text can stand between two names, whatever roles it
// gives them. That is wider than joinKinds: it gives nobody a role.
func JoinsNames(text string) bool {
	word := joinWord(text)
	switch word {
	case "with", ", and", ", &", "vs", "feat", "ft":
		return true
	}
	return joinKinds[word] != joinUnclear
}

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
	// Roles has one entry for each name. It is nil when a word of the credit is
	// not joinEqual or joinGuest: then the credit gives nobody a role, since one
	// such word can change what the names around it mean.
	Roles []CreditRole
	// RolesIfConfirmed are the roles if the joinUnconfirmed words of the credit
	// joined equals. It is nil when Roles is not, and when a word is unclear.
	RolesIfConfirmed []CreditRole
	// HeldWord is the first unclear word, or else the first unconfirmed one, and
	// is empty when Roles is set.
	HeldWord string
}

// ReadCredit gives each artist of a credit a role. Text after the last name is
// a joining word without a second name, and makes the credit unclear.
func ReadCredit(credits []mbdump.CreditedArtist) CreditReading {
	roles := make([]CreditRole, len(credits))
	guest, unconfirmed := "", ""
	before := ""
	for i, c := range credits {
		word, last := joinWord(c.JoinPhrase), i == len(credits)-1
		switch {
		case guest != "":
			roles[i] = CreditRole{Role: catalogm.ArtistReleaseRoleFeatured, Word: guest}
		case i == 0:
			roles[i] = CreditRole{Role: catalogm.ArtistReleaseRoleMain, Word: word}
		default:
			roles[i] = CreditRole{Role: catalogm.ArtistReleaseRoleMain, Word: before}
		}
		if last && word == "" {
			break
		}
		kind := joinKinds[word]
		switch {
		case last || kind == joinUnclear:
			return CreditReading{HeldWord: word}
		case kind == joinGuest && guest == "":
			guest = word
		case kind == joinUnconfirmed && unconfirmed == "":
			unconfirmed = word
		}
		before = word
	}
	if unconfirmed != "" {
		return CreditReading{RolesIfConfirmed: roles, HeldWord: unconfirmed}
	}
	return CreditReading{Roles: roles}
}
