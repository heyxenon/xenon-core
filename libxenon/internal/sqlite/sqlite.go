// Package sqlite opens xenon's SQLite databases, all the same way.
package sqlite

import (
	"net/url"
	"path/filepath"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// settings apply to every database; the driver reads them only from a file: URI.
const settings = "_pragma=busy_timeout(5000)" + // a writer waits up to 5 seconds for another rather than failing
	"&_txlock=immediate" + // a transaction takes the write lock as it begins, so a second writer waits instead of failing as it upgrades
	"&_timefmt=unixepoch_micro" // times sort as stored; text times with their fractions cut short don't

// Open opens the database at path, making it if there is none.
func Open(path string) (*gorm.DB, error) {
	// gormlite reaches files through Go's os package; drivers built on modernc
	// make raw calls such as lstat, which Android kills on x86_64. A lookup that
	// finds nothing, as for every new chat, isn't worth a log line.
	return gorm.Open(gormlite.Open(uri(path)), &gorm.Config{Logger: logger.Discard})
}

// uri has no host, so a Windows path stays file:C:/… rather than file:/C:/….
func uri(path string) string {
	return (&url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: settings}).String()
}
