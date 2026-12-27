package proposals

import (
	"fmt"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Target names the environment and the database, the latter as its server
// reports it, so a report on one server cannot pass for one of another. A role
// that may not read the cluster's identifier gets the address instead.
func Target(database *gorm.DB, environment string) (string, error) {
	var name, server string
	if err := database.Raw(`SELECT format('%s (oid %s)', datname, oid) FROM pg_database WHERE datname = current_database()`).Scan(&name).Error; err != nil {
		return "", fmt.Errorf("reading the database's name: %w", err)
	}
	quiet := database.Session(&gorm.Session{Logger: gormlogger.Discard})
	if err := quiet.Raw(`SELECT 'cluster ' || system_identifier FROM pg_control_system()`).Scan(&server).Error; err == nil && server != "" {
		return fmt.Sprintf("ENVIRONMENT=%q db=%s, %s", environment, name, server), nil
	}
	if err := database.Raw(`SELECT coalesce(host(inet_server_addr()) || ':' || inet_server_port(), 'local socket')`).Scan(&server).Error; err != nil {
		return "", fmt.Errorf("reading the server's address: %w", err)
	}
	return fmt.Sprintf("ENVIRONMENT=%q db=%s at %s", environment, name, server), nil
}
