// Package chats keeps a copy of every chat on the network on each device,
// and keeps the copies in sync.
package chats

import (
	"context"
	"errors"
	"fmt"
	"log"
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

	"github.com/heyxenon/xenon-core/libxenon/internal/sqlite"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// Config says where the chats are kept, who answers them and whom to tell
// about them.
type Config struct {
	Dir      string                    // chats.db is kept here
	Device   func() string             // this device's name on the network
	Agent    func() (Agent, error)     // this device's agent, or why it has none
	Answerer func() string             // the device whose model answers for this one, or "" for this one
	Tell     func(topic string, v any) // tells the app what changed
	// Wake brings xenon up on a device that answers only once woken, as an
	// iPhone's does, and does nothing for any other.
	Wake func(ctx context.Context, device string)
}

// Agent answers a chat's messages: a *thinking.Agent, or a stand-in in
// tests.
type Agent interface {
	Answer(ctx context.Context, chat string, messages []thinking.Message, onParts func([]*genai.Part)) error
}

// Chats is this device's copy of the network's chats.
type Chats struct {
	config    Config
	db        *gorm.DB
	events    session.Service // ADK's, which keeps each chat's events
	queued    chan struct{}   // rung when a message is queued; holds one ring
	ready     chan struct{}   // closed once Run may start answering
	readyOnce sync.Once
	chatLocks sync.Map          // each chat's lock, held while it is caught up with a peer
	handing   sync.Mutex        // held while this device settles who runs a chat's next turn
	arriving  map[string]int    // by chat, the messages on their way, which deliver sends
	awaited   map[string]bool   // the chats whose turn waits for their messages on the way
	gaveBack  map[string]string // by chat, the peer this device gave it back to, not caught up with it

	mu        sync.Mutex
	running   *turn                         // the turn this device runs, or nil
	leaving   bool                          // the device is leaving the network: no new messages or turns
	node      *network.Node                 // nil until Join
	behind    map[string]bool               // the peers online at Join not caught up with yet
	statuses  map[string]map[string]Status  // what each peer says it runs of each chat
	lastTurns map[string]turnNews           // how this device's last turn of each chat is
	later     map[string]map[string]Summary // what peers told of a chat while this device ran a turn of it
	outdated  map[string]bool               // the peers whose xenon syncs chats the old way
}

// Chat is a chat as the list of chats shows it.
type Chat struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Updated time.Time `json:"updated"`
	Turn    *turnNews `json:"turn,omitempty"` // its last turn known since this device opened
}

// chatRow is what the chats table keeps of a chat beside its events. A
// deleted chat keeps its row, so a device that missed the deletion doesn't
// bring the chat back.
type chatRow struct {
	ID       string `gorm:"primaryKey"`
	Title    string
	TitledAt time.Time // when someone renamed it; zero while its first message titles it
	Deleted  bool
	Holder   string // its lease's
	Epoch    int64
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
	chats := &Chats{
		config:    c,
		db:        db,
		queued:    make(chan struct{}, 1),
		ready:     make(chan struct{}),
		statuses:  map[string]map[string]Status{},
		lastTurns: map[string]turnNews{},
		later:     map[string]map[string]Summary{},
		outdated:  map[string]bool{},
		arriving:  map[string]int{},
		awaited:   map[string]bool{},
		gaveBack:  map[string]string{},
	}
	if err := chats.migrate(); err != nil {
		chats.Close()
		return nil, err
	}
	if err := chats.prunePictures(context.Background()); err != nil {
		log.Printf("chats: couldn't prune the pictures: %v", err)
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
	if err := c.db.AutoMigrate(&chatRow{}, &Queued{}); err != nil {
		return err
	}
	// A database an older xenon wrote may hold the copies it made when it
	// split a chat. An empty table marks that they were dropped.
	const dropped = "fork_copies_dropped"
	if c.db.Migrator().HasTable(dropped) {
		return nil
	}
	if err := c.dropAllForkCopies(context.Background()); err != nil {
		return err
	}
	return c.db.Exec("CREATE TABLE " + dropped + " (done INTEGER)").Error
}

// Close closes chats.db.
func (c *Chats) Close() error {
	db, err := c.db.DB()
	if err != nil {
		return err
	}
	return db.Close()
}

// Pictures is the folder that keeps the pictures the chats' tools returned.
func (c *Chats) Pictures() string {
	return filepath.Join(c.config.Dir, "pictures")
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
		chats = append(chats, Chat{ID: s.ID(), Title: titles[s.ID()], Updated: s.LastUpdateTime(), Turn: c.turnOf(s.ID())})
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
	_, err := c.get(ctx, chat, 1)
	if errors.Is(err, session.ErrNotFound) {
		return errDeleted // the app renames only chats it listed, so another device deleted it
	}
	if err != nil {
		return err
	}
	if err := c.setTitle(ctx, chat, title, time.Now()); err != nil {
		return err
	}
	c.tellList(ctx)
	c.tellPeers(chat)
	return nil
}

func (c *Chats) setTitle(ctx context.Context, chat, title string, at time.Time) error {
	named := chatRow{ID: chat, Title: title, TitledAt: at.UTC()}
	keep := clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"title", "titled_at"})}
	return c.db.WithContext(ctx).Clauses(keep).Create(&named).Error
}

