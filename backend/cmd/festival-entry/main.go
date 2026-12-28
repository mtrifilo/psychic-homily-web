package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

// --- CLI flags ---

var (
	dryRun      bool
	filePath    string
	interactive bool
	confirm     bool
	verbose     bool
)

func init() {
	flag.BoolVar(&dryRun, "dry-run", true, "Show what would happen without DB writes (default: true)")
	flag.StringVar(&filePath, "file", "", "Path to JSON file with festival data")
	flag.BoolVar(&interactive, "interactive", false, "Interactive entry mode")
	flag.BoolVar(&confirm, "confirm", false, "Prompt before each operation")
	flag.BoolVar(&verbose, "verbose", false, "Show detailed output")
}

// --- JSON input types ---

// FestivalInput represents the JSON structure for festival data import
type FestivalInput struct {
	Name         string              `json:"name"`
	SeriesSlug   string              `json:"series_slug"`
	EditionYear  int                 `json:"edition_year"`
	City         string              `json:"city"`
	State        string              `json:"state"`
	Country      string              `json:"country"`
	StartDate    string              `json:"start_date"`
	EndDate      string              `json:"end_date"`
	LocationName string              `json:"location_name"`
	Website      string              `json:"website"`
	TicketURL    string              `json:"ticket_url"`
	Description  string              `json:"description"`
	LineupOrder  string              `json:"lineup_order"`
	Venues       []VenueInput        `json:"venues"`
	Lineup       []LineupArtistInput `json:"lineup"`
}

// VenueInput represents a venue in the JSON input
type VenueInput struct {
	Name      string `json:"name"`
	IsPrimary bool   `json:"is_primary"`
}

// LineupArtistInput represents an artist in the lineup JSON input. Position
// may be left out: the festival service then puts the act after the current
// last one, so a file listed in poster order keeps that order. In a festival
// whose lineup_order is "set_time" it places the act by its day and set time
// instead (last with no set time); an "unknown" order reads A to Z.
//
// TextOnly lists a non-music act by name alone: no artist is looked up or
// created. ActKind is what the source calls it, and goes only with TextOnly.
//
// CancelledSourceURL marks the act cancelled and is the page that says so.
type LineupArtistInput struct {
	Artist      string `json:"artist"`
	TextOnly    bool   `json:"text_only"`
	ActKind     string `json:"act_kind"`
	BillingTier string `json:"billing_tier"`
	Day         string `json:"day"`
	Position    *int   `json:"position"`
	Stage       string `json:"stage"`
	SetTime     string `json:"set_time"`

	CancelledSourceURL string `json:"cancelled_source_url"`
}

// --- Stats tracking ---

type importStats struct {
	festivalCreated bool
	artistsMatched  int
	artistsCreated  int
	// newArtists holds the names a dry run counted as created: an act listed on
	// several days is one artist, as it is in a real run.
	newArtists         map[string]bool
	artistsSkipped     int
	venuesMatched      int
	venuesSkipped      int
	lineupEntriesAdded int
	errors             int
}

func main() {
	flag.Parse()

	fmt.Println("=== Festival Data Entry Tool ===")
	fmt.Println()

	if !interactive && filePath == "" {
		fmt.Println("Usage:")
		fmt.Println("  go run ./cmd/festival-entry/ --file festival.json --dry-run")
		fmt.Println("  go run ./cmd/festival-entry/ --file festival.json --dry-run=false")
		fmt.Println("  go run ./cmd/festival-entry/ --file festival.json --confirm")
		fmt.Println("  go run ./cmd/festival-entry/ --interactive")
		fmt.Println()
		fmt.Println("Flags:")
		flag.PrintDefaults()
		os.Exit(1)
	}

	if dryRun {
		fmt.Println("[DRY RUN] No database writes will be performed.")
	} else {
		fmt.Println("[LIVE] Database writes ENABLED.")
	}
	fmt.Println()

	// Connect to database
	database := connectToDatabase()
	festivalService := catalog.NewFestivalService(database)

	if interactive {
		runInteractiveMode(database, festivalService)
	} else {
		runFileImport(database, festivalService, filePath)
	}
}

// --- File import mode ---

