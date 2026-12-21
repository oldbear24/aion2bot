// Package lfg holds the raid "looking for group" posts and the per-server
// settings, and persists them to SQLite.
package lfg

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

type Status string

const (
	StatusOpen    Status = "open"
	StatusFull    Status = "full"
	StatusClosed  Status = "closed"
	StatusExpired Status = "expired"
)

// MaxApplicants keeps the leader's accept menu within Discord's 25-option limit.
const MaxApplicants = 25

// MaxInvites keeps the open invitations of a post, and the leader's menu to
// withdraw them, within the same limit.
const MaxInvites = 25

var (
	ErrNotFound       = errors.New("post not found")
	ErrNotOpen        = errors.New("post is not open")
	ErrIsLeader       = errors.New("user is the post leader")
	ErrAlreadyJoined  = errors.New("user already joined")
	ErrNotInParty     = errors.New("user is not on this post")
	ErrTooManyJoined  = errors.New("too many applicants")
	ErrTooManyPosts   = errors.New("leader has too many open posts")
	ErrCombatPower    = errors.New("Combat Power below the post's requirement")
	ErrStillOpen      = errors.New("post has not ended")
	ErrPartyTooBig    = errors.New("party doesn't fit the dungeon")
	ErrNotRally       = errors.New("post is not a rally")
	ErrNothingWanted  = errors.New("post must look for someone")
	ErrInvitedAlready = errors.New("user is invited already")
	ErrTooManyInvites = errors.New("too many open invitations")
	ErrRally          = errors.New("a rally needs no roles")
	ErrNeedsTooMany   = errors.New("the roles needed take more players than the party misses")
	ErrNoGroups       = errors.New("the party doesn't split into groups")
)

// GuildConfig is where a server wants LFG posts delivered.
type GuildConfig struct {
	GuildID    string `json:"guild_id"`
	GuildName  string `json:"guild_name"`
	ChannelID  string `json:"channel_id"`
	PingRoleID string `json:"ping_role_id,omitempty"`
	// Lang is the language of the posts in this server's channel.
	Lang string `json:"lang,omitempty"`
}

type Player struct {
	UserID    string `json:"user_id"`
	Name      string `json:"name"`
	ClassID   string `json:"class_id"`
	RoleID    string `json:"role_id,omitempty"`
	CP        int    `json:"gs,omitempty"`
	GuildID   string `json:"guild_id,omitempty"`
	GuildName string `json:"guild_name,omitempty"`
	// Char is the player's in-game character name, for the invite.
	Char string `json:"char,omitempty"`
	// Group is the party member's group, counted from one, on a post whose
	// party splits into groups; zero otherwise, and for the players waiting
	// and the reserves.
	Group int `json:"group,omitempty"`
}

// MessageRef is one copy of a post in one server's LFG channel.
type MessageRef struct {
	GuildID    string `json:"guild_id"`
	ChannelID  string `json:"channel_id"`
	MessageID  string `json:"message_id"`
	PingRoleID string `json:"ping_role_id,omitempty"`
	// Thread is set when the bot started a thread under the card. Discord
	// gives such a thread the ID of the message it was started from.
	Thread bool `json:"thread,omitempty"`
}

// Invite is a player the leader invited to a post. Once they join, they
// are in the party straight away, whatever the post is looking for and
// asks for Combat Power.
type Invite struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	// GuildID is the Discord server they were invited on, where they
	// join from unless they join from another.
	GuildID string `json:"guild_id,omitempty"`
}

// Webhook is a channel webhook the bot created; it can post in the
// channel's threads under any name and avatar.
type Webhook struct {
	ID    string
	Token string
}

// Relay is a copy of a player's thread message in the thread on another
// server. Webhook is zero when the bot posted the copy itself. Quote is
// the line a copy of a reply starts with, which shows what it answers;
// edits keep it.
type Relay struct {
	GuildID   string
	ChannelID string
	MessageID string
	Webhook   Webhook
	Quote     string
}

// Relayed is a player's thread message the bot relayed: where they wrote
// it, and their name as the copies show it.
type Relayed struct {
	PostID    string
	GuildID   string
	ChannelID string
	MessageID string
	AuthorID  string
	Author    string
}

