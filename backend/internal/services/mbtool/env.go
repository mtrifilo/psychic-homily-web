// Package mbtool holds what the commands that compare our artists with a
// MusicBrainz download have in common: opening the right database, reading web
// links and places in one form, and writing a report. ApplyRun, Record and what
// goes with them serve any command that writes a reviewed plan, keeps a record and
// can undo it.
package mbtool

import (
	"fmt"
	"strings"

	"github.com/joho/godotenv"
)

// LoadNamedEnv makes envFile decide the environment, over values already
// exported in the shell. A file that lacks one of required is refused, since
// the shell's value would then name another place than the rest of the file.
func LoadNamedEnv(envFile string, required ...string) error {
	values, err := godotenv.Read(envFile)
	if err != nil {
		// The parser's error quotes the line, which may hold a secret.
		return fmt.Errorf("env file %s could not be read or parsed", envFile)
	}
	for _, key := range required {
		if strings.TrimSpace(values[key]) == "" {
			return fmt.Errorf("env file %s sets no %s, which this command takes from the file alone", envFile, key)
		}
	}
	return godotenv.Overload(envFile)
}