func runFileImport(database *gorm.DB, festivalService *catalog.FestivalService, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatalf("Failed to read file %s: %v", path, err)
	}

	var input FestivalInput
	if err := json.Unmarshal(data, &input); err != nil {
		log.Fatalf("Failed to parse JSON: %v", err)
	}

	// Validate required fields
	if input.Name == "" || input.SeriesSlug == "" || input.EditionYear == 0 ||
		input.StartDate == "" || input.EndDate == "" {
		log.Fatalf("Missing required fields: name, series_slug, edition_year, start_date, end_date")
	}

	// Before any write and before the dry-run gate: a lineup entry the service
	// would refuse must not first create its artist, nor pass a dry run.
	if err := validateLineupInput(&input); err != nil {
		log.Fatalf("%v", err)
	}

	stats := &importStats{}

	fmt.Printf("Festival: %s (%s %d)\n", input.Name, input.SeriesSlug, input.EditionYear)
	fmt.Printf("Dates:    %s to %s\n", input.StartDate, input.EndDate)
	if input.City != "" {
		fmt.Printf("Location: %s, %s, %s\n", input.City, input.State, input.Country)
	}
	if input.LocationName != "" {
		fmt.Printf("Venue:    %s\n", input.LocationName)
	}
	fmt.Printf("Lineup:   %d artist(s)\n", len(input.Lineup))
	fmt.Printf("Venues:   %d venue(s)\n", len(input.Venues))
	fmt.Println()

	// Step 1: Create the festival
	festivalID := createFestivalFromInput(database, festivalService, &input, stats)
	if festivalID == 0 && !dryRun {
		fmt.Println("[ERROR] Failed to create festival. Aborting.")
		return
	}

	// Step 2: Process venues
	if len(input.Venues) > 0 {
		fmt.Println("--- Venues ---")
		for _, venueInput := range input.Venues {
			processVenue(database, festivalService, festivalID, venueInput, stats)
		}
		fmt.Println()
	}

	// Step 3: Process lineup
	if len(input.Lineup) > 0 {
		fmt.Println("--- Lineup ---")
		for _, lineupEntry := range input.Lineup {
			processLineupArtist(database, festivalService, festivalID, lineupEntry, stats)
		}
		fmt.Println()
	}

	// Print summary
	printSummary(stats)
}

// validateLineupInput refuses a lineup_order, billing_tier or text-only entry the
// festival service would reject. An empty order or tier is allowed: the service
// defaults them to "unknown" and "not_stated".
func validateLineupInput(input *FestivalInput) error {
	if input.LineupOrder != "" && !catalogm.FestivalLineupOrder(input.LineupOrder).IsValid() {
		return fmt.Errorf("festival %q: invalid lineup_order %q: must be source, set_time or unknown", input.Name, input.LineupOrder)
	}
	for _, entry := range input.Lineup {
		if entry.BillingTier != "" && !catalogm.BillingTier(entry.BillingTier).IsValid() {
			return fmt.Errorf("festival %q: artist %q has invalid billing_tier %q: must be headliner, not_stated, dj or host",
				input.Name, entry.Artist, entry.BillingTier)
		}
		if entry.TextOnly && strings.TrimSpace(entry.Artist) == "" {
			return fmt.Errorf("festival %q: a text_only entry needs a name in artist", input.Name)
		}
		if entry.ActKind != "" && !entry.TextOnly {
			return fmt.Errorf("festival %q: %q has an act_kind but is not text_only", input.Name, entry.Artist)
		}
		if entry.CancelledSourceURL != "" && strings.TrimSpace(entry.CancelledSourceURL) == "" {
			return fmt.Errorf("festival %q: %q has a blank cancelled_source_url", input.Name, entry.Artist)
		}
		if err := utils.ValidateHTTPURL(entry.CancelledSourceURL, "cancelled_source_url"); err != nil {
			return fmt.Errorf("festival %q: %q: %w", input.Name, entry.Artist, err)
		}
	}
	return nil
}

