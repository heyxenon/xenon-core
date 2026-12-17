// Package sqlite opens xenon's SQLite databases, all the same way.
package sqlite

import (
	"errors"
	"log"
	"net/url"
	"path/filepath"
	"syscall"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// settings apply to every database; the driver reads them only from a file: URI.
const settings = "_pragma=busy_timeout(5000)" + // a writer waits up to 5 seconds for another rather than failing
	"&_txlock=immediate" + // a transaction takes the write lock as it begins, so a second writer waits instead of failing as it upgrades
	"&_timefmt=unixepoch_micro" + // times sort as stored; text times with their fractions cut short don't
	"&_pragma=journal_mode(wal)" + // on f2fs a rollback journal uses the driver's untested batch atomic writes, the likely cause of a corrupt chats.db on a Pixel
	"&_pragma=synchronous(normal)" // with WAL, a power cut may lose the last commits but never corrupts

// Open opens the database at path, making it if there is none.
func Open(path string) (*gorm.DB, error) {
	// gormlite reaches files through Go's os package; drivers built on modernc
	// make raw calls such as lstat, which Android kills on x86_64. A lookup that
	// finds nothing, as for every new chat, isn't worth a log line.
	db, err := gorm.Open(gormlite.Open(uri(path)), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return nil, err
	}
	c := db.Callback()
	err = errors.Join(
		c.Create().After("*").Register("xenon:full", full),
		c.Query().After("*").Register("xenon:full", full),
		c.Update().After("*").Register("xenon:full", full),
		c.Delete().After("*").Register("xenon:full", full),
		c.Row().After("*").Register("xenon:full", full),
		c.Raw().After("*").Register("xenon:full", full),
	)
	if err := repair(db); err != nil {
		log.Printf("sqlite: couldn't repair %s: %v", filepath.Base(path), err)
	}
	return db, err
}

// Full tells a full disk as a word the person can read, not the error with
// the path it wrote, which goes to the log; any other error stays as it is.
func Full(err error) error {
	if errors.Is(err, sqlite3.FULL) || errors.Is(err, syscall.ENOSPC) {
		log.Printf("disk full: %v", err)
		return &words.Word{Key: "common.no_space"}
	}
	return err
}

func full(db *gorm.DB) { db.Error = Full(db.Error) }

// uri has no host, so a Windows path stays file:C:/… rather than file:/C:/….
func uri(path string) string {
	return (&url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: settings}).String()
}
