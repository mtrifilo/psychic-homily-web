package main

import (
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/internal/services/mbtool"
)

// loadOurs reads our side from one state of the database.
func loadOurs(database *gorm.DB) (out albums.Ours, err error) {
	err = mbtool.ReadOnlySnapshot(database, func(tx *gorm.DB) error {
		out, err = albums.ReadOurs(tx)
		return err
	})
	return out, err
}