// validateFestivalURLs holds the two festival columns that become an href to the
// scheme rule, because this CLI calls the service directly and so meets none of
// the handler's validation.
//
// COVERAGE, stated exactly: the festival endpoints apply this to `website` only
// and leave `ticket_url` unchecked, so on that column this CLI is stricter than
// they are. The pending-edit apply path is stricter there too (ticket_url is in
// its registry), so the direct endpoint is the outlier, not this.
//
// The REQUEST-time spelling of the rule (no legacy-handle tolerance), because
// every value here is typed at a prompt or written in a JSON file for this run:
// there are no legacy rows passing through, so an operator who leaves the scheme
// off should be told now rather than have it guessed at.
//
// ValidateSocialHost is called for both fields so a field that gains a rule
// there is guarded here on arrival rather than on someone remembering this file.
func validateFestivalURLs(input *FestivalInput) error {
	for _, field := range []struct{ name, label, value string }{
		{"website", "Website URL", input.Website},
		{"ticket_url", "Ticket URL", input.TicketURL},
	} {
		if err := utils.ValidateHTTPURL(field.value, field.label); err != nil {
			return fmt.Errorf("festival %q: %w", input.Name, err)
		}
		if err := utils.ValidateSocialHost(field.name, field.label, field.value); err != nil {
			return fmt.Errorf("festival %q: %w", input.Name, err)
		}
	}
	return nil
}

func createFestivalFromInput(database *gorm.DB, festivalService *catalog.FestivalService, input *FestivalInput, stats *importStats) uint {
	// Check if festival already exists (by series_slug + edition_year)
	existing := findExistingFestival(database, input.SeriesSlug, input.EditionYear)
	if existing != nil {
		fmt.Printf("[EXISTS] Festival '%s' already exists (ID: %d, slug: %s)\n", existing.Name, existing.ID, existing.Slug)
		fmt.Println("         Will add lineup entries to existing festival.")
		if input.LineupOrder != "" && input.LineupOrder != string(existing.LineupOrder) {
			fmt.Printf("         lineup_order %q is not applied; the festival keeps %q.\n", input.LineupOrder, existing.LineupOrder)
		}
		fmt.Println()
		return existing.ID
	}

	// The URL rules the HTTP festival endpoints apply, run here because this CLI
	// calls the service directly and so meets none of the handler's validation.
	// Both columns become an outbound link on the festival page.
	//
	// AFTER the exists probe, for the same reason importArtist checks after its
	// duplicate probe: the EXISTS branch above writes neither column and returns
	// the id so the lineup pass can run, so validating first would abort a whole
	// re-run of a file over a value that branch never touches. Re-running the
	// same JSON to add lineup entries is the documented workflow.
	//
	// BEFORE the dry-run gate, though: a dry run that reported a create the live
	// run would refuse would be a lie.
	if err := validateFestivalURLs(input); err != nil {
		fmt.Printf("[ERROR] %v\n", err)
		stats.errors++
		return 0
	}

	if confirm && !dryRun {
		if !promptYesNo(fmt.Sprintf("Create festival '%s'?", input.Name)) {
			fmt.Println("[SKIP] Festival creation skipped by user.")
			return 0
		}
	}

	if dryRun {
		fmt.Printf("[DRY RUN] Would create festival: %s (%s %d)\n\n", input.Name, input.SeriesSlug, input.EditionYear)
		return 0
	}

	req := &contracts.CreateFestivalRequest{
		Name:        input.Name,
		SeriesSlug:  input.SeriesSlug,
		EditionYear: input.EditionYear,
		StartDate:   input.StartDate,
		EndDate:     input.EndDate,
		Status:      string(catalogm.FestivalStatusAnnounced),
		LineupOrder: input.LineupOrder,
	}

	if input.Description != "" {
		req.Description = &input.Description
	}
	if input.LocationName != "" {
		req.LocationName = &input.LocationName
	}
	if input.City != "" {
		req.City = &input.City
	}
	if input.State != "" {
		req.State = &input.State
	}
	if input.Country != "" {
		req.Country = &input.Country
	}
	if input.Website != "" {
		req.Website = &input.Website
	}
	if input.TicketURL != "" {
		req.TicketURL = &input.TicketURL
	}

	festival, err := festivalService.CreateFestival(req)
	if err != nil {
		fmt.Printf("[ERROR] Failed to create festival: %v\n", err)
		stats.errors++
		return 0
	}

	stats.festivalCreated = true
	fmt.Printf("[CREATED] Festival '%s' (ID: %d, slug: %s)\n\n", festival.Name, festival.ID, festival.Slug)
	return festival.ID
}