// Reaction is a player's reaction, or the bot's, on a relayed message or
// one of its copies.
type Reaction struct {
	MessageID string
	Emoji     string
	UserID    string
}

type Post struct {
	ID         string `json:"id"`
	LeaderID   string `json:"leader_id"`
	LeaderName string `json:"leader_name"`
	// LeaderChar is the leader's in-game character name.
	LeaderChar string `json:"leader_char,omitempty"`
	// LeaderClass, LeaderRole and LeaderCP are what the leader plays in
	// the party; the class is empty when they didn't say.
	LeaderClass string `json:"leader_class_id,omitempty"`
	LeaderRole  string `json:"leader_role_id,omitempty"`
	LeaderCP    int    `json:"leader_gs,omitempty"`
	GuildID     string `json:"guild_id"`
	GuildName   string `json:"guild_name"`
	DungeonID   string `json:"dungeon_id"`
	ModeID      string `json:"mode_id,omitempty"`
	MinCP       int    `json:"min_gs,omitempty"`
	// LookingFor holds role IDs, class IDs, or just "any". It keeps its old
	// JSON name so posts saved before roles existed still load.
	LookingFor []string `json:"class_ids"`
	// Missing is how many players a dungeon party still needs. Rallies
	// leave it at zero and count Size instead.
	Missing int `json:"missing"`
	// Rally is set for an Abyss event or invasion: players join the group
	// straight away, without the leader accepting them.
	Rally bool `json:"rally,omitempty"`
	// Size caps a rally at that many players, the leader included. Zero
	// means no limit.
	Size int `json:"size,omitempty"`
	// Start is free text from posts made before the start time picker.
	Start string `json:"start,omitempty"`
	// StartAt is when the run starts; zero means as soon as the party is
	// full.
	StartAt   time.Time `json:"start_at"`
	Note      string    `json:"note,omitempty"`
	Status    Status    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	ClosedAt  time.Time `json:"closed_at"`
	// Revision increases on every change so callers can tell whether a
	// rendered copy is stale.
	Revision   int      `json:"revision"`
	Applicants []Player `json:"applicants"`
	Accepted   []Player `json:"accepted"`
	// Reserves joined while the party was full. When a party member
	// leaves, the first reserve with their role takes the slot.
	Reserves []Player     `json:"reserves,omitempty"`
	Messages []MessageRef `json:"messages"`
	// Pinged lists users already notified about this post; later changes
	// only edit the card silently.
	Pinged []string `json:"pinged,omitempty"`
	// FilledAt is when the party was first full, for the stats.
	FilledAt time.Time `json:"filled_at"`
	// Reminded is set once the reminder before the start is due, whether
	// or not anyone was reminded.
	Reminded bool `json:"reminded,omitempty"`
	// Archived is set once the threads under an ended post are archived.
	// Reopening the post clears it.
	Archived bool `json:"archived,omitempty"`
	// Faction is the side the post is for; only its players can join.
	// Empty means anyone.
	Faction string `json:"faction,omitempty"`
	// Server is the game server a rally gathers on, as the leader wrote
	// it. The Abyss pairs each server with one of the other faction, so a
	// rally takes players from its own server only. Empty means any.
	Server string `json:"server,omitempty"`
	// Hidden lists the Discord servers whose moderators took the post off
	// their channel; it isn't sent there again.
	Hidden []string `json:"hidden,omitempty"`
	// Invites are the players the leader invited who haven't joined yet.
	Invites []Invite `json:"invites,omitempty"`
	// Invited lists everyone who was sent an invitation to this post, also
	// those whose invitation was withdrawn or used: they aren't sent
	// another one.
	Invited []string `json:"invited,omitempty"`
	// RoleNeeds is how many players of a role a dungeon party needs at
	// least, the leader included, by role ID. The party holds places for
	// them: a player who would take one plays a role still needed instead,
	// if their class fills one, or else joins as a reserve (see Fit).
	// Rallies have none.
	RoleNeeds map[string]int `json:"role_needs,omitempty"`
	// Groups is how many groups the party splits into in the game, like the
	// two parties of a raid; zero when it doesn't. Every party member is in
	// one of them (see PlaceGroups), and the leader moves them between them.
	// Rallies have none.
	Groups int `json:"groups,omitempty"`
	// LeaderGroup is the leader's group, as Player.Group is a party
	// member's.
	LeaderGroup int `json:"leader_group,omitempty"`
}

