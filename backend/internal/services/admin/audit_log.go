package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/logger"
	adminm "psychic-homily-backend/internal/models/admin"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// auditWriteTimeout bounds a single audit INSERT.
//
// These run on shared.SubmitAuditWrite's fixed worker pool, so a write with no
// deadline does not merely wait: it occupies one of the workers for as long as
// the database makes it wait, and enough of them occupy all of them. Losing the
// pool that way drops audit writes for the rest of the process lifetime, which
// is worse than losing the one write that timed out.
const auditWriteTimeout = 10 * time.Second

// AuditLogService handles audit log business logic
type AuditLogService struct {
	db *gorm.DB
}

// NewAuditLogService creates a new audit log service
func NewAuditLogService(database *gorm.DB) *AuditLogService {
	if database == nil {
		database = db.GetDB()
	}
	return &AuditLogService{
		db: database,
	}
}

// LogAction records an admin action in the audit log.
// Errors are logged but not returned — audit logging should not fail the parent operation.
func (s *AuditLogService) LogAction(actorID uint, action string, entityType string, entityID uint, metadata map[string]interface{}) {
	if s.db == nil {
		logger.Default().Error("audit_log_failed", "error", "database not initialized")
		return
	}

	log := adminm.AuditLog{
		ActorID:    &actorID,
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		CreatedAt:  time.Now().UTC(),
	}

	if metadata != nil {
		metadataJSON, err := json.Marshal(metadata)
		if err != nil {
			logger.Default().Error("audit_log_metadata_marshal_failed",
				"error", err.Error(),
				"action", action,
				"entity_type", entityType,
				"entity_id", entityID,
			)
		} else {
			raw := json.RawMessage(metadataJSON)
			log.Metadata = &raw
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), auditWriteTimeout)
	defer cancel()

	if err := s.db.WithContext(ctx).Create(&log).Error; err != nil {
		logger.Default().Error("audit_log_create_failed",
			"error", err.Error(),
			"action", action,
			"entity_type", entityType,
			"entity_id", entityID,
			"actor_id", actorID,
		)
	}
}

// LogEntityEdit records a direct content-edit on a knowledge-graph entity in
// entity_edit_audit_logs. Edit events were split out of audit_logs in
// PSY-618 so the contributor activity feed (which already reads
// pending_entity_edits) stops dual-rendering trusted-user direct-edits, and
// stats counters can read a single source of truth.
//
// Errors are logged but not returned — audit logging should not fail the
// parent operation.
func (s *AuditLogService) LogEntityEdit(actorID uint, entityType string, entityID uint, metadata map[string]interface{}) {
	if s.db == nil {
		logger.Default().Error("entity_edit_audit_log_failed", "error", "database not initialized")
		return
	}

	log := adminm.EntityEditAuditLog{
		ActorID:    &actorID,
		EntityType: entityType,
		EntityID:   entityID,
		CreatedAt:  time.Now().UTC(),
	}

	if metadata != nil {
		metadataJSON, err := json.Marshal(metadata)
		if err != nil {
			logger.Default().Error("entity_edit_audit_log_metadata_marshal_failed",
				"error", err.Error(),
				"entity_type", entityType,
				"entity_id", entityID,
			)
		} else {
			raw := json.RawMessage(metadataJSON)
			log.Metadata = &raw
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), auditWriteTimeout)
	defer cancel()

	if err := s.db.WithContext(ctx).Create(&log).Error; err != nil {
		logger.Default().Error("entity_edit_audit_log_create_failed",
			"error", err.Error(),
			"entity_type", entityType,
			"entity_id", entityID,
			"actor_id", actorID,
		)
	}
}

// GetAuditLogs returns paginated audit log entries with optional filters
func (s *AuditLogService) GetAuditLogs(limit, offset int, filters contracts.AuditLogFilters) ([]*contracts.AuditLogResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	query := s.db.Model(&adminm.AuditLog{})

	if filters.EntityType != "" {
		query = query.Where("entity_type = ?", filters.EntityType)
	}
	if filters.Action != "" {
		query = query.Where("action = ?", filters.Action)
	}
	if filters.ActorID != nil {
		query = query.Where("actor_id = ?", *filters.ActorID)
	}

	// Get total count
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count audit logs: %w", err)
	}

	// Get logs with actor preloaded
	var logs []adminm.AuditLog
	err := query.Preload("Actor").
		Order("created_at DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&logs).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get audit logs: %w", err)
	}

	// Build responses
	responses := make([]*contracts.AuditLogResponse, len(logs))
	for i, log := range logs {
		responses[i] = s.buildResponse(&log)
	}

	return responses, total, nil
}

func (s *AuditLogService) buildResponse(log *adminm.AuditLog) *contracts.AuditLogResponse {
	resp := &contracts.AuditLogResponse{
		ID:         log.ID,
		ActorID:    log.ActorID,
		Action:     log.Action,
		EntityType: log.EntityType,
		EntityID:   log.EntityID,
		CreatedAt:  log.CreatedAt,
	}

	if log.Actor != nil {
		if log.Actor.Email != nil {
			resp.ActorEmail = *log.Actor.Email
		}
		resp.ActorName = shared.ResolveUserName(log.Actor)
		resp.ActorUsername = shared.ResolveUserUsername(log.Actor)
	}

	if log.Metadata != nil {
		var metadata map[string]interface{}
		if err := json.Unmarshal(*log.Metadata, &metadata); err == nil {
			resp.Metadata = metadata
		}
	}

	return resp
}
