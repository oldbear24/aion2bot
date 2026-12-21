package lfg

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store keeps server settings, posts and player profiles in SQLite. It is
// safe for concurrent use; every getter returns a copy. Read errors are
// logged and reported as "not found" so a hiccup never crashes a handler.
type Store struct {
	db *sql.DB
}

// Profile is what a player saved about themselves; the join form starts
// from it.
type Profile struct {
	UserID  string
	ClassID string
	RoleID  string
	CP      int
	// TimeZone is an IANA name such as "Europe/Prague"; empty means
	// guess from the player's Discord language.
	TimeZone string
	// Char is the player's in-game character name.
	Char string
	// SkipReminders turns off the ping shortly before a run starts.
	SkipReminders bool
	// Faction is the side the player's character is on; Server is its game
	// server, as they wrote it.
	Faction string
	Server  string
	// ByDM sends the player's pings about their runs by DM instead of in
	// the threads under the posts.
	ByDM bool
}

const schema = `
CREATE TABLE IF NOT EXISTS guilds (
	guild_id     TEXT PRIMARY KEY,
	guild_name   TEXT NOT NULL,
	channel_id   TEXT NOT NULL,
	ping_role_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS posts (
	id          TEXT PRIMARY KEY,
	leader_id   TEXT NOT NULL,
	leader_name TEXT NOT NULL,
	guild_id    TEXT NOT NULL,
	guild_name  TEXT NOT NULL,
	dungeon_id  TEXT NOT NULL,
	mode_id     TEXT NOT NULL,
	min_gs      INTEGER NOT NULL,
	looking_for TEXT NOT NULL,
	missing     INTEGER NOT NULL,
	start       TEXT NOT NULL,
	note        TEXT NOT NULL,
	status      TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	expires_at  INTEGER NOT NULL,
	closed_at   INTEGER NOT NULL,
	revision    INTEGER NOT NULL,
	pinged      TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS posts_by_leader ON posts (leader_id, status);
CREATE INDEX IF NOT EXISTS posts_by_status ON posts (status, expires_at);
CREATE TABLE IF NOT EXISTS players (
	post_id    TEXT NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
	user_id    TEXT NOT NULL,
	name       TEXT NOT NULL,
	class_id   TEXT NOT NULL,
	role_id    TEXT NOT NULL,
	gs         INTEGER NOT NULL,
	guild_id   TEXT NOT NULL,
	guild_name TEXT NOT NULL,
	accepted   INTEGER NOT NULL,
	position   INTEGER NOT NULL,
	PRIMARY KEY (post_id, user_id)
);
CREATE TABLE IF NOT EXISTS messages (
	message_id   TEXT PRIMARY KEY,
	post_id      TEXT NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
	guild_id     TEXT NOT NULL,
	channel_id   TEXT NOT NULL,
	ping_role_id TEXT NOT NULL,
	kind         TEXT NOT NULL DEFAULT 'card'
);
CREATE INDEX IF NOT EXISTS messages_by_post ON messages (post_id);
CREATE TABLE IF NOT EXISTS relays (
	message_id    TEXT PRIMARY KEY,
	source_id     TEXT NOT NULL,
	post_id       TEXT NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
	channel_id    TEXT NOT NULL,
	webhook_id    TEXT NOT NULL,
	webhook_token TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS relays_by_source ON relays (source_id);
CREATE INDEX IF NOT EXISTS relays_by_post ON relays (post_id);
CREATE TABLE IF NOT EXISTS relayed (
	source_id  TEXT PRIMARY KEY,
	post_id    TEXT NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
	guild_id   TEXT NOT NULL,
	channel_id TEXT NOT NULL,
	author_id  TEXT NOT NULL,
	author     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS relayed_by_post ON relayed (post_id);
CREATE TABLE IF NOT EXISTS reactions (
	message_id TEXT NOT NULL,
	emoji      TEXT NOT NULL,
	user_id    TEXT NOT NULL,
	source_id  TEXT NOT NULL,
	post_id    TEXT NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
	PRIMARY KEY (message_id, emoji, user_id)
);
CREATE INDEX IF NOT EXISTS reactions_by_source ON reactions (source_id, emoji);
CREATE INDEX IF NOT EXISTS reactions_by_post ON reactions (post_id);
CREATE TABLE IF NOT EXISTS webhooks (
	channel_id TEXT PRIMARY KEY,
	webhook_id TEXT NOT NULL,
	token      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS networks (
	id             TEXT PRIMARY KEY,
	name           TEXT NOT NULL,
	code           TEXT NOT NULL UNIQUE,
	owner_guild_id TEXT NOT NULL,
	created_at     INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS network_members (
	guild_id   TEXT PRIMARY KEY,
	network_id TEXT NOT NULL REFERENCES networks (id) ON DELETE CASCADE,
	guild_name TEXT NOT NULL,
	joined_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS members_by_network ON network_members (network_id);
CREATE TABLE IF NOT EXISTS profiles (
	user_id    TEXT PRIMARY KEY,
	class_id   TEXT NOT NULL,
	role_id    TEXT NOT NULL,
	gs         INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS runs (
	post_id    TEXT PRIMARY KEY,
	guild_id   TEXT NOT NULL,
	dungeon_id TEXT NOT NULL,
	mode_id    TEXT NOT NULL,
	status     TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	filled_at  INTEGER NOT NULL,
	players    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS runs_by_created ON runs (created_at);
CREATE TABLE IF NOT EXISTS alerts (
	user_id    TEXT PRIMARY KEY,
	guild_id   TEXT NOT NULL,
	lang       TEXT NOT NULL,
	dungeons   TEXT NOT NULL,
	choices    TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS alerts_by_guild ON alerts (guild_id);
CREATE TABLE IF NOT EXISTS blocks (
	scope      TEXT NOT NULL,
	user_id    TEXT NOT NULL,
	name       TEXT NOT NULL,
	blocked_by TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (scope, user_id)
);
CREATE INDEX IF NOT EXISTS blocks_by_user ON blocks (user_id);`