// Roles is what a post needs to know about the classes for the roles it
// needs. The bot's knows them from game.json; nil counts the role each
// player picked, and switches nobody to another.
type Roles interface {
	// RoleOf is the role a player counts as in a post's party: a class
	// that only stands in for a role, like a Chanter healing beside a
	// Cleric, counts as its main one.
	RoleOf(p *Post, pl Player) string
	// Instead lists the other roles a player's class fills, which they
	// could switch to, best first: a Chanter's healing for its DPS.
	Instead(p *Post, pl Player) []string
}

func (p *Post) Active() bool { return p.Status == StatusOpen || p.Status == StatusFull }

func (p *Post) Clone() Post {
	c := *p
	c.LookingFor = slices.Clone(p.LookingFor)
	c.Applicants = slices.Clone(p.Applicants)
	c.Accepted = slices.Clone(p.Accepted)
	c.Reserves = slices.Clone(p.Reserves)
	c.Messages = slices.Clone(p.Messages)
	c.Pinged = slices.Clone(p.Pinged)
	c.Hidden = slices.Clone(p.Hidden)
	c.Invites = slices.Clone(p.Invites)
	c.Invited = slices.Clone(p.Invited)
	c.RoleNeeds = maps.Clone(p.RoleNeeds)
	return c
}

// Hide keeps the post off a Discord server from now on. It reports
// whether the post was shown there before.
func (p *Post) Hide(guildID string) bool {
	if slices.Contains(p.Hidden, guildID) {
		return false
	}
	p.Hidden = append(p.Hidden, guildID)
	return true
}

func (p *Post) HiddenIn(guildID string) bool { return slices.Contains(p.Hidden, guildID) }

// MarkPinged records that a user was notified about this post and reports
// whether this is the first time.
func (p *Post) MarkPinged(userID string) bool {
	if slices.Contains(p.Pinged, userID) {
		return false
	}
	p.Pinged = append(p.Pinged, userID)
	return true
}

// MessageIn returns the copy of the post in a server's LFG channel.
func (p *Post) MessageIn(guildID string) (MessageRef, bool) {
	for _, m := range p.Messages {
		if m.GuildID == guildID {
			return m, true
		}
	}
	return MessageRef{}, false
}

// People is everyone on the post: the party, the players waiting and
// the reserves.
func (p *Post) People() []Player { return slices.Concat(p.Party(), p.Applicants, p.Reserves) }

// Party is the leader followed by the players they accepted.
func (p *Post) Party() []Player { return slices.Concat([]Player{p.Leader()}, p.Accepted) }

// Leader is the post's leader as a player.
func (p *Post) Leader() Player {
	return Player{UserID: p.LeaderID, Name: p.LeaderName, ClassID: p.LeaderClass, RoleID: p.LeaderRole, CP: p.LeaderCP,
		GuildID: p.GuildID, GuildName: p.GuildName, Char: p.LeaderChar, Group: p.LeaderGroup}
}

// ShowCharacter puts a player's character name and Combat Power on the post,
// wherever they are on it, the leader included: on their entries of one of
// the given characters (named ignoring case), or of none. An empty name or
// a zero Combat Power keeps what an entry has. It reports whether anything
// changed.
func (p *Post) ShowCharacter(userID string, of []string, char string, cp int) bool {
	changed := false
	show := func(entryChar *string, entryCP *int) {
		if *entryChar != "" && !slices.ContainsFunc(of, func(c string) bool { return strings.EqualFold(c, *entryChar) }) {
			return
		}
		if char != "" && *entryChar != char {
			*entryChar, changed = char, true
		}
		if cp > 0 && *entryCP != cp {
			*entryCP, changed = cp, true
		}
	}
	if p.LeaderID == userID {
		show(&p.LeaderChar, &p.LeaderCP)
	}
	for _, list := range [][]Player{p.Applicants, p.Accepted, p.Reserves} {
		for i := range list {
			if list[i].UserID == userID {
				show(&list[i].Char, &list[i].CP)
			}
		}
	}
	return changed
}

