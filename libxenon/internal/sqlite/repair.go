package sqlite

import (
	"fmt"
	"log"
	"strings"

	"gorm.io/gorm"
)

// repair mends a database whose indexes lost rows, which let a second row
// in under a key it already held: each table with such twins keeps the
// newest of them, and the indexes are built again. It logs what it drops,
// which the chats' sync brings back from the other devices.
func repair(db *gorm.DB) error {
	if checked(db) {
		return nil
	}
	return db.Connection(func(conn *gorm.DB) error {
		conn.Exec("PRAGMA foreign_keys = OFF") // a table is dropped and made again
		defer conn.Exec("PRAGMA foreign_keys = ON")
		var tables []string
		if err := conn.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'").Scan(&tables).Error; err != nil {
			return err
		}
		for _, table := range tables {
			if err := dedupe(conn, table); err != nil {
				return err
			}
		}
		if err := conn.Exec("REINDEX").Error; err != nil {
			return err
		}
		ok := checked(conn)
		log.Printf("sqlite: repaired a damaged database, now ok: %v", ok)
		return nil
	})
}

// checked runs integrity_check; quick_check doesn't see an index missing rows.
func checked(db *gorm.DB) bool {
	var result []string
	db.Raw("PRAGMA integrity_check").Scan(&result)
	return len(result) == 1 && result[0] == "ok"
}

// dedupe makes table again with one row, the newest, under each key. The
// rows are read past the damaged index, which can't delete them.
func dedupe(db *gorm.DB, table string) error {
	var key []string
	if err := db.Raw("SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk", table).Scan(&key).Error; err != nil || len(key) == 0 {
		return err
	}
	keys := strings.Join(quoted(key), ", ")
	var twins int
	twinned := fmt.Sprintf("SELECT count(*) FROM (SELECT 1 FROM `%s` NOT INDEXED GROUP BY %s HAVING count(*) > 1)", table, keys)
	if err := db.Raw(twinned).Scan(&twins).Error; err != nil || twins == 0 {
		return err
	}
	var dropped []string
	if err := db.Raw(fmt.Sprintf("SELECT %s FROM `%s` NOT INDEXED GROUP BY %s HAVING count(*) > 1", strings.Join(quoted(key), " || ' ' || "), table, keys)).Scan(&dropped).Error; err != nil {
		return err
	}
	var made string
	if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&made).Error; err != nil {
		return err
	}
	mended := table + "_mended"
	return db.Transaction(func(tx *gorm.DB) error {
		for _, step := range []string{
			strings.Replace(made, table, mended, 1),
			fmt.Sprintf("INSERT INTO `%s` SELECT * FROM `%s` NOT INDEXED WHERE rowid IN (SELECT max(rowid) FROM `%s` NOT INDEXED GROUP BY %s)", mended, table, table, keys),
			fmt.Sprintf("DROP TABLE `%s`", table),
			fmt.Sprintf("ALTER TABLE `%s` RENAME TO `%s`", mended, table),
		} {
			if err := tx.Exec(step).Error; err != nil {
				return err
			}
		}
		log.Printf("sqlite: kept the newest of each of %d twinned rows in %s, dropping the older of %v", twins, table, dropped)
		return nil
	})
}

func quoted(columns []string) []string {
	q := make([]string, len(columns))
	for i, c := range columns {
		q[i] = "`" + c + "`"
	}
	return q
}