var postColumns = []string{
	"id", "leader_id", "leader_name", "guild_id", "guild_name", "dungeon_id", "mode_id", "min_gs", "looking_for",
	"missing", "start", "note", "status", "created_at", "expires_at", "closed_at", "revision", "pinged", "start_at",
	"leader_char", "filled_at", "reminded", "leader_class", "leader_role", "leader_gs", "rally", "size",
	"faction", "server", "hidden", "invites", "archived", "invited", "role_needs", "party_groups", "leader_group",
}

var (
	selectPost = "SELECT " + strings.Join(postColumns, ", ") + " FROM posts"
	upsertPost = func() string {
		set := make([]string, 0, len(postColumns)-1)
		for _, c := range postColumns[1:] {
			set = append(set, c+" = excluded."+c)
		}
		return "INSERT INTO posts (" + strings.Join(postColumns, ", ") + ") VALUES (?" +
			strings.Repeat(", ?", len(postColumns)-1) + ") ON CONFLICT (id) DO UPDATE SET " + strings.Join(set, ", ")
	}()
)

const activeStatuses = "('open', 'full')"

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// A single connection serializes all access, which is plenty for a bot
	// and makes every read-modify-write transaction atomic.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("upgrade database %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

// migrations upgrade databases made by earlier versions, in order. The
// database's user_version counts how many have run; new databases get
// the base schema and then every migration. New ones go at the end: a
// database runs only what comes after its count.
var migrations = []string{
	`ALTER TABLE guilds ADD COLUMN lang TEXT NOT NULL DEFAULT 'en'`,
	`ALTER TABLE posts ADD COLUMN start_at INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE profiles ADD COLUMN timezone TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE messages ADD COLUMN thread INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN leader_char TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE posts ADD COLUMN filled_at INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN reminded INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE players ADD COLUMN char_name TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE players ADD COLUMN reserve INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE profiles ADD COLUMN char_name TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE profiles ADD COLUMN skip_reminders INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN leader_class TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE posts ADD COLUMN leader_role TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE posts ADD COLUMN leader_gs INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN rally INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN size INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE runs ADD COLUMN unlimited INTEGER NOT NULL DEFAULT 0`,
	// Posts made before the leader picked what they play take it from
	// their profile.
	`UPDATE posts SET (leader_class, leader_role, leader_gs) =
		(SELECT class_id, role_id, gs FROM profiles WHERE profiles.user_id = posts.leader_id)
		WHERE leader_class = '' AND leader_id IN (SELECT user_id FROM profiles WHERE class_id != '')`,
	`ALTER TABLE posts ADD COLUMN faction TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE posts ADD COLUMN server TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE posts ADD COLUMN hidden TEXT NOT NULL DEFAULT '[]'`,
	`ALTER TABLE profiles ADD COLUMN faction TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE profiles ADD COLUMN server TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE posts ADD COLUMN invites TEXT NOT NULL DEFAULT '[]'`,
	`ALTER TABLE relays ADD COLUMN guild_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE relays ADD COLUMN quote TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE profiles ADD COLUMN by_dm INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN invited TEXT NOT NULL DEFAULT '[]'`,
	`ALTER TABLE alerts ADD COLUMN dm_refused INTEGER NOT NULL DEFAULT 0`,
	// The most players of each role a party took, which v1.22.0 had in place
	// of the roles it needs: no longer read.
	`ALTER TABLE posts ADD COLUMN role_limits TEXT NOT NULL DEFAULT '{}'`,
	`ALTER TABLE posts ADD COLUMN role_needs TEXT NOT NULL DEFAULT '{}'`,
	// Season 2 of the game checks Combat Power, in the hundreds of thousands,
	// where Season 1 checked a gear score of a few thousand. The gs columns
	// hold Combat Power now, so the gear scores in them go: next to a post's
	// Combat Power, they'd keep every player out.
	`UPDATE profiles SET gs = 0 WHERE gs < 10000`,
	`UPDATE players SET gs = 0 WHERE gs < 10000`,
	`UPDATE posts SET min_gs = 0 WHERE min_gs < 10000`,
	`UPDATE posts SET leader_gs = 0 WHERE leader_gs < 10000`,
	`ALTER TABLE posts ADD COLUMN party_groups INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE posts ADD COLUMN leader_group INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE players ADD COLUMN party_group INTEGER NOT NULL DEFAULT 0`,
}

var addColumn = regexp.MustCompile(`^ALTER TABLE (\w+) ADD COLUMN (\w+) `)

