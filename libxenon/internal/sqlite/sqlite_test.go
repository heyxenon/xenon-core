package sqlite

import (
	"fmt"
	"syscall"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/ncruces/go-sqlite3"
	"gorm.io/gorm"
)

func TestURI(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{"/data/user/0/dev.xenon/files/chats.db", "file:/data/user/0/dev.xenon/files/chats.db"},
		{"C:/Users/Foo/AppData/Roaming/xenon/chats.db", "file:C:/Users/Foo/AppData/Roaming/xenon/chats.db"}, // as filepath.ToSlash leaves it on Windows
		{"/home/Foo Bar/xenon/chats.db", "file:/home/Foo%20Bar/xenon/chats.db"},
	} {
		if got, want := uri(c.path), c.want+"?"+settings; got != want {
			t.Errorf("uri(%q) = %q, want %q", c.path, got, want)
		}
	}
}

func TestFull(t *testing.T) {
	for _, err := range []error{sqlite3.FULL, fmt.Errorf("write chats.db-wal: %w", syscall.ENOSPC)} {
		db := &gorm.DB{Error: err}
		failed(db)
		if w, ok := db.Error.(*words.Word); !ok || w.Key != "common.no_space" {
			t.Errorf("failed(%v) = %v, want the word common.no_space", err, db.Error)
		}
	}
	db := &gorm.DB{Error: sqlite3.BUSY}
	if failed(db); db.Error != sqlite3.BUSY {
		t.Errorf("failed(BUSY) = %v, want it as it was", db.Error)
	}
}
