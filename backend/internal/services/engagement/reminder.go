package engagement

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// Default reminder check interval (30 minutes)
const DefaultReminderInterval = 30 * time.Minute

// reminderRow holds the result of the reminder query
type reminderRow struct {
	UserID    uint
	ShowID    uint
	Email     string
	ShowTitle string
	ShowSlug  string
	EventDate time.Time
	State     *string // show state — fallback for venue-local rendering (PSY-996)
}

// ReminderService sends email reminders for saved shows ~24h before the event
type ReminderService struct {
	db           *gorm.DB
	emailService contracts.EmailServiceInterface
	interval     time.Duration
	stopCh       chan struct{}
	wg           sync.WaitGroup
	logger       *slog.Logger
	frontendURL  string
	// backendURL is this backend's public origin, which serves the unsubscribe
	// address.
	backendURL string
	jwtSecret  string
}

// NewReminderService creates a new reminder service
func NewReminderService(database *gorm.DB, emailService contracts.EmailServiceInterface, cfg *config.Config) *ReminderService {
	if database == nil {
		database = db.GetDB()
	}

	interval := DefaultReminderInterval

	if envInterval := os.Getenv("REMINDER_INTERVAL_MINUTES"); envInterval != "" {
		if minutes, err := strconv.Atoi(envInterval); err == nil && minutes > 0 {
			interval = time.Duration(minutes) * time.Minute
		}
	}

	return &ReminderService{
		db:           database,
		emailService: emailService,
		interval:     interval,
		stopCh:       make(chan struct{}),
		logger:       slog.Default(),
		frontendURL:  cfg.Email.FrontendURL,
		backendURL:   cfg.BackendOrigin(),
		jwtSecret:    cfg.JWT.SecretKey,
	}
}

// Start begins the background reminder job
func (s *ReminderService) Start(ctx context.Context) {
	s.wg.Add(1)
	go s.run(ctx)
	s.logger.Info("show reminder service started",
		"interval_minutes", s.interval.Minutes(),
	)
}

// Stop gracefully stops the reminder service
func (s *ReminderService) Stop() {
	close(s.stopCh)
	s.wg.Wait()
	s.logger.Info("show reminder service stopped")
}

// run is the main loop for the reminder service.
func (s *ReminderService) run(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      "reminder",
		Interval:  s.interval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
	}, func(_ context.Context) {
		s.runReminderCycle()
	})
}

// runReminderCycle finds shows happening in ~24h and sends reminders
func (s *ReminderService) runReminderCycle() {
	s.logger.Info("starting show reminder cycle")

	now := time.Now()
	windowStart := now.Add(23 * time.Hour)
	windowEnd := now.Add(25 * time.Hour)

	// Query users with saved shows in the reminder window
	var rows []reminderRow
	err := s.db.Raw(`
		SELECT
			ub.user_id,
			ub.entity_id AS show_id,
			u.email,
			s.title AS show_title,
			COALESCE(s.slug, CAST(s.id AS TEXT)) AS show_slug,
			s.event_date,
			s.state
		FROM user_bookmarks ub
		JOIN shows s ON s.id = ub.entity_id
		JOIN users u ON u.id = ub.user_id
		JOIN user_preferences up ON up.user_id = ub.user_id
		WHERE ub.entity_type = 'show'
			AND ub.action = 'save'
			AND s.event_date BETWEEN ? AND ?
			AND `+shared.PublicShowPredicateSQL("s")+`
			AND s.is_cancelled = false
			AND up.show_reminders = true
			AND `+authm.LiveAccountSQL("u")+`
			AND u.email IS NOT NULL
			AND ub.reminder_sent_at IS NULL
	`, windowStart, windowEnd).Scan(&rows).Error
	if err != nil {
		s.logger.Error("failed to query reminder candidates", "error", err)
		return
	}

	if len(rows) == 0 {
		s.logger.Info("no show reminders to send")
		return
	}

	s.logger.Info("found shows to send reminders for", "count", len(rows))

	// Collect venue names + the first venue's timezone for each show.
	type venueInfo struct {
		names    []string
		timezone *string
		state    string
	}
	venueCache := make(map[uint]venueInfo)

	sentCount := 0
	errorCount := 0

	for _, row := range rows {
		// Asked again for each email: a cycle sends one email at a time, and a
		// show can be hidden after the query kept it. Its reminder stays due.
		public, err := shared.VisibleShowIDs(s.db, []uint{row.ShowID}, contracts.ShowViewer{})
		if err != nil {
			s.logger.Error("failed to check reminder show", "show_id", row.ShowID, "error", err)
			errorCount++
			continue
		}
		if !public[row.ShowID] {
			continue
		}

		// Fetch venues if not cached
		if _, ok := venueCache[row.ShowID]; !ok {
			type vRow struct {
				Name     string
				Timezone *string
				State    string
			}
			var vRows []vRow
			s.db.Raw(`
				SELECT v.name, v.timezone, v.state FROM venues v
				JOIN show_venues sv ON sv.venue_id = v.id
				WHERE sv.show_id = ?
			`, row.ShowID).Scan(&vRows)
			info := venueInfo{}
			for i, v := range vRows {
				info.names = append(info.names, v.Name)
				if i == 0 {
					info.timezone = v.Timezone
					info.state = v.State
				}
			}
			venueCache[row.ShowID] = info
		}
		info := venueCache[row.ShowID]

		// Render the event time in the venue's local zone (PSY-996): prefer the
		// first venue's timezone, fall back to the venue/show state.
		locState := info.state
		if locState == "" && row.State != nil {
			locState = *row.State
		}
		loc, zoneResolved := shared.EventLocationResolved(info.timezone, locState)
		localizedEvent := contracts.LocalizedEventTime{
			At:           row.EventDate.In(loc),
			ZoneResolved: zoneResolved,
		}

		showURL := fmt.Sprintf("%s/shows/%s", s.frontendURL, row.ShowSlug)
		unsubscribeURL := GenerateScopedUnsubscribeURL(s.backendURL, row.UserID, UnsubscribeScopeShowReminders, s.jwtSecret)

		err = s.emailService.SendShowReminderEmail(
			row.Email,
			row.ShowTitle,
			showURL,
			unsubscribeURL,
			localizedEvent,
			info.names,
		)
		if err != nil {
			s.logger.Error("failed to send show reminder email",
				"user_id", row.UserID,
				"show_id", row.ShowID,
				"error", err,
			)
			errorCount++
			continue
		}

		// Mark as sent for deduplication
		if err := s.db.Exec(
			"UPDATE user_bookmarks SET reminder_sent_at = ? WHERE user_id = ? AND entity_type = 'show' AND entity_id = ? AND action = 'save'",
			now, row.UserID, row.ShowID,
		).Error; err != nil {
			s.logger.Error("failed to mark reminder as sent",
				"user_id", row.UserID,
				"show_id", row.ShowID,
				"error", err,
			)
		}

		sentCount++
	}

	s.logger.Info("show reminder cycle completed",
		"total", len(rows),
		"sent", sentCount,
		"errors", errorCount,
	)
}

// RunReminderCycleNow triggers an immediate reminder cycle (useful for testing)
func (s *ReminderService) RunReminderCycleNow() {
	s.runReminderCycle()
}