// Plays reports whether a player is on the post as the named character,
// ignoring case.
func (p *Post) Plays(userID, char string) bool {
	return char != "" && slices.ContainsFunc(p.People(), func(pl Player) bool {
		return pl.UserID == userID && strings.EqualFold(pl.Char, char)
	})
}

func (p *Post) Has(userID string) bool {
	return indexOf(p.Applicants, userID) >= 0 || indexOf(p.Accepted, userID) >= 0 || p.IsReserve(userID)
}

func (p *Post) IsReserve(userID string) bool { return indexOf(p.Reserves, userID) >= 0 }

func (p *Post) InParty(userID string) bool { return indexOf(p.Accepted, userID) >= 0 }

// Waiting is everyone the leader can still accept: the applicants, then
// the reserves.
func (p *Post) Waiting() []Player { return slices.Concat(p.Applicants, p.Reserves) }

// Crowded reports whether too many players are waiting for anyone else to
// join.
func (p *Post) Crowded() bool { return len(p.Applicants)+len(p.Reserves) >= MaxApplicants }

// GuildIDs lists the servers that have a copy of the post.
func (p *Post) GuildIDs() []string {
	ids := make([]string, 0, len(p.Messages))
	for _, m := range p.Messages {
		ids = append(ids, m.GuildID)
	}
	return ids
}

func (p *Post) InGuild(guildID string) bool {
	return slices.ContainsFunc(p.Messages, func(m MessageRef) bool { return m.GuildID == guildID })
}

// AddApplicant puts a player on the post: on the list for the leader while
// the party has room for them, or among the reserves once it is full or
// every place left is held for roles they can't play. A player whose role
// would take such a place switches to a role still needed, if they can
// (see Fit). A player the leader invited goes straight into the party
// while it has room, whatever their Combat Power, and their invitation is
// used up.
func (p *Post) AddApplicant(pl Player, roles Roles) error { return p.join(pl, false, roles) }

// AddReserve puts a player among the reserves of a dungeon party, even one
// with room: they move up when a player with their role leaves, or the
// leader accepts them. A rally, which takes players straight in, takes
// them as AddApplicant does.
func (p *Post) AddReserve(pl Player, roles Roles) error { return p.join(pl, true, roles) }

func (p *Post) join(pl Player, reserve bool, roles Roles) error {
	reserve = reserve && !p.Rally
	invited := p.IsInvited(pl.UserID)
	switch {
	case !p.Active():
		return ErrNotOpen
	case pl.UserID == p.LeaderID:
		return ErrIsLeader
	case p.Has(pl.UserID):
		return ErrAlreadyJoined
	case p.Crowded() && (reserve || !p.TakesStraightIn(pl.UserID)):
		return ErrTooManyJoined
	case pl.CP < p.MinCP && !invited:
		return ErrCombatPower
	}
	// Before the invitation is used up: it lets a player switch to any
	// role their class fills.
	fitted, fits := p.Fit(pl, roles)
	p.Uninvite(pl.UserID)
	switch {
	case reserve || p.Status == StatusFull:
		p.Reserves = append(p.Reserves, pl)
	case p.Rally:
		p.Accepted = append(p.Accepted, pl)
		p.refreshStatus()
	case !fits:
		p.Reserves = append(p.Reserves, pl)
	case invited:
		p.Accepted = append(p.Accepted, fitted)
		p.Missing--
		p.refreshStatus()
	default:
		p.Applicants = append(p.Applicants, fitted)
	}
	return nil
}

// TakesStraightIn reports whether a player who joins now goes straight
// into the party: the party has room, and it is a rally, or the leader
// invited them.
func (p *Post) TakesStraightIn(userID string) bool {
	return p.Status == StatusOpen && (p.Rally || p.IsInvited(userID))
}

