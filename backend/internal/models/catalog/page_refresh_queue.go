package catalog

import "time"

// Page refresh fact entity types: which table a fact's entity_id points at. The
// table's CHECK constraint admits exactly these. A user fact says the account
// was closed or reopened.
const (
	PageRefreshEntityRelease = "release"
	PageRefreshEntityArtist  = "artist"
	PageRefreshEntityLabel   = "label"
	PageRefreshEntityUser    = "user"
)

// Page refresh queue status values, image_enrich_queue's vocabulary:
// pending, then processing once claimed, then done, or back to pending for a
// retry and failed once attempts reach max_attempts.
const (
	PageRefreshStatusPending    = "pending"
	PageRefreshStatusProcessing = "processing"
	PageRefreshStatusDone       = "done"
	PageRefreshStatusFailed     = "failed"
)

// PageRefreshQueueItem is one fact that a catalog entity changed, written by
// a database trigger on a table a cached public page reads (see the
// page_refresh_queue migrations for which tables and which changes). It names
// the entity and, when the change retired a slug, the slug its pages were
// served at; it never names a page.
//
// Facts repeat: the table has no unique key on the entity, so a reader
// deduplicates what it claims. A fact may name an entity that no longer
// exists, because a delete is itself a change to deliver.
type PageRefreshQueueItem struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	EntityType  string    `json:"entity_type" gorm:"column:entity_type;not null"`
	EntityID    uint      `json:"entity_id" gorm:"column:entity_id;not null"`
	FormerSlug  *string   `json:"former_slug" gorm:"column:former_slug"`
	Status      string    `json:"status" gorm:"column:status;not null;default:'pending'"`
	Attempts    int       `json:"attempts" gorm:"column:attempts;not null;default:0"`
	MaxAttempts int       `json:"max_attempts" gorm:"column:max_attempts;not null;default:3"`
	LastError   *string   `json:"last_error" gorm:"column:last_error"`
	CreatedAt   time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"not null"`
}

func (PageRefreshQueueItem) TableName() string { return "page_refresh_queue" }

// QueueRowID implements shared.QueueRow so the shared job-queue mechanics can
// address this table's rows.
func (i PageRefreshQueueItem) QueueRowID() uint { return i.ID }
