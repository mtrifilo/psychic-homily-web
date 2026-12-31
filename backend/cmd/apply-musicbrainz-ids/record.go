package main

import (
	"fmt"
	"strings"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/utils"
)

// checkSaved refuses changes that this command cannot have saved.
func checkSaved(changes []change) error {
	artists, ids := map[uint]bool{}, map[string]bool{}
	for _, c := range changes {
		if c.ArtistID == 0 || c.After == nil || !utils.IsValidMBID(*c.After) || *c.After != mbdump.IDKey(*c.After) {
			return fmt.Errorf("artist %d has no well-formed saved id", c.ArtistID)
		}
		if c.Before != nil && strings.TrimSpace(*c.Before) != "" {
			return fmt.Errorf("artist %d had an id before the save", c.ArtistID)
		}
		if artists[c.ArtistID] || ids[*c.After] {
			return fmt.Errorf("artist %d or its id is there twice", c.ArtistID)
		}
		artists[c.ArtistID], ids[*c.After] = true, true
	}
	return nil
}