// Invite asks a player to join an open post; once they do, they are in
// the party while it has room.
func (p *Post) Invite(inv Invite) error {
	switch {
	case !p.Active():
		return ErrNotOpen
	case inv.UserID == p.LeaderID:
		return ErrIsLeader
	case p.Has(inv.UserID):
		return ErrAlreadyJoined
	case p.IsInvited(inv.UserID):
		return ErrInvitedAlready
	case len(p.Invites) >= MaxInvites:
		return ErrTooManyInvites
	}
	p.Invites = append(p.Invites, inv)
	return nil
}

// MarkInvited records that a user was sent an invitation to this post and
// reports whether this is the first time. A leader who withdraws an
// invitation and invites the player again doesn't message them twice.
func (p *Post) MarkInvited(userID string) bool {
	if slices.Contains(p.Invited, userID) {
		return false
	}
	p.Invited = append(p.Invited, userID)
	return true
}

// InviteOf is a player's invitation to the post, if they have one.
func (p *Post) InviteOf(userID string) (Invite, bool) {
	i := slices.IndexFunc(p.Invites, func(inv Invite) bool { return inv.UserID == userID })
	if i < 0 {
		return Invite{}, false
	}
	return p.Invites[i], true
}

func (p *Post) IsInvited(userID string) bool {
	_, ok := p.InviteOf(userID)
	return ok
}

// Uninvite withdraws a player's invitation and reports whether they had
// one.
func (p *Post) Uninvite(userID string) bool {
	n := len(p.Invites)
	p.Invites = slices.DeleteFunc(p.Invites, func(inv Invite) bool { return inv.UserID == userID })
	return len(p.Invites) < n
}

// Accept moves applicants or reserves into the party until no slots are
// left and returns the players that were actually accepted, as the role
// they play there: a player whose role would take a place held for
// another switches to a role still needed, if they can (see Fit), or else
// stays where they are.
func (p *Post) Accept(userIDs []string, roles Roles) ([]Player, error) {
	if !p.Active() {
		return nil, ErrNotOpen
	}
	var accepted []Player
	for _, id := range userIDs {
		if p.Missing == 0 {
			break
		}
		pl, ok := p.WaitingPlayer(id)
		if !ok {
			continue
		}
		if pl, ok = p.Fit(pl, roles); !ok {
			continue
		}
		p.takeWaiting(id)
		p.Accepted = append(p.Accepted, pl)
		p.Missing--
		accepted = append(accepted, pl)
	}
	p.refreshStatus()
	return accepted, nil
}

// Removal is a player taken off a post.
type Removal struct {
	Player      Player
	WasAccepted bool
	WasReserve  bool
	// Promoted is the reserve who took the freed slot in the party.
	Promoted *Player
}

// Remove drops a player from the post. An accepted player's slot goes to
// the first reserve with the same role, who takes their group too, or in a
// rally to the first reserve; without one, it opens again.
func (p *Post) Remove(userID string) (Removal, bool) {
	reserve := p.IsReserve(userID)
	if pl, ok := p.takeWaiting(userID); ok {
		return Removal{Player: pl, WasReserve: reserve}, true
	}
	i := indexOf(p.Accepted, userID)
	if i < 0 {
		return Removal{}, false
	}
	r := Removal{Player: p.Accepted[i], WasAccepted: true}
	p.Accepted = slices.Delete(p.Accepted, i, i+1)
	if j := slices.IndexFunc(p.Reserves, func(res Player) bool { return p.Rally || res.RoleID == r.Player.RoleID }); j >= 0 {
		promoted := p.Reserves[j]
		promoted.Group = r.Player.Group
		p.Reserves = slices.Delete(p.Reserves, j, j+1)
		p.Accepted = append(p.Accepted, promoted)
		r.Promoted = &promoted
	} else if !p.Rally {
		p.Missing++
	}
	p.refreshStatus()
	return r, true
}

// WaitingPlayer finds a player among the applicants or the reserves.
func (p *Post) WaitingPlayer(userID string) (Player, bool) {
	waiting := p.Waiting()
	if i := indexOf(waiting, userID); i >= 0 {
		return waiting[i], true
	}
	return Player{}, false
}