func processVenue(database *gorm.DB, festivalService *catalog.FestivalService, festivalID uint, venueInput VenueInput, stats *importStats) {
	// Search for venue by name (case-insensitive)
	venue := findVenueByName(database, venueInput.Name)

	if venue != nil {
		fmt.Printf("  [MATCH] Venue: %s (id=%d, slug=%s)\n", venue.Name, venue.ID, safeSlug(venue.Slug))

		if dryRun {
			fmt.Printf("  [DRY RUN] Would link venue to festival (is_primary=%v)\n", venueInput.IsPrimary)
			stats.venuesMatched++
			return
		}

		if festivalID == 0 {
			stats.venuesMatched++
			return
		}

		if confirm {
			if !promptYesNo(fmt.Sprintf("  Link venue '%s' to festival?", venue.Name)) {
				fmt.Println("  [SKIP] Venue skipped by user.")
				stats.venuesSkipped++
				return
			}
		}

		_, err := festivalService.AddFestivalVenue(festivalID, &contracts.AddFestivalVenueRequest{
			VenueID:   venue.ID,
			IsPrimary: venueInput.IsPrimary,
		})
		if err != nil {
			fmt.Printf("  [ERROR] Failed to link venue: %v\n", err)
			stats.errors++
			return
		}

		stats.venuesMatched++
		fmt.Println("  [LINKED] Venue linked to festival")
	} else {
		fmt.Printf("  [SKIP] Venue '%s' not found in database — skipping (venues must be created separately)\n", venueInput.Name)
		stats.venuesSkipped++
	}
}

func processLineupArtist(database *gorm.DB, festivalService *catalog.FestivalService, festivalID uint, entry LineupArtistInput, stats *importStats) {
	if entry.TextOnly {
		processTextOnlyAct(festivalService, festivalID, entry, stats)
		return
	}

	// Search for artist by exact name
	artist := findArtistByName(database, entry.Artist)

	if artist != nil {
		fmt.Printf("  [MATCH] %s (id=%d, slug=%s) — %s", artist.Name, artist.ID, safeSlug(artist.Slug), entry.BillingTier)
		if entry.Day != "" {
			fmt.Printf(" — %s", entry.Day)
		}
		fmt.Println()

		if dryRun {
			stats.artistsMatched++
			return
		}

		if festivalID == 0 {
			stats.artistsMatched++
			return
		}

		if confirm {
			if !promptYesNo(fmt.Sprintf("  Add '%s' to lineup?", artist.Name)) {
				fmt.Println("  [SKIP] Artist skipped by user.")
				stats.artistsSkipped++
				return
			}
		}

		addToLineup(festivalService, festivalID, artist.ID, entry, stats)
		stats.artistsMatched++
	} else {
		fmt.Printf("  [NEW] %s — will create new artist — %s", entry.Artist, entry.BillingTier)
		if entry.Day != "" {
			fmt.Printf(" — %s", entry.Day)
		}
		fmt.Println()

		if dryRun {
			key := strings.ToLower(entry.Artist)
			if stats.newArtists[key] {
				stats.artistsMatched++
				return
			}
			if stats.newArtists == nil {
				stats.newArtists = map[string]bool{}
			}
			stats.newArtists[key] = true
			stats.artistsCreated++
			return
		}

		if confirm {
			if !promptYesNo(fmt.Sprintf("  Create artist '%s' and add to lineup?", entry.Artist)) {
				fmt.Println("  [SKIP] Artist skipped by user.")
				stats.artistsSkipped++
				return
			}
		}

		// Create the new artist
		artistID, err := createMinimalArtist(database, entry.Artist)
		if err != nil {
			fmt.Printf("  [ERROR] Failed to create artist '%s': %v\n", entry.Artist, err)
			stats.errors++
			return
		}
		fmt.Printf("  [CREATED] Artist '%s' (id=%d)\n", entry.Artist, artistID)
		stats.artistsCreated++

		if festivalID > 0 {
			addToLineup(festivalService, festivalID, artistID, entry, stats)
		}
	}
}

func processTextOnlyAct(festivalService *catalog.FestivalService, festivalID uint, entry LineupArtistInput, stats *importStats) {
	fmt.Printf("  [TEXT ONLY] %s", entry.Artist)
	if entry.ActKind != "" {
		fmt.Printf(" (%s)", entry.ActKind)
	}
	if entry.Day != "" {
		fmt.Printf(", %s", entry.Day)
	}
	fmt.Println()

	if dryRun || festivalID == 0 {
		return
	}
	if confirm && !promptYesNo(fmt.Sprintf("  Add '%s' to lineup as text?", entry.Artist)) {
		fmt.Println("  [SKIP] Act skipped by user.")
		return
	}
	addToLineup(festivalService, festivalID, 0, entry, stats)
}