// Delete deletes chat and everything in it on every device.
func (c *Chats) Delete(ctx context.Context, chat string) error {
	if err := c.forget(ctx, chat); err != nil {
		return err
	}
	c.tellList(ctx)
	c.tellPeers(chat)
	return nil
}

// forget keeps that chat was deleted, then deletes its events and queue on
// this device once its turn has stopped. Marked first, the chat takes in
// nothing a peer copies after; under its lock, nothing copied in meanwhile
// is left behind.
func (c *Chats) forget(ctx context.Context, chat string) error {
	if err := c.markDeleted(ctx, chat); err != nil {
		return err
	}
	lock := c.chatLock(chat)
	lock.Lock()
	defer lock.Unlock()
	return c.dropChat(ctx, chat)
}

// forgetLocked is forget for a caller that holds the chat's lock.
func (c *Chats) forgetLocked(ctx context.Context, chat string) error {
	if err := c.markDeleted(ctx, chat); err != nil {
		return err
	}
	return c.dropChat(ctx, chat)
}

// markDeleted keeps that chat was deleted, then stops its turn here.
func (c *Chats) markDeleted(ctx context.Context, chat string) error {
	deleted := chatRow{ID: chat, Deleted: true}
	keep := clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"deleted"})}
	if err := c.db.WithContext(ctx).Clauses(keep).Create(&deleted).Error; err != nil {
		return err
	}
	stopping, cancel := context.WithTimeout(ctx, turnEndWait)
	c.stopAndWait(stopping, chat)
	cancel()
	return nil
}

// dropChat deletes chat's queue and events on this device.
func (c *Chats) dropChat(ctx context.Context, chat string) error {
	if err := c.db.WithContext(ctx).Delete(&Queued{}, "chat = ?", chat).Error; err != nil {
		return err
	}
	return c.events.Delete(ctx, &session.DeleteRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
}

func (c *Chats) deleted(ctx context.Context, chat string) (bool, error) {
	var rows []chatRow
	err := c.db.WithContext(ctx).Where("id = ? AND deleted", chat).Limit(1).Find(&rows).Error
	return len(rows) > 0, err
}

// get reads chat with its last events, or with all of them when last is 0,
// in turns.
func (c *Chats) get(ctx context.Context, chat string, last int) (session.Session, error) {
	got, err := c.Service().Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat, NumRecentEvents: last})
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
	untitled := clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"title"}),
		Where:     clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "chats.title = ''"}}},
	}
	created := c.db.WithContext(ctx).Clauses(untitled).Create(&first)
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