// RoleCount is how many players in the party count as role.
func (p *Post) RoleCount(role string, roles Roles) int {
	n := 0
	for _, pl := range p.Party() {
		if roleIn(p, pl, roles) == role {
			n++
		}
	}
	return n
}

// StillNeeded is how many more players of each role the party needs, by
// role ID, and how many in all: those its RoleNeeds ask for, past the ones
// already in it. A rally needs none.
func (p *Post) StillNeeded(roles Roles) (map[string]int, int) {
	if p.Rally || len(p.RoleNeeds) == 0 {
		return nil, 0
	}
	out, total := map[string]int{}, 0
	for role, need := range p.RoleNeeds {
		if n := need - p.RoleCount(role, roles); n > 0 {
			out[role] = n
			total += n
		}
	}
	return out, total
}

// Held reports whether a player who isn't in the party yet would take, as
// what they bring, one of the places it holds for the roles it still
// needs: with them in it, fewer players would be missing than those roles
// need, and they fill none of them.
func (p *Post) Held(pl Player, roles Roles) bool {
	_, before := p.StillNeeded(roles)
	if before == 0 {
		return false
	}
	with := *p
	with.Accepted = append(slices.Clone(p.Accepted), pl)
	_, after := with.StillNeeded(roles)
	return after >= before && after > p.Missing-1
}

// Fit is a player who isn't in the party yet as they would get into it: as
// the role they picked, unless that takes a place held for a role still
// needed; then as the first role they could switch to that doesn't. It
// reports false when none does.
func (p *Post) Fit(pl Player, roles Roles) (Player, bool) {
	if !p.Held(pl, roles) {
		return pl, true
	}
	if roles != nil {
		for _, role := range roles.Instead(p, pl) {
			other := pl
			other.RoleID = role
			if !p.Held(other, roles) {
				return other, true
			}
		}
	}
	return pl, false
}

func roleIn(p *Post, pl Player, roles Roles) string {
	if roles == nil {
		return pl.RoleID
	}
	return roles.RoleOf(p, pl)
}

// takeWaiting removes a player from the applicants or the reserves.
func (p *Post) takeWaiting(userID string) (Player, bool) {
	for _, list := range []*[]Player{&p.Applicants, &p.Reserves} {
		if i := indexOf(*list, userID); i >= 0 {
			pl := (*list)[i]
			*list = slices.Delete(*list, i, i+1)
			return pl, true
		}
	}
	return Player{}, false
}

// AdjustMissing lets the leader account for players found outside the bot.
func (p *Post) AdjustMissing(delta, maxMissing int) error {
	if !p.Active() {
		return ErrNotOpen
	}
	p.Missing = max(0, min(maxMissing, p.Missing+delta))
	p.refreshStatus()
	return nil
}

// SetDetails changes the minimum Combat Power, start and note of an active
// post. Players already on it stay, whatever their Combat Power. A new start
// moves the expiry to ttl after it, or after now for a run without one,
// and gets a reminder of its own.
func (p *Post) SetDetails(minCP int, startAt time.Time, note string, ttl time.Duration, now time.Time) error {
	if !p.Active() {
		return ErrNotOpen
	}
	p.MinCP, p.Note = minCP, note
	if !startAt.Equal(p.StartAt) {
		p.StartAt, p.Start, p.Reminded = startAt, "", false
		p.ExpiresAt = now.Add(ttl)
		if startAt.After(now) {
			p.ExpiresAt = startAt.Add(ttl)
		}
	}
	return nil
}

// SetLookingFor changes the roles and classes an active post asks for.
// Players already on it stay, whatever they bring.
func (p *Post) SetLookingFor(ids []string) error {
	switch {
	case !p.Active():
		return ErrNotOpen
	case len(ids) == 0:
		return ErrNothingWanted
	}
	p.LookingFor = slices.Clone(ids)
	return nil
}

