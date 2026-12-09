// Package schema embeds the Flyway migrations so that binaries and tests can
// compute the expected schema version and a content hash without a database.
package schema

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
)

//go:embed migrations/*.sql
var migrations embed.FS

var versioned = regexp.MustCompile(`^V(\d+)__.+\.sql$`)

// ExpectedVersion is the highest versioned migration number.
func ExpectedVersion() (int, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return 0, err
	}
	highest := 0
	for _, entry := range entries {
		m := versioned.FindStringSubmatch(entry.Name())
		if m == nil {
			return 0, fmt.Errorf("migration %q does not match V<n>__<description>.sql", entry.Name())
		}
		version, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, err
		}
		highest = max(highest, version)
	}
	if highest == 0 {
		return 0, fmt.Errorf("no versioned migrations embedded")
	}
	return highest, nil
}

// Hash identifies the migration contents; test templates are named after it.
func Hash() (string, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	for _, entry := range entries {
		body, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return "", err
		}
		fmt.Fprintf(sum, "%s\x00%d\x00", entry.Name(), len(body))
		sum.Write(body)
	}
	return hex.EncodeToString(sum.Sum(nil))[:16], nil
}