// migrate runs what comes after the database's count, and adds any column it
// doesn't have, whatever its count says. v1.8.0 put posts.rally among the
// migrations already released, so databases past that point never got it.
func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for n, m := range migrations {
		run := n >= version
		if add := addColumn.FindStringSubmatch(m); add != nil {
			var found int
			err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, add[1], add[2]).Scan(&found)
			if err != nil {
				return fmt.Errorf("migration %d: %w", n+1, err)
			}
			run = found == 0
			if run && n < version {
				log.Printf("store: adding the column %s.%s that an earlier upgrade skipped", add[1], add[2])
			}
		}
		if run {
			if _, err := db.Exec(m); err != nil {
				return fmt.Errorf("migration %d: %w", n+1, err)
			}
		}
		if n >= version {
			if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, n+1)); err != nil {
				return err
			}
		}
	}
	return nil
}

func orEnglish(lang string) string {
	if lang == "" {
		return "en"
	}
	return lang
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) SetGuild(cfg GuildConfig) error {
	_, err := s.db.Exec(`INSERT INTO guilds (guild_id, guild_name, channel_id, ping_role_id, lang) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (guild_id) DO UPDATE SET guild_name = excluded.guild_name,
			channel_id = excluded.channel_id, ping_role_id = excluded.ping_role_id, lang = excluded.lang`,
		cfg.GuildID, cfg.GuildName, cfg.ChannelID, cfg.PingRoleID, orEnglish(cfg.Lang))
	return err
}

func (s *Store) RemoveGuild(guildID string) bool {
	res, err := s.db.Exec(`DELETE FROM guilds WHERE guild_id = ?`, guildID)
	if err != nil {
		log.Printf("store: remove guild %s: %v", guildID, err)
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (s *Store) Guild(guildID string) (GuildConfig, bool) {
	g := GuildConfig{GuildID: guildID}
	err := s.db.QueryRow(`SELECT guild_name, channel_id, ping_role_id, lang FROM guilds WHERE guild_id = ?`, guildID).
		Scan(&g.GuildName, &g.ChannelID, &g.PingRoleID, &g.Lang)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("store: load guild %s: %v", guildID, err)
		}
		return GuildConfig{}, false
	}
	return g, true
}

func (s *Store) Guilds() []GuildConfig {
	rows, err := s.db.Query(`SELECT guild_id, guild_name, channel_id, ping_role_id, lang FROM guilds`)
	if err != nil {
		log.Printf("store: list guilds: %v", err)
		return nil
	}
	defer rows.Close()
	var out []GuildConfig
	for rows.Next() {
		var g GuildConfig
		if err := rows.Scan(&g.GuildID, &g.GuildName, &g.ChannelID, &g.PingRoleID, &g.Lang); err != nil {
			log.Printf("store: read guild: %v", err)
			return nil
		}
		out = append(out, g)
	}
	return out
}

func (s *Store) Post(id string) (Post, bool) {
	p, err := s.LoadPost(id)
	return p, err == nil
}

// LoadPost is Post for callers that act on a post being gone: ErrNotFound
// says it is, and any other error only that it can't be read now.
func (s *Store) LoadPost(id string) (Post, error) {
	p, err := loadPost(s.db, id)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			log.Printf("store: load post %s: %v", id, err)
		}
		return Post{}, err
	}
	return *p, nil
}

func (s *Store) ActivePostsByLeader(userID string) []Post {
	return s.postsWhere(`SELECT id FROM posts WHERE leader_id = ? AND status IN `+activeStatuses+` ORDER BY created_at, id`, userID)
}

func (s *Store) ActivePosts() []Post {
	return s.postsWhere(`SELECT id FROM posts WHERE status IN ` + activeStatuses + ` ORDER BY created_at, id`)
}

// ShownPosts lists the posts still on Discord: the open ones, and the ended
// ones until the cleanup deletes them a day after they end.
func (s *Store) ShownPosts() []Post {
	return s.postsWhere(`SELECT id FROM posts ORDER BY created_at, id`)
}

// PostsOf lists the posts still shown that a player leads or is on, in any
// way: in the party, waiting for the leader or as a reserve, and those they
// are invited to.
func (s *Store) PostsOf(userID string) []Post {
	return s.postsWhere(`SELECT id FROM posts WHERE leader_id = ? OR id IN (SELECT post_id FROM players WHERE user_id = ?)
		OR EXISTS (SELECT 1 FROM json_each(posts.invites) WHERE json_extract(value, '$.user_id') = ?)
		ORDER BY created_at, id`, userID, userID, userID)
}

func (s *Store) postsWhere(query string, args ...any) []Post {
	ids, err := queryIDs(s.db, query, args...)
	if err != nil {
		log.Printf("store: list posts: %v", err)
		return nil
	}
	var out []Post
	for _, id := range ids {
		if p, ok := s.Post(id); ok {
			out = append(out, p)
		}
	}
	return out
}

