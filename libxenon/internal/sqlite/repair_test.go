package sqlite

import (
	"fmt"
	"path/filepath"
	"testing"

	"gorm.io/gorm"
)

// TestRepair gives a table a second row under a key its index doesn't hold,
// as on a damaged phone, and opens the database again.
func TestRepair(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chats.db")
	const keyed, bare = "CREATE TABLE `t` (`id` text, `v` text, PRIMARY KEY (`id`))", "CREATE TABLE `t` (`id` text, `v` text)"
	var index int
	session(t, path, func(db *gorm.DB) {
		run(t, db, keyed, "INSERT INTO t VALUES ('a', 'old'), ('b', 'b')")
		db.Raw("SELECT rootpage FROM sqlite_master WHERE name = 'sqlite_autoindex_t_1'").Scan(&index)
		schema(t, db, "DELETE FROM sqlite_master WHERE name = 'sqlite_autoindex_t_1'", "UPDATE sqlite_master SET sql = '"+bare+"' WHERE name = 't'")
	})
	session(t, path, func(db *gorm.DB) {
		run(t, db, "INSERT INTO t VALUES ('a', 'new')", "PRAGMA user_version = 0") // as a damaged database's first error marks it
		schema(t, db, fmt.Sprintf("INSERT INTO sqlite_master VALUES ('index', 'sqlite_autoindex_t_1', 't', %d, NULL)", index), "UPDATE sqlite_master SET sql = '"+keyed+"' WHERE name = 't'")
	})
	session(t, path, func(db *gorm.DB) {
		var rows []struct{ ID, V string }
		db.Raw("SELECT id, v FROM t NOT INDEXED ORDER BY id").Scan(&rows)
		if len(rows) != 2 || rows[0].V != "new" || !checked(db) {
			t.Errorf("after the repair the table holds %v, checked %v", rows, checked(db))
		}
	})
}

func session(t *testing.T, path string, do func(*gorm.DB)) {
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Connection(func(conn *gorm.DB) error { do(conn); return nil })
	sqlDB, _ := db.DB()
	sqlDB.Close()
}

func schema(t *testing.T, db *gorm.DB, changes ...string) {
	var version int
	db.Raw("PRAGMA schema_version").Scan(&version)
	run(t, db, "PRAGMA writable_schema = ON")
	run(t, db, changes...)
	run(t, db, fmt.Sprintf("PRAGMA schema_version = %d", version+1), "PRAGMA writable_schema = OFF")
}

func run(t *testing.T, db *gorm.DB, statements ...string) {
	for _, s := range statements {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}