// lineupRequest is the lineup row for the entry, under artistID or as a
// text-only act when the entry is one.
func lineupRequest(artistID uint, entry LineupArtistInput) *contracts.AddFestivalArtistRequest {
	req := &contracts.AddFestivalArtistRequest{
		ArtistID:    artistID,
		BillingTier: entry.BillingTier,
		Position:    entry.Position,
	}
	if entry.TextOnly {
		req.ActName, req.ActKind = entry.Artist, entry.ActKind
	}

	if entry.Day != "" {
		req.DayDate = &entry.Day
	}
	if entry.Stage != "" {
		req.Stage = &entry.Stage
	}
	if entry.SetTime != "" {
		req.SetTime = &entry.SetTime
	}
	if entry.CancelledSourceURL != "" {
		req.CancelledSourceURL = &entry.CancelledSourceURL
	}
	return req
}

func addToLineup(festivalService *catalog.FestivalService, festivalID, artistID uint, entry LineupArtistInput, stats *importStats) {
	_, err := festivalService.AddFestivalArtist(festivalID, lineupRequest(artistID, entry))
	if err != nil {
		fmt.Printf("  [ERROR] Failed to add to lineup: %v\n", err)
		stats.errors++
		return
	}
	stats.lineupEntriesAdded++
}

// --- Interactive mode ---

func runInteractiveMode(database *gorm.DB, festivalService *catalog.FestivalService) {
	reader := bufio.NewReader(os.Stdin)
	stats := &importStats{}

	fmt.Println("=== Interactive Festival Entry ===")
	fmt.Println("Enter festival details. Press Ctrl+C to cancel at any time.")
	fmt.Println()

	// Gather festival details
	name := promptString(reader, "Festival name")
	seriesSlug := promptString(reader, "Series slug (e.g., m3f, levitation)")
	editionYearStr := promptString(reader, "Edition year")
	editionYear, err := strconv.Atoi(editionYearStr)
	if err != nil {
		log.Fatalf("Invalid year: %s", editionYearStr)
	}

	startDate := promptString(reader, "Start date (YYYY-MM-DD)")
	endDate := promptString(reader, "End date (YYYY-MM-DD)")
	city := promptStringOptional(reader, "City (optional)")
	state := promptStringOptional(reader, "State (optional)")
	country := promptStringOptional(reader, "Country (optional, default: US)")
	if country == "" {
		country = "US"
	}
	locationName := promptStringOptional(reader, "Location name (optional, e.g., Margaret T. Hance Park)")
	website := promptStringOptional(reader, "Website URL (optional)")
	ticketURL := promptStringOptional(reader, "Ticket URL (optional)")
	description := promptStringOptional(reader, "Description (optional)")
	lineupOrder := promptStringWithDefault(reader, "Lineup order (source = you enter acts in poster order, set_time = you enter each day's acts from earliest to latest, unknown = reads A to Z)", "unknown")
	for !catalogm.FestivalLineupOrder(lineupOrder).IsValid() {
		fmt.Println("  Lineup order must be source, set_time or unknown.")
		lineupOrder = promptStringWithDefault(reader, "Lineup order (source/set_time/unknown)", "unknown")
	}

	input := &FestivalInput{
		Name:         name,
		SeriesSlug:   seriesSlug,
		EditionYear:  editionYear,
		StartDate:    startDate,
		EndDate:      endDate,
		City:         city,
		State:        state,
		Country:      country,
		LocationName: locationName,
		Website:      website,
		TicketURL:    ticketURL,
		Description:  description,
		LineupOrder:  lineupOrder,
	}

	fmt.Println()
	fmt.Printf("Festival: %s (%s %d)\n", name, seriesSlug, editionYear)
	fmt.Printf("Dates:    %s to %s\n", startDate, endDate)
	fmt.Println()

	// Create festival
	festivalID := createFestivalFromInput(database, festivalService, input, stats)
	if festivalID == 0 && !dryRun {
		fmt.Println("[ERROR] Failed to create festival. Aborting.")
		return
	}

	// Add artists interactively
	fmt.Println()
	fmt.Println("--- Add Artists to Lineup ---")
	fmt.Println("Enter artist details. Type 'done' for artist name to finish.")
	fmt.Println()

	for {
		artistName := promptString(reader, "Artist name (or 'done')")
		if strings.EqualFold(artistName, "done") {
			break
		}

		billingTier := promptStringWithDefault(reader, "Billing tier (headliner/not_stated/dj/host)", "not_stated")
		for !catalogm.BillingTier(billingTier).IsValid() {
			fmt.Println("  Billing tier must be headliner, not_stated, dj or host.")
			billingTier = promptStringWithDefault(reader, "Billing tier (headliner/not_stated/dj/host)", "not_stated")
		}
		day := promptStringOptional(reader, "Day (YYYY-MM-DD, optional)")
		stage := promptStringOptional(reader, "Stage (optional)")

		// No position: with a known lineup order each act goes after the
		// last one, so the entry order is the lineup order.
		entry := LineupArtistInput{
			Artist:      artistName,
			BillingTier: billingTier,
			Day:         day,
			Stage:       stage,
		}

		processLineupArtist(database, festivalService, festivalID, entry, stats)
		fmt.Println()
	}

	// Print summary
	fmt.Println()
	printSummary(stats)
}