// CreatePost assigns the post an ID and stores it, unless the leader
// already has maxActive open posts.
func (s *Store) CreatePost(p Post, maxActive int) (Post, error) {
	err := s.inTx(func(tx *sql.Tx) error {
		var busy int
		err := tx.QueryRow(`SELECT COUNT(*) FROM posts WHERE leader_id = ? AND status IN `+activeStatuses, p.LeaderID).Scan(&busy)
		if err != nil {
			return err
		}
		if busy >= maxActive {
			return ErrTooManyPosts
		}
		for {
			p.ID = newID()
			var taken int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM posts WHERE id = ?`, p.ID).Scan(&taken); err != nil {
				return err
			}
			if taken == 0 {
				break
			}
		}
		return writePost(tx, &p)
	})
	if err != nil {
		return Post{}, err
	}
	return p.Clone(), nil
}

// UpdatePost runs fn on the stored post inside a transaction and only
// commits if fn succeeds, so a failed check never leaves a half-applied
// change. The returned post is the stored one, changed or not. Changes fn
// makes to Messages are not saved; use AddMessages and RemoveMessage. A
// post that ends is kept for the stats.
func (s *Store) UpdatePost(id string, fn func(p *Post) error) (Post, error) {
	return s.updatePost(id, func(_ *sql.Tx, p *Post) error { return fn(p) })
}

// ReopenPost puts an ended post back up, unless its leader already has
// maxActive open posts. It no longer counts as ended in the stats.
func (s *Store) ReopenPost(id string, maxActive int, ttl time.Duration, now time.Time) (Post, error) {
	return s.updatePost(id, func(tx *sql.Tx, p *Post) error {
		var busy int
		err := tx.QueryRow(`SELECT COUNT(*) FROM posts WHERE leader_id = ? AND status IN `+activeStatuses, p.LeaderID).Scan(&busy)
		if err != nil {
			return err
		}
		if busy >= maxActive && !p.Active() {
			return ErrTooManyPosts
		}
		if err := p.Reopen(ttl, now); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM runs WHERE post_id = ?`, p.ID)
		return err
	})
}

// RestorePost puts a post the bot lost back under its old ID, with the card
// it was read from, unless it exists after all (ErrStillOpen) or its leader
// already has maxActive open posts. It reports whether the post had ended,
// which no longer counts in the stats.
func (s *Store) RestorePost(p Post, card MessageRef, maxActive int) (Post, bool, error) {
	var stored *Post
	ended := false
	err := s.inTx(func(tx *sql.Tx) error {
		var taken, busy int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM posts WHERE id = ?`, p.ID).Scan(&taken); err != nil {
			return err
		}
		if taken > 0 {
			return ErrStillOpen
		}
		err := tx.QueryRow(`SELECT COUNT(*) FROM posts WHERE leader_id = ? AND status IN `+activeStatuses, p.LeaderID).Scan(&busy)
		if err != nil {
			return err
		}
		if busy >= maxActive {
			return ErrTooManyPosts
		}
		res, err := tx.Exec(`DELETE FROM runs WHERE post_id = ?`, p.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		ended = n > 0
		if err := writePost(tx, &p); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT OR REPLACE INTO messages (message_id, post_id, guild_id, channel_id, ping_role_id)
			VALUES (?, ?, ?, ?, ?)`, card.MessageID, p.ID, card.GuildID, card.ChannelID, card.PingRoleID)
		if err != nil {
			return err
		}
		stored, err = loadPost(tx, p.ID)
		return err
	})
	if err != nil {
		return Post{}, false, err
	}
	return *stored, ended, nil
}

// HandOverPost runs fn, which hands a post over to userID (see
// Post.HandOver), like UpdatePost, unless they already lead maxActive
// open posts.
func (s *Store) HandOverPost(id, userID string, maxActive int, fn func(p *Post) error) (Post, error) {
	return s.updatePost(id, func(tx *sql.Tx, p *Post) error {
		var busy int
		err := tx.QueryRow(`SELECT COUNT(*) FROM posts WHERE leader_id = ? AND status IN `+activeStatuses, userID).Scan(&busy)
		if err != nil {
			return err
		}
		if busy >= maxActive {
			return ErrTooManyPosts
		}
		return fn(p)
	})
}

func (s *Store) updatePost(id string, fn func(tx *sql.Tx, p *Post) error) (Post, error) {
	var result Post
	err := s.inTx(func(tx *sql.Tx) error {
		cur, err := loadPost(tx, id)
		if err != nil {
			return err
		}
		result = cur.Clone()
		next := cur.Clone()
		if err := fn(tx, &next); err != nil {
			return err
		}
		next.Revision++
		if err := writePost(tx, &next); err != nil {
			return err
		}
		if cur.Active() && !next.Active() {
			if err := recordRun(tx, &next); err != nil {
				return err
			}
		}
		result = next
		return nil
	})
	return result, err
}

// AddMessages records delivered copies of a post. It does not bump the
// revision because the post content did not change.
func (s *Store) AddMessages(id string, refs []MessageRef) (Post, bool) {
	var p *Post
	err := s.inTx(func(tx *sql.Tx) error {
		for _, m := range refs {
			_, err := tx.Exec(`INSERT OR REPLACE INTO messages (message_id, post_id, guild_id, channel_id, ping_role_id)
				VALUES (?, ?, ?, ?, ?)`, m.MessageID, id, m.GuildID, m.ChannelID, m.PingRoleID)
			if err != nil {
				return err
			}
		}
		var err error
		p, err = loadPost(tx, id)
		return err
	})
	if err != nil {
		log.Printf("store: save messages of post %s: %v", id, err)
		return Post{}, false
	}
	return *p, true
}

func (s *Store) RemoveMessage(id, messageID string) {
	if _, err := s.db.Exec(`DELETE FROM messages WHERE post_id = ? AND message_id = ?`, id, messageID); err != nil {
		log.Printf("store: forget message %s: %v", messageID, err)
	}
}

// RemoveMessagesIn forgets the copy of a post on one Discord server and
// the bot's messages in its thread.
func (s *Store) RemoveMessagesIn(id, guildID string) {
	if _, err := s.db.Exec(`DELETE FROM messages WHERE post_id = ? AND guild_id = ?`, id, guildID); err != nil {
		log.Printf("store: forget messages of post %s in guild %s: %v", id, guildID, err)
	}
}

