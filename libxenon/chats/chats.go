// Package chats keeps the network's chats. Every device keeps its own copy
// of every chat in chats.db: ADK's session tables hold each chat's events,
// and tables beside them hold the chats' titles and the messages queued for
// their next turns. A device runs one turn at a time.
package chats

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/database"
	"google.golang.org/genai"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/heyxenon/xenon/libxenon/internal/sqlite"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// Config says where the chats are kept, who answers them and whom to tell
// about them.
type Config struct {
	Dir    string                    // chats.db is kept here
	Device func() string             // this device's name on the network
	Agent  func() (Agent, error)     // this device's agent, or why it has none
	Tell   func(topic string, v any) // tells the app what changed
}

// Agent answers a chat's messages: a *thinking.Agent, or a stand-in in
// tests.
type Agent interface {
	Answer(ctx context.Context, chat string, messages []thinking.Message, onParts func([]*genai.Part)) error
}

// Chats is this device's copy of the network's chats.
type Chats struct {
	config Config
	db     *gorm.DB
	events session.Service // ADK's, which keeps each chat's events
	queued chan struct{}   // rung when a message is queued; holds one ring

	mu      sync.Mutex
	running *turn // the turn this device runs, or nil
}

// Chat is a chat as the list of chats shows it.
type Chat struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Updated time.Time `json:"updated"`
}

// chatRow is what the chats table keeps of a chat beside its events.
type chatRow struct {
	ID    string `gorm:"primaryKey"`
	Title string
}

func (chatRow) TableName() string { return "chats" }

// titleLength is how much of its first message names a chat.
const titleLength = 60

// Open opens the chats kept in c.Dir, making chats.db if there is none.
func Open(c Config) (*Chats, error) {
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(filepath.Join(c.Dir, "chats.db"))
	if err != nil {
		return nil, err
	}
	chats := &Chats{config: c, db: db, queued: make(chan struct{}, 1)}
	if err := chats.migrate(); err != nil {
		chats.Close()
		return nil, err
	}
	return chats, nil
}

// migrate sets up ADK's session service on the database, and the tables.
func (c *Chats) migrate() error {
	events, err := database.NewSessionServiceFromDB(c.db)
	if err != nil {
		return err
	}
	if err := database.AutoMigrate(events); err != nil {
		return err
	}
	c.events = events
	return c.db.AutoMigrate(&chatRow{}, &Queued{})
}

// Close closes chats.db.
func (c *Chats) Close() error {
	db, err := c.db.DB()
	if err != nil {
		return err
	}
	return db.Close()
}

// Service is where the agent keeps the chats.
func (c *Chats) Service() session.Service {
	return stamped{Service: c.events, chats: c}
}

// List lists the chats, the one updated last first.
func (c *Chats) List(ctx context.Context) ([]Chat, error) {
	listed, err := c.events.List(ctx, &session.ListRequest{AppName: thinking.AppName, UserID: thinking.UserID})
	if err != nil {
		return nil, err
	}
	titles, err := c.titles(ctx)
	if err != nil {
		return nil, err
	}
	chats := []Chat{}
	// ADK lists the chat updated last at the end.
	for _, s := range slices.Backward(listed.Sessions) {
		chats = append(chats, Chat{ID: s.ID(), Title: titles[s.ID()], Updated: s.LastUpdateTime()})
	}
	return chats, nil
}

func (c *Chats) titles(ctx context.Context) (map[string]string, error) {
	var rows []chatRow
	if err := c.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	titles := map[string]string{}
	for _, row := range rows {
		titles[row.ID] = row.Title
	}
	return titles, nil
}

// Rename gives chat a title of the person's choosing.
func (c *Chats) Rename(ctx context.Context, chat, title string) error {
	if _, err := c.get(ctx, chat, 1); err != nil {
		return err
	}
	renamed := chatRow{ID: chat, Title: title}
	if err := c.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&renamed).Error; err != nil {
		return err
	}
	c.tellList(ctx)
	return nil
}

// Delete deletes chat and everything in it, stopping its turn and
// dropping its queue.
func (c *Chats) Delete(ctx context.Context, chat string) error {
	c.Stop(chat)
	if err := c.db.WithContext(ctx).Delete(&Queued{}, "chat = ?", chat).Error; err != nil {
		return err
	}
	err := c.events.Delete(ctx, &session.DeleteRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
	if err != nil {
		return err
	}
	if err := c.db.WithContext(ctx).Delete(&chatRow{ID: chat}).Error; err != nil {
		return err
	}
	c.tellList(ctx)
	return nil
}

// get reads chat with its last events, or with all of them when last is 0.
func (c *Chats) get(ctx context.Context, chat string, last int) (session.Session, error) {
	got, err := c.events.Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat, NumRecentEvents: last})
	if errors.Is(err, session.ErrNotFound) {
		return nil, fmt.Errorf("there is no chat %s (%w)", chat, session.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return got.Session, nil
}

// titleByFirstMessage titles a chat after its first message, unless it has
// a title already. It reports whether it had none: a chat just started.
func (c *Chats) titleByFirstMessage(ctx context.Context, chat, message string) bool {
	first := chatRow{ID: chat, Title: title(message)}
	created := c.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&first)
	return created.Error == nil && created.RowsAffected > 0
}

// tellList sends the app the list of chats.
func (c *Chats) tellList(ctx context.Context) {
	if chats, err := c.List(ctx); err == nil {
		c.config.Tell("chats", chats)
	}
}

// title is how a message names a chat: its first line, cut short.
func title(message string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	if runes := []rune(line); len(runes) > titleLength {
		line = string(runes[:titleLength])
	}
	return line
}
