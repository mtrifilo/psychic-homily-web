package mbtool

import (
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
)

// OpenReadOnly connects to the database that envFile names, in a session the
// server lets write nothing, and returns it with the file's ENVIRONMENT.
func OpenReadOnly(envFile string) (*gorm.DB, string, error) {
	if err := LoadNamedEnv(envFile, config.EnvDatabaseURL, config.EnvEnvironment); err != nil {
		return nil, "", err
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, "", fmt.Errorf("load config: %w", err)
	}
	// Before connecting, whose error quotes a string it cannot parse.
	if _, err := pgconn.ParseConfig(cfg.Database.URL); err != nil {
		return nil, "", fmt.Errorf("%s cannot be parsed", config.EnvDatabaseURL)
	}
	if err := db.ConnectReadOnly(cfg); err != nil {
		return nil, "", fmt.Errorf("connect db: %w", err)
	}
	return db.GetDB(), os.Getenv(config.EnvEnvironment), nil
}