// --- Database helpers ---

func connectToDatabase() *gorm.DB {
	envFile := fmt.Sprintf(".env.%s", config.GetEnv("NODE_ENV", "development"))

	if err := godotenv.Load(envFile); err != nil {
		log.Printf("Warning: %s file not found, trying .env: %v", envFile, err)
		if err := godotenv.Load(); err != nil {
			log.Printf("Warning: no .env file found: %v", err)
		}
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	if err := db.Connect(cfg); err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	return db.GetDB()
}

func findExistingFestival(database *gorm.DB, seriesSlug string, editionYear int) *catalogm.Festival {
	var festival catalogm.Festival
	err := database.Where("series_slug = ? AND edition_year = ?", seriesSlug, editionYear).First(&festival).Error
	if err != nil {
		return nil
	}
	return &festival
}

func findArtistByName(database *gorm.DB, name string) *catalogm.Artist {
	var artist catalogm.Artist
	err := database.Where("LOWER(name) = LOWER(?)", name).First(&artist).Error
	if err != nil {
		return nil
	}
	return &artist
}

func findVenueByName(database *gorm.DB, name string) *catalogm.Venue {
	var venue catalogm.Venue
	err := database.Where("LOWER(name) = LOWER(?)", name).First(&venue).Error
	if err != nil {
		return nil
	}
	return &venue
}

func createMinimalArtist(database *gorm.DB, name string) (uint, error) {
	// Single artist write path (PSY-1254).
	artist, _, err := catalog.FindOrCreateBillArtistTx(database, name, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to create artist: %w", err)
	}
	return artist.ID, nil
}

func safeSlug(slug *string) string {
	if slug == nil {
		return ""
	}
	return *slug
}

// --- Display helpers ---

func printSummary(stats *importStats) {
	fmt.Println("=== Summary ===")
	if stats.festivalCreated {
		fmt.Println("Festival:           Created")
	}
	fmt.Printf("Artists matched:     %d\n", stats.artistsMatched)
	fmt.Printf("Artists created:     %d\n", stats.artistsCreated)
	fmt.Printf("Artists skipped:     %d\n", stats.artistsSkipped)
	fmt.Printf("Venues matched:      %d\n", stats.venuesMatched)
	fmt.Printf("Venues skipped:      %d\n", stats.venuesSkipped)
	fmt.Printf("Lineup entries:      %d\n", stats.lineupEntriesAdded)
	fmt.Printf("Errors:              %d\n", stats.errors)
	if dryRun {
		fmt.Println("\n[DRY RUN] No changes were made. Run with --dry-run=false to import.")
	}
}

func promptYesNo(question string) bool {
	reader := bufio.NewReader(os.Stdin)
	fmt.Printf("%s [y/N]: ", question)
	answer, _ := reader.ReadString('\n')
	answer = strings.TrimSpace(strings.ToLower(answer))
	return answer == "y" || answer == "yes"
}

func promptString(reader *bufio.Reader, label string) string {
	for {
		fmt.Printf("%s: ", label)
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
		fmt.Println("  (required, please enter a value)")
	}
}

func promptStringOptional(reader *bufio.Reader, label string) string {
	fmt.Printf("%s: ", label)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

func promptStringWithDefault(reader *bufio.Reader, label string, defaultVal string) string {
	fmt.Printf("%s [%s]: ", label, defaultVal)
	line, _ := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return defaultVal
	}
	return line
}
