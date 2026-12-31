package shared

import (
	"fmt"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// BatchLoadShowTextActs reads the text-only names on every given show's bill,
// keyed by show id and in stored bill order. A show with none has no key.
func BatchLoadShowTextActs(db *gorm.DB, showIDs []uint) (map[uint][]catalogm.ShowTextAct, error) {
	if len(showIDs) == 0 {
		return nil, nil
	}
	var rows []catalogm.ShowTextAct
	if err := db.Where("show_id IN ?", showIDs).
		Order("show_id ASC, position ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch text acts: %w", err)
	}
	byShow := make(map[uint][]catalogm.ShowTextAct)
	for _, row := range rows {
		byShow[row.ShowID] = append(byShow[row.ShowID], row)
	}
	return byShow, nil
}

// AddTextOnlyBills gives each given show that has no names in names the
// text-only names on its bill, in bill order. names holds artists' names by show
// id. A show with an artist keeps those alone: it is named by its artists, in an
// alert or a calendar as on a chart, and its page shows the whole bill.
func AddTextOnlyBills(db *gorm.DB, names map[uint][]string, showIDs []uint) error {
	var unnamed []uint
	for _, id := range showIDs {
		if len(names[id]) == 0 {
			unnamed = append(unnamed, id)
		}
	}
	byShow, err := BatchLoadShowTextActs(db, unnamed)
	if err != nil {
		return err
	}
	for id, acts := range byShow {
		for _, act := range acts {
			names[id] = append(names[id], act.ActName)
		}
	}
	return nil
}

// PlaceShowTextActs resolves the bill positions of text acts, given in bill
// order, beside artistCount artists. Each act keeps its position when the bill
// reaches that far and no earlier text act holds it; otherwise it moves to the
// nearest free place. The result ascends strictly, so inserting each act at its
// position, in order, into the ordered artists builds the whole bill.
//
// It mutates and returns acts.
func PlaceShowTextActs(acts []catalogm.ShowTextAct, artistCount int) []catalogm.ShowTextAct {
	next := 0
	for i := range acts {
		acts[i].Position = min(max(acts[i].Position, next), artistCount+i)
		next = acts[i].Position + 1
	}
	return acts
}

// ShowTextActResponses is the API form of a show's text acts, given in bill
// order beside artistCount artists. Never nil, so a bill without any serializes
// as [].
func ShowTextActResponses(acts []catalogm.ShowTextAct, artistCount int) []contracts.ShowTextActResponse {
	responses := make([]contracts.ShowTextActResponse, len(acts))
	// Read before PlaceShowTextActs overwrites the stored positions.
	for i, act := range acts {
		responses[i].StatedPosition = act.StatedPosition()
	}
	for i, act := range PlaceShowTextActs(acts, artistCount) {
		responses[i].Name = act.ActName
		responses[i].Kind = act.ActKind
		responses[i].Position = act.Position
	}
	return responses
}