// ExpireDue marks active posts past their expiry and returns their IDs.
func (s *Store) ExpireDue(now time.Time) []string {
	var ids []string
	err := s.inTx(func(tx *sql.Tx) error {
		var err error
		ids, err = queryIDs(tx, `SELECT id FROM posts WHERE status IN `+activeStatuses+` AND expires_at < ?`, millis(now))
		if err != nil || len(ids) == 0 {
			return err
		}
		_, err = tx.Exec(`UPDATE posts SET status = ?, closed_at = ?, revision = revision + 1
			WHERE status IN `+activeStatuses+` AND expires_at < ?`, StatusExpired, millis(now), millis(now))
		if err != nil {
			return err
		}
		for _, id := range ids {
			p, err := loadPost(tx, id)
			if err != nil {
				return err
			}
			if err := recordRun(tx, p); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("store: expire posts: %v", err)
		return nil
	}
	return ids
}

// DueReminders returns the active posts starting within the window that
// weren't due before, and marks them so each is reminded once. Players
// accepted after this were pinged with the start already.
func (s *Store) DueReminders(window time.Duration, now time.Time) []string {
	var ids []string
	err := s.inTx(func(tx *sql.Tx) error {
		var err error
		const due = ` WHERE status IN ` + activeStatuses + ` AND reminded = 0 AND start_at > ? AND start_at <= ?`
		args := []any{millis(now), millis(now.Add(window))}
		ids, err = queryIDs(tx, `SELECT id FROM posts`+due+` ORDER BY start_at, id`, args...)
		if err != nil || len(ids) == 0 {
			return err
		}
		_, err = tx.Exec(`UPDATE posts SET reminded = 1`+due, args...)
		return err
	})
	if err != nil {
		log.Printf("store: find due reminders: %v", err)
		return nil
	}
	return ids
}

// SetThread records that the bot started a thread under a copy of a post.
func (s *Store) SetThread(id, messageID string) {
	_, err := s.db.Exec(`UPDATE messages SET thread = 1 WHERE post_id = ? AND message_id = ? AND kind = 'card'`, id, messageID)
	if err != nil {
		log.Printf("store: save thread of post %s: %v", id, err)
	}
}

// AddReply records a message the bot posted in a thread under a post, so
// it is deleted together with the post. Before threads, these were
// replies in the channel.
func (s *Store) AddReply(id string, m MessageRef) {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO messages (message_id, post_id, guild_id, channel_id, ping_role_id, kind)
		VALUES (?, ?, ?, ?, '', 'reply')`, m.MessageID, id, m.GuildID, m.ChannelID)
	if err != nil {
		log.Printf("store: save reply of post %s: %v", id, err)
	}
}

// PostByThread finds the post whose card a thread was started from.
// Discord gives such a thread the ID of the card.
func (s *Store) PostByThread(threadID string) (Post, bool) {
	var id string
	err := s.db.QueryRow(`SELECT post_id FROM messages WHERE message_id = ? AND kind = 'card'`, threadID).Scan(&id)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("store: find post of thread %s: %v", threadID, err)
		}
		return Post{}, false
	}
	return s.Post(id)
}

// AddRelays records the copies of a player's message relayed to the
// threads on other servers, so edits, deletes and reactions can follow it.
func (s *Store) AddRelays(src Relayed, copies []Relay) {
	if len(copies) == 0 {
		return
	}
	err := s.inTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO relayed (source_id, post_id, guild_id, channel_id, author_id, author)
			VALUES (?, ?, ?, ?, ?, ?)`, src.MessageID, src.PostID, src.GuildID, src.ChannelID, src.AuthorID, src.Author)
		if err != nil {
			return err
		}
		for _, c := range copies {
			_, err := tx.Exec(`INSERT OR REPLACE INTO relays (message_id, source_id, post_id, guild_id, channel_id, webhook_id, webhook_token, quote)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, c.MessageID, src.MessageID, src.PostID, c.GuildID, c.ChannelID, c.Webhook.ID, c.Webhook.Token, c.Quote)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("store: save relays of message %s: %v", src.MessageID, err)
	}
}

// Relays lists the copies of a relayed message.
func (s *Store) Relays(sourceID string) []Relay {
	rows, err := s.db.Query(`SELECT message_id, guild_id, channel_id, webhook_id, webhook_token, quote FROM relays WHERE source_id = ?`, sourceID)
	if err != nil {
		log.Printf("store: list relays of message %s: %v", sourceID, err)
		return nil
	}
	defer rows.Close()
	var out []Relay
	for rows.Next() {
		var r Relay
		if err := rows.Scan(&r.MessageID, &r.GuildID, &r.ChannelID, &r.Webhook.ID, &r.Webhook.Token, &r.Quote); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// RelayGroup finds a relayed message and its copies from any one of them.
// Messages relayed before the bot recorded where they were written come
// with only their ID and post.
func (s *Store) RelayGroup(messageID string) (Relayed, []Relay, bool) {
	var src Relayed
	err := s.db.QueryRow(`SELECT source_id, post_id FROM relays WHERE message_id = ? OR source_id = ? LIMIT 1`,
		messageID, messageID).Scan(&src.MessageID, &src.PostID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("store: find relays of message %s: %v", messageID, err)
		}
		return Relayed{}, nil, false
	}
	err = s.db.QueryRow(`SELECT guild_id, channel_id, author_id, author FROM relayed WHERE source_id = ?`, src.MessageID).
		Scan(&src.GuildID, &src.ChannelID, &src.AuthorID, &src.Author)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("store: load relayed message %s: %v", src.MessageID, err)
	}
	return src, s.Relays(src.MessageID), true
}

// RemoveRelays forgets a relayed message, its copies and their reactions.
func (s *Store) RemoveRelays(sourceID string) {
	err := s.inTx(func(tx *sql.Tx) error {
		for _, table := range []string{"relays", "relayed", "reactions"} {
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE source_id = ?`, sourceID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("store: forget relays of message %s: %v", sourceID, err)
	}
}

// AddReaction records a reaction on a relayed message or one of its
// copies; src is the relayed message.
func (s *Store) AddReaction(src Relayed, r Reaction) {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO reactions (message_id, emoji, user_id, source_id, post_id) VALUES (?, ?, ?, ?, ?)`,
		r.MessageID, r.Emoji, r.UserID, src.MessageID, src.PostID)
	if err != nil {
		log.Printf("store: save reaction on message %s: %v", r.MessageID, err)
	}
}

func (s *Store) RemoveReaction(r Reaction) {
	_, err := s.db.Exec(`DELETE FROM reactions WHERE message_id = ? AND emoji = ? AND user_id = ?`, r.MessageID, r.Emoji, r.UserID)
	if err != nil {
		log.Printf("store: forget reaction on message %s: %v", r.MessageID, err)
	}
}

// Reactions lists the reactions with an emoji on a relayed message and
// its copies, or all their reactions when emoji is empty.
func (s *Store) Reactions(sourceID, emoji string) []Reaction {
	rows, err := s.db.Query(`SELECT message_id, emoji, user_id FROM reactions WHERE source_id = ? AND (? = '' OR emoji = ?)
		ORDER BY message_id, emoji, user_id`, sourceID, emoji, emoji)
	if err != nil {
		log.Printf("store: list reactions on message %s: %v", sourceID, err)
		return nil
	}
	defer rows.Close()
	var out []Reaction
	for rows.Next() {
		var r Reaction
		if err := rows.Scan(&r.MessageID, &r.Emoji, &r.UserID); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// ForgetReactions forgets the reactions with an emoji on a relayed message
// and its copies, or all their reactions when emoji is empty.
func (s *Store) ForgetReactions(sourceID, emoji string) {
	_, err := s.db.Exec(`DELETE FROM reactions WHERE source_id = ? AND (? = '' OR emoji = ?)`, sourceID, emoji, emoji)
	if err != nil {
		log.Printf("store: forget reactions on message %s: %v", sourceID, err)
	}
}

// Webhook is the webhook the bot relays players' messages through in a
// channel's threads.
func (s *Store) Webhook(channelID string) (Webhook, bool) {
	var w Webhook
	err := s.db.QueryRow(`SELECT webhook_id, token FROM webhooks WHERE channel_id = ?`, channelID).Scan(&w.ID, &w.Token)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("store: load webhook of channel %s: %v", channelID, err)
		}
		return Webhook{}, false
	}
	return w, true
}

func (s *Store) SetWebhook(channelID string, w Webhook) {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO webhooks (channel_id, webhook_id, token) VALUES (?, ?, ?)`, channelID, w.ID, w.Token)
	if err != nil {
		log.Printf("store: save webhook of channel %s: %v", channelID, err)
	}
}

func (s *Store) RemoveWebhook(channelID string) {
	if _, err := s.db.Exec(`DELETE FROM webhooks WHERE channel_id = ?`, channelID); err != nil {
		log.Printf("store: forget webhook of channel %s: %v", channelID, err)
	}
}

// EndedPost is a post due for deletion, with every message the bot posted
// for it: the copies of the card and the messages in their threads.
type EndedPost struct {
	ID       string
	Messages []MessageRef
}

// EndedBefore lists up to limit posts that ended before the cutoff, those
// that ended first first, leaving out the posts to skip.
func (s *Store) EndedBefore(cutoff time.Time, limit int, skip ...string) []EndedPost {
	not, args := notIn(skip)
	args = append([]any{millis(cutoff)}, append(args, limit)...)
	ids, err := queryIDs(s.db, `SELECT id FROM posts WHERE status NOT IN `+activeStatuses+` AND closed_at < ?`+not+`
		ORDER BY closed_at, id LIMIT ?`, args...)
	if err != nil {
		log.Printf("store: list ended posts: %v", err)
		return nil
	}
	out := make([]EndedPost, 0, len(ids))
	for _, id := range ids {
		out = append(out, EndedPost{ID: id, Messages: s.AllMessages(id)})
	}
	return out
}

// ArchiveDue lists up to limit ended posts whose threads aren't archived
// yet, those that ended first first, leaving out the posts to skip.
func (s *Store) ArchiveDue(limit int, skip ...string) []Post {
	not, args := notIn(skip)
	return s.postsWhere(`SELECT id FROM posts WHERE status NOT IN `+activeStatuses+` AND archived = 0`+not+`
		ORDER BY closed_at, id LIMIT ?`, append(args, limit)...)
}

// notIn is the condition that leaves the given posts out of a query, and
// its arguments.
func notIn(ids []string) (string, []any) {
	if len(ids) == 0 {
		return "", nil
	}
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	return ` AND id NOT IN (?` + strings.Repeat(", ?", len(ids)-1) + `)`, args
}

// MarkArchived records that the threads under a post that ended at
// closedAt are archived. It isn't a change to the post, so the revision
// stays. A post reopened since is left alone, even if it ended again: its
// threads are archived anew for its new end.
func (s *Store) MarkArchived(id string, closedAt time.Time) {
	_, err := s.db.Exec(`UPDATE posts SET archived = 1 WHERE id = ? AND status NOT IN `+activeStatuses+` AND closed_at = ?`,
		id, millis(closedAt))
	if err != nil {
		log.Printf("store: mark the threads of post %s archived: %v", id, err)
	}
}

// AllMessages lists every message the bot posted for a post: the copies of
// the card and the messages in their threads.
func (s *Store) AllMessages(id string) []MessageRef {
	rows, err := s.db.Query(`SELECT guild_id, channel_id, message_id, thread FROM messages WHERE post_id = ?`, id)
	if err != nil {
		log.Printf("store: list messages of post %s: %v", id, err)
		return nil
	}
	defer rows.Close()
	var out []MessageRef
	for rows.Next() {
		var m MessageRef
		if err := rows.Scan(&m.GuildID, &m.ChannelID, &m.MessageID, &m.Thread); err == nil {
			out = append(out, m)
		}
	}
	return out
}

// DeletePost forgets a post, its players and its message records.
func (s *Store) DeletePost(id string) {
	if _, err := s.db.Exec(`DELETE FROM posts WHERE id = ?`, id); err != nil {
		log.Printf("store: delete post %s: %v", id, err)
	}
}

func (s *Store) Profile(userID string) (Profile, bool) {
	p := Profile{UserID: userID}
	err := s.db.QueryRow(`SELECT class_id, role_id, gs, timezone, char_name, skip_reminders, faction, server, by_dm
		FROM profiles WHERE user_id = ?`, userID).
		Scan(&p.ClassID, &p.RoleID, &p.CP, &p.TimeZone, &p.Char, &p.SkipReminders, &p.Faction, &p.Server, &p.ByDM)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("store: load profile %s: %v", userID, err)
		}
		return Profile{}, false
	}
	return p, true
}