// SetRoleNeeds changes how many players of each role a dungeon party needs
// at least, the leader included; below one is none. The players it needs
// yet can't be more than it misses. Players already in it stay, and the
// leader can accept the players waiting once a lower need frees places.
func (p *Post) SetRoleNeeds(needs map[string]int, roles Roles) error {
	switch {
	case !p.Active():
		return ErrNotOpen
	case p.Rally:
		return ErrRally
	}
	with := *p
	with.RoleNeeds = CleanNeeds(needs)
	if _, total := with.StillNeeded(roles); total > p.Missing {
		return ErrNeedsTooMany
	}
	p.RoleNeeds = with.RoleNeeds
	return nil
}

// CleanNeeds drops the roles needed below one, and is nil without any.
func CleanNeeds(needs map[string]int) map[string]int {
	out := maps.Clone(needs)
	maps.DeleteFunc(out, func(_ string, n int) bool { return n < 1 })
	if len(out) == 0 {
		return nil
	}
	return out
}

// SetFaction changes the faction an active post is for; empty opens it to
// any. Players already on it stay. Each game server holds one faction, so
// a rally that changes sides no longer names its server.
func (p *Post) SetFaction(faction string) error {
	if !p.Active() {
		return ErrNotOpen
	}
	if p.Rally && p.Faction != "" && faction != p.Faction {
		p.Server = ""
	}
	p.Faction = faction
	return nil
}

// SetServer changes the game server a rally gathers on.
func (p *Post) SetServer(server string) error {
	switch {
	case !p.Active():
		return ErrNotOpen
	case !p.Rally:
		return ErrNotRally
	}
	p.Server = server
	return nil
}

// HandOver makes a party member the leader. The old leader takes their
// place in the party when they stay; otherwise they leave it, and their
// slot goes to a reserve or opens again, as when any player leaves. Both
// keep their groups. The post now belongs to the new leader's Discord
// server, the one they joined from.
func (p *Post) HandOver(userID string, stay bool) (Removal, error) {
	if !p.Active() {
		return Removal{}, ErrNotOpen
	}
	i := indexOf(p.Accepted, userID)
	if i < 0 {
		return Removal{}, ErrNotInParty
	}
	old, next := p.Leader(), p.Accepted[i]
	p.Accepted[i] = old
	p.LeaderID, p.LeaderName, p.LeaderChar = next.UserID, next.Name, next.Char
	p.LeaderClass, p.LeaderRole, p.LeaderCP = next.ClassID, next.RoleID, next.CP
	p.LeaderGroup = next.Group
	if next.GuildID != "" {
		p.GuildID, p.GuildName = next.GuildID, next.GuildName
	}
	if stay {
		return Removal{}, nil
	}
	r, _ := p.Remove(old.UserID)
	return r, nil
}

// SetSize changes how many players a rally takes, the leader included;
// zero means no limit. It can't go below the players already in it. The
// reserves move up into the room it makes, first come first served, and
// are returned.
func (p *Post) SetSize(size int) ([]Player, error) {
	switch {
	case !p.Active():
		return nil, ErrNotOpen
	case !p.Rally:
		return nil, ErrNotRally
	case size < 0 || size > 0 && size < len(p.Party()):
		return nil, ErrPartyTooBig
	}
	p.Size = size
	var moved []Player
	for len(p.Reserves) > 0 && (size == 0 || len(p.Party()) < size) {
		moved = append(moved, p.Reserves[0])
		p.Accepted = append(p.Accepted, p.Reserves[0])
		p.Reserves = slices.Delete(p.Reserves, 0, 1)
	}
	p.refreshStatus()
	return moved, nil
}

// Filled is how many slots of a party of size the post takes: the
// leader, the accepted players and, when the size is known, the players
// found outside the bot.
func (p *Post) Filled(size int) int {
	if size <= 0 {
		return len(p.Party())
	}
	return max(len(p.Party()), size-p.Missing)
}