func (s *Store) SetProfile(p Profile) error {
	_, err := s.db.Exec(`INSERT INTO profiles (user_id, class_id, role_id, gs, timezone, char_name, skip_reminders, faction, server,
			by_dm, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET class_id = excluded.class_id, role_id = excluded.role_id,
			gs = excluded.gs, timezone = excluded.timezone, char_name = excluded.char_name,
			skip_reminders = excluded.skip_reminders, faction = excluded.faction, server = excluded.server,
			by_dm = excluded.by_dm, updated_at = excluded.updated_at`,
		p.UserID, p.ClassID, p.RoleID, p.CP, p.TimeZone, p.Char, p.SkipReminders, p.Faction, p.Server, p.ByDM, millis(time.Now()))
	return err
}

// ImportJSON copies server settings and posts from the JSON file used by
// earlier versions, then renames the file so it is imported only once.
func (s *Store) ImportJSON(path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var old struct {
		Guilds map[string]*GuildConfig `json:"guilds"`
		Posts  map[string]*Post        `json:"posts"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	err = s.inTx(func(tx *sql.Tx) error {
		ids := slices.Sorted(maps.Keys(old.Guilds))
		for _, id := range ids {
			g := old.Guilds[id]
			_, err := tx.Exec(`INSERT OR REPLACE INTO guilds (guild_id, guild_name, channel_id, ping_role_id, lang) VALUES (?, ?, ?, ?, ?)`,
				g.GuildID, g.GuildName, g.ChannelID, g.PingRoleID, orEnglish(g.Lang))
			if err != nil {
				return err
			}
		}
		// Earlier versions shared posts between every server, so the
		// imported servers stay linked to each other.
		if len(ids) > 1 {
			if err := importNetwork(tx, old.Guilds, ids); err != nil {
				return err
			}
		}
		for _, p := range old.Posts {
			if err := writePost(tx, p); err != nil {
				return err
			}
			for _, m := range p.Messages {
				_, err := tx.Exec(`INSERT OR REPLACE INTO messages (message_id, post_id, guild_id, channel_id, ping_role_id)
					VALUES (?, ?, ?, ?, ?)`, m.MessageID, p.ID, m.GuildID, m.ChannelID, m.PingRoleID)
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("import %s: %w", path, err)
	}
	return true, os.Rename(path, path+".imported")
}

func importNetwork(tx *sql.Tx, guilds map[string]*GuildConfig, ids []string) error {
	code, err := freeCode(tx)
	if err != nil {
		return err
	}
	id := newID()
	_, err = tx.Exec(`INSERT INTO networks (id, name, code, owner_guild_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, "Linked servers", code, ids[0], millis(time.Now()))
	if err != nil {
		return err
	}
	for _, g := range ids {
		if err := addMember(tx, id, g, guilds[g].GuildName); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) inTx(fn func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	// Also when fn panics: a transaction left open would keep the store's
	// only connection, and every later call would wait for it for good.
	// After the commit, this does nothing.
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// querier is satisfied by both *sql.DB and *sql.Tx.
type querier interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

func loadPost(q querier, id string) (*Post, error) {
	var p Post
	var lookingFor, pinged, hidden, invites, invited, roleNeeds string
	var created, expires, closed, startAt, filled int64
	err := q.QueryRow(selectPost+" WHERE id = ?", id).Scan(
		&p.ID, &p.LeaderID, &p.LeaderName, &p.GuildID, &p.GuildName, &p.DungeonID, &p.ModeID, &p.MinCP, &lookingFor,
		&p.Missing, &p.Start, &p.Note, &p.Status, &created, &expires, &closed, &p.Revision, &pinged, &startAt,
		&p.LeaderChar, &filled, &p.Reminded, &p.LeaderClass, &p.LeaderRole, &p.LeaderCP, &p.Rally, &p.Size,
		&p.Faction, &p.Server, &hidden, &invites, &p.Archived, &invited, &roleNeeds, &p.Groups, &p.LeaderGroup)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(lookingFor), &p.LookingFor); err != nil {
		return nil, fmt.Errorf("post %s looking_for: %w", id, err)
	}
	if err := json.Unmarshal([]byte(pinged), &p.Pinged); err != nil {
		return nil, fmt.Errorf("post %s pinged: %w", id, err)
	}
	if err := json.Unmarshal([]byte(hidden), &p.Hidden); err != nil {
		return nil, fmt.Errorf("post %s hidden: %w", id, err)
	}
	if err := json.Unmarshal([]byte(invites), &p.Invites); err != nil {
		return nil, fmt.Errorf("post %s invites: %w", id, err)
	}
	if err := json.Unmarshal([]byte(invited), &p.Invited); err != nil {
		return nil, fmt.Errorf("post %s invited: %w", id, err)
	}
	if err := json.Unmarshal([]byte(roleNeeds), &p.RoleNeeds); err != nil {
		return nil, fmt.Errorf("post %s role_needs: %w", id, err)
	}
	p.RoleNeeds = CleanNeeds(p.RoleNeeds)
	p.CreatedAt, p.ExpiresAt, p.ClosedAt = fromMillis(created), fromMillis(expires), fromMillis(closed)
	p.StartAt, p.FilledAt = fromMillis(startAt), fromMillis(filled)

	rows, err := q.Query(`SELECT user_id, name, class_id, role_id, gs, guild_id, guild_name, char_name, party_group, accepted, reserve
		FROM players WHERE post_id = ? ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pl Player
		var accepted, reserve bool
		if err := rows.Scan(&pl.UserID, &pl.Name, &pl.ClassID, &pl.RoleID, &pl.CP, &pl.GuildID, &pl.GuildName, &pl.Char,
			&pl.Group, &accepted, &reserve); err != nil {
			return nil, err
		}
		switch {
		case accepted:
			p.Accepted = append(p.Accepted, pl)
		case reserve:
			p.Reserves = append(p.Reserves, pl)
		default:
			p.Applicants = append(p.Applicants, pl)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	msgs, err := q.Query(`SELECT guild_id, channel_id, message_id, ping_role_id, thread FROM messages
		WHERE post_id = ? AND kind = 'card' ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	defer msgs.Close()
	for msgs.Next() {
		var m MessageRef
		if err := msgs.Scan(&m.GuildID, &m.ChannelID, &m.MessageID, &m.PingRoleID, &m.Thread); err != nil {
			return nil, err
		}
		p.Messages = append(p.Messages, m)
	}
	return &p, msgs.Err()
}

// writePost saves the post row and its players; message refs are kept as
// they are. Party members without a group get one first (see PlaceGroups).
func writePost(tx *sql.Tx, p *Post) error {
	p.PlaceGroups()
	lookingFor, err := json.Marshal(p.LookingFor)
	if err != nil {
		return err
	}
	pinged, err := json.Marshal(append([]string{}, p.Pinged...))
	if err != nil {
		return err
	}
	hidden, err := json.Marshal(append([]string{}, p.Hidden...))
	if err != nil {
		return err
	}
	invites, err := json.Marshal(append([]Invite{}, p.Invites...))
	if err != nil {
		return err
	}
	invited, err := json.Marshal(append([]string{}, p.Invited...))
	if err != nil {
		return err
	}
	needs := CleanNeeds(p.RoleNeeds)
	if needs == nil {
		needs = map[string]int{}
	}
	roleNeeds, err := json.Marshal(needs)
	if err != nil {
		return err
	}
	_, err = tx.Exec(upsertPost,
		p.ID, p.LeaderID, p.LeaderName, p.GuildID, p.GuildName, p.DungeonID, p.ModeID, p.MinCP, string(lookingFor),
		p.Missing, p.Start, p.Note, p.Status, millis(p.CreatedAt), millis(p.ExpiresAt), millis(p.ClosedAt), p.Revision,
		string(pinged), millis(p.StartAt), p.LeaderChar, millis(p.FilledAt), p.Reminded, p.LeaderClass, p.LeaderRole,
		p.LeaderCP, p.Rally, p.Size, p.Faction, p.Server, string(hidden), string(invites), p.Archived, string(invited),
		string(roleNeeds), p.Groups, p.LeaderGroup)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM players WHERE post_id = ?`, p.ID); err != nil {
		return err
	}
	position := 0
	for _, group := range []struct {
		players           []Player
		accepted, reserve bool
	}{{p.Accepted, true, false}, {p.Applicants, false, false}, {p.Reserves, false, true}} {
		for _, pl := range group.players {
			position++
			_, err := tx.Exec(`INSERT INTO players (post_id, user_id, name, class_id, role_id, gs, guild_id, guild_name, char_name,
				party_group, accepted, reserve, position) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				p.ID, pl.UserID, pl.Name, pl.ClassID, pl.RoleID, pl.CP, pl.GuildID, pl.GuildName, pl.Char,
				pl.Group, group.accepted, group.reserve, position)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func queryIDs(q querier, query string, args ...any) ([]string, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func newID() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 6)
	rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