// Move takes the post to another dungeon or mode, whose party has newSize
// players (zero if unknown) instead of oldSize. Everyone on the post stays,
// and so do the players found outside the bot, so the party fills as many
// slots as before. It fails with ErrPartyTooBig when the party doesn't fit.
// A rally keeps its own size and ignores the sizes.
func (p *Post) Move(dungeonID, modeID string, oldSize, newSize, maxMissing int) error {
	if !p.Active() {
		return ErrNotOpen
	}
	if p.Rally {
		p.DungeonID, p.ModeID = dungeonID, modeID
		return nil
	}
	missing := p.Missing
	if newSize > 0 {
		filled := p.Filled(oldSize)
		if filled > newSize {
			return ErrPartyTooBig
		}
		missing = newSize - filled
	}
	p.DungeonID, p.ModeID, p.Missing = dungeonID, modeID, max(0, min(missing, maxMissing))
	p.refreshStatus()
	return nil
}

// Reopen puts an ended post back up, with everyone who was on it. A post
// whose expiry has passed gets ttl from now.
func (p *Post) Reopen(ttl time.Duration, now time.Time) error {
	if p.Active() {
		return ErrStillOpen
	}
	p.Status, p.ClosedAt, p.Archived = StatusOpen, time.Time{}, false
	if !p.ExpiresAt.After(now) {
		p.ExpiresAt = now.Add(ttl)
	}
	p.refreshStatus()
	return nil
}

// CopyWho says who comes along to a copy of a post.
type CopyWho int

const (
	// CopyEveryone takes everyone on the post: the party, the players
	// waiting and the reserves.
	CopyEveryone CopyWho = iota
	// CopyParty takes the leader and the players they accepted.
	CopyParty
	// CopyNobody takes the leader alone; the slots of the party are open.
	CopyNobody
)

// Copy is a new open post like this one, for another start: the same
// leader, dungeon or Abyss event, mode, size, faction, game server,
// Combat Power and whom it is looking for, with the note given. The players who
// come along keep their places, except those leave reports true for, who
// are taken off as when they leave: a reserve with their role takes their
// slot, or it opens again. It expires ttl after its start, or after now
// for a run without one. The copy has no ID, cards, pings or invitations
// yet; it works for ended posts too.
func (p *Post) Copy(who CopyWho, startAt time.Time, note string, ttl time.Duration, now time.Time, leave func(Player) bool) Post {
	c := p.Clone()
	c.ID, c.Messages, c.Pinged, c.Hidden, c.Invites, c.Invited = "", nil, nil, nil, nil, nil
	c.Status, c.CreatedAt, c.ClosedAt, c.FilledAt, c.Revision = StatusOpen, now, time.Time{}, time.Time{}, 0
	c.Reminded, c.Archived = false, false
	c.StartAt, c.Start, c.Note = startAt, "", note
	c.ExpiresAt = now.Add(ttl)
	if startAt.After(now) {
		c.ExpiresAt = startAt.Add(ttl)
	}
	// The players waiting go first, so none of them moves up into a slot
	// that a player left behind opens.
	var gone []string
	for _, pl := range c.Waiting() {
		if who != CopyEveryone || leave != nil && leave(pl) {
			gone = append(gone, pl.UserID)
		}
	}
	for _, pl := range c.Accepted {
		if who == CopyNobody || leave != nil && leave(pl) {
			gone = append(gone, pl.UserID)
		}
	}
	for _, id := range gone {
		c.Remove(id)
	}
	c.refreshStatus()
	return c
}

func (p *Post) Close(status Status, now time.Time) error {
	if !p.Active() {
		return ErrNotOpen
	}
	p.Status = status
	p.ClosedAt = now
	return nil
}

// full reports whether the party has no room left: no players missing,
// or a rally at its size.
func (p *Post) full() bool {
	if p.Rally {
		return p.Size > 0 && len(p.Party()) >= p.Size
	}
	return p.Missing == 0
}

func (p *Post) refreshStatus() {
	if !p.Active() {
		return
	}
	if p.full() {
		p.Status = StatusFull
		if p.FilledAt.IsZero() {
			p.FilledAt = time.Now()
		}
	} else {
		p.Status = StatusOpen
	}
}

func indexOf(players []Player, userID string) int {
	return slices.IndexFunc(players, func(pl Player) bool { return pl.UserID == userID })
}
