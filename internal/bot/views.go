package bot

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/config"
	"aion2bot/internal/i18n"
	"aion2bot/internal/lfg"
)

const (
	colorOpen   = 0x2ECC71
	colorFull   = 0x3498DB
	colorClosed = 0x747F8D

	// Keeps the card well under the 4000 character limit for text displays,
	// whatever the names and icons on it.
	rosterBudget = 2800
)

// Post components use "lfg:<action>:<postID>". The dungeon change also
// carries the leader's pick after the post's ID, as ":<dungeonID>" or
// ":<dungeonID>:<modeID>".
const (
	actJoin      = "join"
	actJoinForm  = "joinform"
	actLeave     = "leave"
	actManage    = "manage"
	actAccept    = "accept"
	actKick      = "kick"
	actMore      = "more"
	actLess      = "less"
	actClose     = "close"
	actDelete    = "delete"
	actDeleteYes = "deleteyes"
	actPanel     = "panel"
	actEdit      = "edit"
	actEditForm  = "editform"
	actReopen    = "reopen"
	actMove      = "move"
	actMoveTo    = "moveto"
	actMoveMode  = "movemode"
	actMoveYes   = "moveyes"
	actSize      = "size"
	actLooking   = "looking"
	actFaction   = "faction"
	// The button on a card whose post the bot lost.
	actRestore = "restore"
	// The handover carries the new leader after the post's ID, and on the
	// confirm buttons whether the old one stays: ":<userID>:stay".
	actHandTo  = "handto"
	actHandYes = "handyes"
	// Moderators of a server the post shows on.
	actHide     = "hide"
	actBlock    = "block"
	actNetBlock = "netblock"
	// The leader copies a post to another start (see copy.go), and invites
	// players to it (see invite.go).
	actCopy     = "copy"
	actCopyForm = "copyform"
	actInvite   = "invite"
	actUninvite = "uninvite"
	// A player signs up as a reserve straight away, on a dungeon party that
	// still has room, and the leader sets how many players of each role the
	// party needs at least.
	actReserve     = "reserve"
	actReserveForm = "reserveform"
	actRoles       = "roles"
	actRolesForm   = "rolesform"
	// The leader moves the party members between the groups the party
	// splits into in the game. The menu of each group carries its number
	// after the post's ID: ":<group>".
	actGroups  = "groups"
	actGroupTo = "groupto"
	actRegroup = "regroup"
)

// The /lfg panel uses "lfgd:<field>", the /lfg-abyss panel "lfga:<field>".
// They are ephemeral, so the draft is found by the user who clicks.
const (
	draftPrefix      = "lfgd:"
	abyssDraftPrefix = "lfga:"
	fieldDungeon     = "dungeon"
	fieldMode        = "mode"
	fieldLookingFor  = "lookingfor"
	fieldMissing     = "missing"
	fieldSize        = "size"
	fieldPlays       = "plays"
	fieldFaction     = "faction"
	fieldDetails     = "details"
	fieldRoles       = "roles"
	fieldPost        = "post"
	fieldCancel      = "cancel"
)

func customID(action, postID string) string { return "lfg:" + action + ":" + postID }

func draftID(field string, abyss bool) string {
	if abyss {
		return abyssDraftPrefix + field
	}
	return draftPrefix + field
}

// rallySizes are the group sizes a rally can have, the leader included;
// zero means no limit.
var rallySizes = []int{0, 5, 10, 15, 20, 25, 30, 40, 50, 60, 80, 100}

// textFor picks the Abyss wording of a text for a rally: "draft.dungeon"
// becomes "draft.abyss_dungeon". Both catalogs have both.
func textFor(key string, rally bool) string {
	if !rally {
		return key
	}
	group, name, _ := strings.Cut(key, ".")
	return group + ".abyss_" + name
}

func parseCustomID(id string) (action, postID string, ok bool) {
	parts := strings.SplitN(id, ":", 3)
	if len(parts) != 3 || parts[0] != "lfg" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// lang is the language of the user who clicked or typed a command.
func lang(i *discordgo.Interaction) i18n.Lang { return i18n.Parse(string(i.Locale)) }

// guildLang is the language a server chose for its LFG posts.
func (b *Bot) guildLang(guildID string) i18n.Lang {
	if cfg, ok := b.store.Guild(guildID); ok {
		return i18n.Parse(cfg.Lang)
	}
	return i18n.English
}

// postCard is the public post shown in one server's LFG channel, in that
// server's language. Each server gets its own render so its members can be
// linked with mentions. Editing a message never notifies the users it
// mentions.
func (b *Bot) postCard(p lfg.Post, guildID, pingRoleID string, l i18n.Lang) []discordgo.MessageComponent {
	dungeon := b.game.DungeonOrUnknown(p.DungeonID)
	header := "## " + strings.TrimSpace(dungeon.Emoji+" "+dungeon.Name)
	if line := withSide(difficultyLine(dungeon, p.ModeID, p.MinCP, l), b.sideLine(p, l)); line != "" {
		header += "\n" + line
	}
	header += "\n" + b.statusLine(p, l)

	// The status stays the heading's last line, which a lost post is read
	// back from (see readHeading); the roles needed follow the start.
	info := l.T("card.start") + postStart(p, l)
	if line := b.roleNeedsLine(p, l); line != "" && p.Active() {
		info += "\n" + line
	}

	var body []discordgo.MessageComponent
	if dungeon.Image != "" {
		body = append(body, discordgo.Section{
			Components: []discordgo.MessageComponent{text(header), text(info)},
			Accessory:  discordgo.Thumbnail{Media: discordgo.UnfurledMediaItem{URL: dungeon.Image}},
		})
	} else {
		body = append(body, text(header), text(info))
	}
	if p.Note != "" {
		body = append(body, text(quote(escape(p.Note))))
	}
	body = append(body, divider(), text(b.rosterText(p, guildID, false, l)))

	join := discordgo.Button{CustomID: customID(actJoin, p.ID), Label: l.T("card.join"), Style: discordgo.SuccessButton,
		Emoji: emoji("✋"), Disabled: !p.Active()}
	if p.Status == lfg.StatusFull {
		join.Label, join.Style, join.Emoji = l.T("card.join_reserve"), discordgo.PrimaryButton, emoji("🪑")
	}
	buttons := []discordgo.MessageComponent{join}
	// Once the party is full, Join signs players up as reserves anyway.
	if p.Status == lfg.StatusOpen && !p.Rally {
		buttons = append(buttons, reserveButton(p.ID, l))
	}
	buttons = append(buttons,
		discordgo.Button{CustomID: customID(actLeave, p.ID), Label: l.T("card.leave"), Style: discordgo.SecondaryButton,
			Disabled: !p.Active()},
		// Manage stays on after the post ends, so the leader can reopen it.
		manageButton(p.ID, true, l),
	)
	body = append(body, discordgo.ActionsRow{Components: buttons})

	footer := l.T("card.footer_open", p.ID, p.ExpiresAt.Unix())
	if !p.Active() {
		footer = l.T("card.footer_ended", p.ID, p.ClosedAt.Unix(), p.ClosedAt.Add(keepEndedPosts).Unix())
	}
	body = append(body, text(footer))

	var out []discordgo.MessageComponent
	if pingRoleID != "" {
		out = append(out, text("<@&"+pingRoleID+">"))
	}
	return append(out, container(statusColor(p.Status), body...))
}

// findCard finds a post's card among a message's components, as Discord sent
// them: its container, and where in it the row with the buttons is. It reports
// false for any other message; only the card has the join button.
func findCard(comps []discordgo.MessageComponent, postID string) (*discordgo.Container, int, bool) {
	isJoin := func(c discordgo.MessageComponent) bool {
		button, ok := c.(*discordgo.Button)
		return ok && button.CustomID == customID(actJoin, postID)
	}
	for _, c := range comps {
		box, ok := c.(*discordgo.Container)
		if !ok {
			continue
		}
		for n, part := range box.Components {
			if row, ok := part.(*discordgo.ActionsRow); ok && slices.ContainsFunc(row.Components, isJoin) {
				return box, n, true
			}
		}
	}
	return nil, 0, false
}

// retireCard changes a card its post left behind, given as Discord sent it,
// to show the post is gone: grey, with Join and Leave off, Manage swapped for
// the button that puts the post back, and a last line saying so instead of the
// footer. The party list stays, as the post is rebuilt from it. It reports
// false for any other message.
func (b *Bot) retireCard(comps []discordgo.MessageComponent, postID string, l i18n.Lang) bool {
	box, row, ok := findCard(comps, postID)
	if !ok {
		return false
	}
	for _, c := range box.Components[row].(*discordgo.ActionsRow).Components {
		button, ok := c.(*discordgo.Button)
		switch {
		case !ok:
		case button.CustomID == customID(actManage, postID):
			*button = discordgo.Button{CustomID: customID(actRestore, postID), Label: l.T("manage.reopen"),
				Style: discordgo.SuccessButton, Emoji: b.icons.emoji(emoji("🔓"))}
		case button.CustomID != customID(actRestore, postID):
			button.Disabled = true
		}
	}
	color := colorClosed
	box.AccentColor = &color
	box.Components = append(box.Components[:row+1], text(l.T("card.gone", postID)))
	return true
}

// statusLine is how the party stands, as the card shows it: "Looking for
// 2 more (3/5) — 🟦 Tank", full, closed or expired.
func (b *Bot) statusLine(p lfg.Post, l i18n.Lang) string {
	dungeon := b.game.DungeonOrUnknown(p.DungeonID)
	switch p.Status {
	case lfg.StatusOpen:
		if p.Rally {
			return l.T("card.abyss_looking", len(p.Party()), partyFill(dungeon, p), b.lookingForList(p.LookingFor, l))
		}
		return l.T("card.looking", p.Missing, partyFill(dungeon, p), b.lookingForList(p.LookingFor, l))
	case lfg.StatusFull:
		return l.T(textFor("card.full", p.Rally)) + partyFill(dungeon, p) + l.T("card.reserves_welcome")
	case lfg.StatusClosed:
		return l.T("card.closed")
	}
	return l.T("card.expired")
}

// roleNeedsLine is how many players of each role a dungeon party needs it
// has, against how many it needs: "Needed: 🟦 Tank 1/1 · 🟩 Healer 1/2".
// Each player counts as the role they show as. It is empty when the party
// needs no roles.
func (b *Bot) roleNeedsLine(p lfg.Post, l i18n.Lang) string {
	if p.Rally || len(p.RoleNeeds) == 0 {
		return ""
	}
	var parts []string
	for _, r := range b.game.Roles {
		if need, ok := p.RoleNeeds[r.ID]; ok {
			parts = append(parts, strings.TrimSpace(r.Emoji+" "+r.Name)+" "+strconv.Itoa(p.RoleCount(r.ID, b.roles()))+"/"+strconv.Itoa(need))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return l.T("card.roles", strings.Join(parts, " · "))
}

// needsList is "🟦 Tank 1 · 🟩 Healer 2", how many players of each role a
// party needs at least, or "none".
func (b *Bot) needsList(needs map[string]int, l i18n.Lang) string {
	var parts []string
	for _, r := range b.game.Roles {
		if need, ok := needs[r.ID]; ok && need > 0 {
			parts = append(parts, strings.TrimSpace(r.Emoji+" "+r.Name)+" "+strconv.Itoa(need))
		}
	}
	if len(parts) == 0 {
		return l.T("roles.none")
	}
	return strings.Join(parts, " · ")
}

// stillNeeded names the roles a party still needs players of, for the
// places it holds: "🟩 Healer ×2, 🟦 Tank". Plain names go without emojis,
// for menus and forms.
func (b *Bot) stillNeeded(p lfg.Post, plain bool) string {
	needed, _ := p.StillNeeded(b.roles())
	var parts []string
	for _, r := range b.game.Roles {
		n := needed[r.ID]
		if n == 0 {
			continue
		}
		name := b.roleName(r.ID)
		if plain {
			name = r.Name
		}
		if n > 1 {
			name += " ×" + strconv.Itoa(n)
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, ", ")
}

// postRoles tells posts about the classes in game.json, for the roles they
// need.
type postRoles struct{ b *Bot }

func (b *Bot) roles() lfg.Roles { return postRoles{b} }

// RoleOf is the role a player counts as on a post: the one they show as
// there (see shownRole).
func (r postRoles) RoleOf(p *lfg.Post, pl lfg.Player) string { return r.b.shownRole(*p, pl) }

// Instead lists the other roles a player's class fills, which they switch
// to when the role they picked would take a place held for one the party
// still needs: those the post is looking for, or any, for a player it
// invited.
func (r postRoles) Instead(p *lfg.Post, pl lfg.Player) []string {
	var out []string
	for _, role := range r.b.game.Roles {
		if role.ID != pl.RoleID && r.b.game.Fits(joinLooking(*p, pl.UserID), pl.ClassID, role.ID) {
			out = append(out, role.ID)
		}
	}
	return out
}

// plainRoleName is a role's name, for menus and forms, which show no
// custom emojis.
func (b *Bot) plainRoleName(roleID string) string {
	if r, ok := b.game.Role(roleID); ok {
		return r.Name
	}
	return roleID
}

// difficultyLine is "**Conquest [Hard]** · CP 120,000+", or less when the
// post has no mode or Combat Power.
func difficultyLine(d config.Dungeon, modeID string, minCP int, l i18n.Lang) string {
	var parts []string
	if m, ok := d.Mode(modeID); ok {
		parts = append(parts, "**"+m.Name+"**")
	}
	if minCP > 0 {
		parts = append(parts, "CP "+l.CP(minCP)+"+")
	}
	return strings.Join(parts, " · ")
}

// who links a user with a mention where Discord can resolve it, on a
// server they're a member of (see Bot.mentionable). Elsewhere the mention
// would show as "@unknown-user", so the plain name is used.
func who(userID, name string, mention bool) string {
	if mention {
		return "<@" + userID + ">"
	}
	return "**" + escape(name) + "**"
}

// partyFill is " (3/5)": how full the party is, counting the leader and
// players found outside the bot. A rally counts its players against its
// size, and shows nothing without one.
func partyFill(d config.Dungeon, p lfg.Post) string {
	size := d.PartySizeFor(p.ModeID)
	filled := max(1, size-p.Missing)
	if p.Rally {
		size, filled = p.Size, len(p.Party())
	}
	if size <= 0 {
		return ""
	}
	return " (" + strconv.Itoa(filled) + "/" + strconv.Itoa(size) + ")"
}

// rosterText lists the party, by role, then the applicants and the
// reserves in the order they joined, each marked with the colour of their
// role, as seen on viewerGuildID's copy of the post. The leader's private
// panel passes leaderView to link every player. Players who don't fit in
// rosterBudget are counted instead.
func (b *Bot) rosterText(p lfg.Post, viewerGuildID string, leaderView bool, l i18n.Lang) string {
	return b.rosterTextIn(p, viewerGuildID, leaderView, rosterBudget, l)
}

// rosterTextIn is rosterText in room characters instead of rosterBudget,
// for a panel whose other texts need more than usual. The headings of the
// lists and groups, and the counts of the players left out, take from that
// room too, as the players listed give way to them.
func (b *Bot) rosterTextIn(p lfg.Post, viewerGuildID string, leaderView bool, room int, l i18n.Lang) string {
	return b.fitText(room, func(room int) string { return b.roster(p, viewerGuildID, leaderView, room, l) })
}

// fitText is a text that render writes with room characters for the lines
// of its players, given less room until all of it, as shown, fits in
// budget.
func (b *Bot) fitText(budget int, render func(room int) string) string {
	for room := budget; ; {
		s := render(room)
		over := b.shownLength(s) - budget
		if over <= 0 || room <= 0 {
			return s
		}
		room = max(0, room-over)
	}
}

// roster is the roster with room characters for the players' lines.
func (b *Bot) roster(p lfg.Post, viewerGuildID string, leaderView bool, room int, l i18n.Lang) string {
	line := func(pl lfg.Player) string { return b.memberLine(p, pl, viewerGuildID, leaderView, l) }
	list := func(players []lfg.Player) string { return playerList(players, line, &room, l) }

	party := b.partyByRole(p)
	var sb strings.Builder
	sb.WriteString(l.T(textFor("roster.in_party", p.Rally), len(party)))
	if p.Groups > 0 {
		sb.WriteString(b.groupLists(p, line, &room, l))
	} else {
		sb.WriteString(list(party))
	}
	sb.WriteString("\n")
	if len(p.Applicants) > 0 {
		sb.WriteString(l.T("roster.waiting", len(p.Applicants)) + list(p.Applicants) + "\n")
	} else if p.Status == lfg.StatusOpen && len(p.Accepted) == 0 && len(p.Reserves) == 0 {
		sb.WriteString(l.T("roster.empty_open"))
	}
	if len(p.Reserves) > 0 {
		sb.WriteString(l.T("roster.reserves", len(p.Reserves)) + list(p.Reserves))
	}
	return strings.TrimSpace(sb.String())
}

// groupLists is the party by group, by role in each: every group under a
// line with its number and how full it is, "Group 1 · 4/5", and its members
// as playerList writes them in room characters, which the lines take from
// too.
func (b *Bot) groupLists(p lfg.Post, line func(lfg.Player) string, room *int, l i18n.Lang) string {
	// The store places the players without a group as it saves the post;
	// a post that isn't saved yet shows them where they'll go.
	p = p.Clone()
	p.PlaceGroups()
	party := b.partyByRole(p)
	var sb strings.Builder
	for g := 1; g <= p.Groups; g++ {
		members := slices.DeleteFunc(slices.Clone(party), func(pl lfg.Player) bool { return pl.Group != g })
		heading := "\n" + b.groupHeading(p, g, len(members), l)
		*room = max(0, *room-utf8.RuneCountInString(heading))
		sb.WriteString(heading + playerList(members, line, room, l))
	}
	return sb.String()
}

// groupHeading is "-# **Group 1** · 4/5": a group, and how many of the
// players a party in the game takes it has. One with more than that is
// marked.
func (b *Bot) groupHeading(p lfg.Post, group, players int, l i18n.Lang) string {
	size := b.groupSize(p)
	s := l.T("roster.group", group, players, size)
	if players > size {
		s += " ⚠️"
	}
	return s
}

// groupSize is how many players each group of a post's party holds in the
// game: its share of the party, rounded up. A party of a dungeon game.json
// no longer has counts as it stands.
func (b *Bot) groupSize(p lfg.Post) int {
	if p.Groups <= 0 {
		return 0
	}
	size := b.game.DungeonOrUnknown(p.DungeonID).PartySizeFor(p.ModeID)
	if size <= 0 {
		size = len(p.Party()) + p.Missing
	}
	return (size + p.Groups - 1) / p.Groups
}

// memberLine is one player on a post, as seen on viewerGuildID's copy:
// the colour of their role, their name, character, class, Combat Power and
// home server. The leader wears the crown, which stands in for the colour
// when they didn't pick a role. leaderView links every player.
func (b *Bot) memberLine(p lfg.Post, pl lfg.Player, viewerGuildID string, leaderView bool, l i18n.Lang) string {
	s := b.roleBullet(b.shownRole(p, pl)) + " "
	if pl.UserID == p.LeaderID {
		s = strings.TrimPrefix(s, "• ") + b.game.LeaderEmoji + " "
	}
	if leaderView {
		s += "**" + escape(pl.Name) + "** <@" + pl.UserID + ">"
	} else {
		s += who(pl.UserID, pl.Name, b.mentionable(pl.UserID, pl.GuildID, viewerGuildID))
	}
	s += charSuffix(pl.Char)
	// Only a leader who didn't pick a class has none.
	if pl.ClassID != "" {
		c := b.game.ClassOrUnknown(pl.ClassID)
		s += " — " + strings.TrimSpace(c.Emoji+" "+c.Name)
	}
	if pl.CP > 0 {
		s += " · CP " + l.CP(pl.CP)
	}
	if pl.GuildName != "" && pl.GuildID != viewerGuildID {
		s += " · *" + escape(truncate(pl.GuildName, guildTagLength)) + "*"
	}
	return s
}

// guildTagLength is how much of a player's home server the roster shows.
const guildTagLength = 32

// playerList writes one line per player while they fit in room
// characters, which it uses up, and counts the rest.
func playerList(players []lfg.Player, line func(lfg.Player) string, room *int, l i18n.Lang) string {
	var sb strings.Builder
	for n, pl := range players {
		s := "\n" + line(pl)
		if size := utf8.RuneCountInString(s); size <= *room {
			*room -= size
			sb.WriteString(s)
			continue
		}
		*room = 0
		sb.WriteString(l.T("roster.more", len(players)-n))
		break
	}
	return sb.String()
}

// partyByRole is the party in the order of the roles in game.json, by the
// role each player shows as: tanks, then DPS, then healers. A leader who
// didn't pick a role comes first. Players with the same role keep their
// order, so the leader leads their role and the others follow in the
// order they were accepted.
func (b *Bot) partyByRole(p lfg.Post) []lfg.Player {
	party := p.Party()
	rank := make(map[string]int, len(party))
	for _, pl := range party {
		role := b.shownRole(p, pl)
		rank[pl.UserID] = slices.IndexFunc(b.game.Roles, func(r config.Role) bool { return r.ID == role })
	}
	slices.SortStableFunc(party, func(a, c lfg.Player) int { return cmp.Compare(rank[a.UserID], rank[c.UserID]) })
	return party
}

// draftPanel is the private /lfg form, or the /lfg-abyss one, which asks
// for an Abyss event and a group size instead of a dungeon and the missing
// players. The difficulty (or zone) menu only appears once a dungeon is
// chosen, because every dungeon has its own modes.
func (b *Bot) draftPanel(d draft, l i18n.Lang) discordgo.MessageComponent {
	dungeon, chosen := b.draftDungeon(d)
	id := func(field string) string { return draftID(field, d.Abyss) }
	key := func(k string) string { return l.T(textFor(k, d.Abyss)) }

	comps := []discordgo.MessageComponent{
		text(key("draft.title")),
		text(key("draft.dungeon")),
		selectRow(id(fieldDungeon), key("draft.dungeon_ph"), 1, b.dungeonOptions(b.game.Content(d.Abyss), d.DungeonID, l)),
	}
	if chosen && len(dungeon.Modes) > 0 {
		comps = append(comps,
			text(key("draft.mode")),
			selectRow(id(fieldMode), key("draft.mode_ph"), 1, modeOptions(dungeon, d.ModeID, l)))
	}
	comps = append(comps,
		text(l.T("draft.looking")),
		selectRow(id(fieldLookingFor), l.T("draft.looking_ph"), maxSelectValues, b.lookingForOptions(d.LookingFor, l)))
	if d.Abyss {
		comps = append(comps,
			text(l.T("draft.size")),
			selectRow(id(fieldSize), l.T("draft.size_ph"), 1, sizeOptions(d.Size, 1, l)))
	} else {
		comps = append(comps,
			text(l.T("draft.missing")),
			selectRow(id(fieldMissing), l.T("draft.missing_ph"), 1, missingOptions(b.draftMaxMissing(d), d.Missing, l)))
	}
	comps = append(comps,
		text(l.T("draft.plays")),
		selectRow(id(fieldPlays), l.T("draft.plays_ph"), 1,
			b.choiceOptions(b.game.Choices([]string{config.AnyID}), profileChoice(lfg.Profile{ClassID: d.Class, RoleID: d.Role}))),
	)
	comps = append(comps, b.factionMenu(id(fieldFaction), d.Faction, d.Abyss, l)...)
	comps = append(comps, divider())

	start := startText(d.StartAt, "", l)
	if d.Abyss && d.StartAt.IsZero() {
		start = l.T("card.abyss_start_default")
	}
	summary := detailsSummary(d.MinCP, b.gameMinCP(d), start, d.Note, l)
	if d.Abyss {
		summary += "\n" + serverSummary(d.Server, l)
	} else {
		needs := l.T("draft.roles_none")
		if len(d.RoleNeeds) > 0 {
			needs = b.needsList(d.RoleNeeds, l)
		}
		summary += "\n" + l.T("draft.roles", needs)
	}
	comps = append(comps, text(summary))
	if d.Problem != "" {
		comps = append(comps, text("⚠️ "+l.T(d.Problem)))
	}

	buttons := []discordgo.MessageComponent{
		discordgo.Button{CustomID: id(fieldDetails), Label: l.T("draft.details"), Style: discordgo.SecondaryButton,
			Emoji: emoji("✏️")},
	}
	if !d.Abyss {
		buttons = append(buttons, rolesButton(id(fieldRoles), l))
	}
	buttons = append(buttons,
		discordgo.Button{CustomID: id(fieldPost), Label: l.T("draft.post"), Style: discordgo.SuccessButton,
			Emoji: emoji("📣"), Disabled: !chosen || len(d.LookingFor) == 0 || b.needsFaction(d)},
		discordgo.Button{CustomID: id(fieldCancel), Label: l.T("draft.cancel"), Style: discordgo.SecondaryButton},
	)
	comps = append(comps, discordgo.ActionsRow{Components: buttons})
	return container(colorOpen, comps...)
}

// rolesButton opens the form that sets how many players of each role a
// dungeon party needs.
func rolesButton(id string, l i18n.Lang) discordgo.Button {
	return discordgo.Button{CustomID: id, Label: l.T("manage.roles"), Style: discordgo.SecondaryButton, Emoji: emoji("👥")}
}

// reserveButton opens the join form for a reserve's place, on a dungeon
// party that still has room.
func reserveButton(postID string, l i18n.Lang) discordgo.Button {
	return discordgo.Button{CustomID: customID(actReserve, postID), Label: l.T("card.reserve"), Style: discordgo.SecondaryButton,
		Emoji: emoji("🪑")}
}

// maxRoleNeeds is how many roles the roles needed form asks about: a modal
// holds five components.
const maxRoleNeeds = 5

// rolesModal asks the leader how many players of each role the party needs
// at least, the leader included, up to the party's size; "No minimum" is
// the default.
func (b *Bot) rolesModal(id string, size int, needs map[string]int, l i18n.Lang) modal {
	if size < 2 {
		size = b.game.MaxMissing + 1
	}
	size = min(size, maxSelectValues-1)
	var comps []discordgo.MessageComponent
	for _, r := range b.game.Roles[:min(len(b.game.Roles), maxRoleNeeds)] {
		opts := []discordgo.SelectMenuOption{{Label: l.T("roles.no_min"), Value: "0", Default: needs[r.ID] < 1}}
		for n := 1; n <= size; n++ {
			opts = append(opts, discordgo.SelectMenuOption{Label: l.N(n, "n.player"), Value: strconv.Itoa(n),
				Emoji: emoji(r.Emoji), Default: needs[r.ID] == n})
		}
		// A need past the party's size, kept from a bigger dungeon, stays
		// on offer.
		if n := needs[r.ID]; n > size {
			opts = append(opts, discordgo.SelectMenuOption{Label: l.N(n, "n.player"), Value: strconv.Itoa(n),
				Emoji: emoji(r.Emoji), Default: true})
		}
		comps = append(comps, discordgo.Label{
			Label:       truncate(l.T("roles.label", r.Name), 45),
			Description: truncate(l.T("roles.help"), 100),
			Component: modalSelect{CustomID: roleNeedID(r.ID), Placeholder: l.T("roles.no_min"), MinValues: 1, MaxValues: 1,
				Options: opts},
		})
	}
	return modal{CustomID: id, Title: l.T("roles.title"), Components: comps}
}

func roleNeedID(roleID string) string { return "need:" + roleID }

// roleNeeds reads the roles needed form back; "No minimum" leaves a role
// out.
func (b *Bot) roleNeeds(values map[string][]string) map[string]int {
	needs := map[string]int{}
	for _, r := range b.game.Roles {
		if n, err := strconv.Atoi(first(values[roleNeedID(r.ID)])); err == nil && n > 0 {
			needs[r.ID] = n
		}
	}
	return lfg.CleanNeeds(needs)
}

// sizeOptions offers the group sizes of a rally: no limit, then every
// size that holds at least least players.
func sizeOptions(selected, least int, l i18n.Lang) []discordgo.SelectMenuOption {
	opts := []discordgo.SelectMenuOption{{Label: l.T("draft.size_none"), Value: "0",
		Description: l.T("draft.size_none_desc"), Emoji: emoji("👥"), Default: selected == 0}}
	for _, n := range rallySizes {
		if n > 0 && n >= least {
			opts = append(opts, discordgo.SelectMenuOption{Label: l.N(n, "n.player"), Value: strconv.Itoa(n), Default: n == selected})
		}
	}
	return opts
}

// factionMenu picks the faction a post is for, in the /lfg panel and in
// Manage. A dungeon run may stay open to any faction; a rally, where the
// factions fight, is for one. Without factions in game.json, there's none.
func (b *Bot) factionMenu(id, selected string, rally bool, l i18n.Lang) []discordgo.MessageComponent {
	if len(b.game.Factions) == 0 {
		return nil
	}
	if rally {
		return []discordgo.MessageComponent{
			text(l.T("draft.faction")),
			selectRow(id, l.T("draft.faction_ph"), 1, b.factionOptions(selected)),
		}
	}
	anyFaction := discordgo.SelectMenuOption{Label: l.T("draft.faction_any"), Value: config.AnyID,
		Description: l.T("draft.faction_any_desc"), Emoji: emoji("👥"), Default: b.knownFaction(selected) == ""}
	return []discordgo.MessageComponent{
		text(l.T("draft.faction_optional")),
		selectRow(id, l.T("draft.faction_ph"), 1, append([]discordgo.SelectMenuOption{anyFaction}, b.factionOptions(selected)...)),
	}
}

// needsFaction reports whether a draft still has to say which faction it
// is for: a rally does whenever game.json lists factions, as the Abyss sets
// the factions against each other. A dungeon run may leave it open.
func (b *Bot) needsFaction(d draft) bool {
	return d.Abyss && len(b.game.Factions) > 0 && b.knownFaction(d.Faction) == ""
}

// serverSummary is the game server line of a rally's details.
func serverSummary(server string, l i18n.Lang) string {
	return l.T("draft.server", orDefault(escape(server), l.T("draft.server_none")))
}

func (b *Bot) detailsModal(d draft, l i18n.Lang) modal {
	var server *string
	if d.Abyss {
		server = &d.Server
	}
	return detailsForm(draftID(fieldDetails, d.Abyss), b.gameMinCP(d), d.MinCP, d.StartInput, d.zone(), d.Note, server, l)
}

// editModal is the same form for a post that is already up, filled in
// with its current details.
func (b *Bot) editModal(p lfg.Post, zone *time.Location, l i18n.Lang) modal {
	m, _ := b.game.DungeonOrUnknown(p.DungeonID).Mode(p.ModeID)
	var server *string
	if p.Rally {
		server = &p.Server
	}
	return detailsForm(customID(actEditForm, p.ID), m.CP, p.MinCP, startInput(p.StartAt, zone), zone, p.Note, server, l)
}

// detailsForm asks for the minimum Combat Power, the start and a note, and
// for a rally, which takes server, the game server it gathers on. gameCP
// is what the game asks for the difficulty, shown as a hint.
func detailsForm(id string, gameCP, minCP int, start string, zone *time.Location, note string, server *string, l i18n.Lang) modal {
	optional := false
	cpHelp := l.T("details.cp_help")
	if gameCP > 0 {
		cpHelp = l.T("details.cp_game", l.CP(gameCP))
	}
	cp := ""
	if minCP > 0 {
		cp = strconv.Itoa(minCP)
	}
	m := modal{
		CustomID: id,
		Title:    l.T("details.title"),
		Components: []discordgo.MessageComponent{
			discordgo.Label{
				Label:       l.T("details.cp"),
				Description: truncate(cpHelp, 100),
				Component: discordgo.TextInput{CustomID: "cp", Style: discordgo.TextInputShort, Value: cp,
					Placeholder: l.T("details.cp_ph"), Required: &optional, MaxLength: cpInputLength},
			},
			discordgo.Label{
				Label:       l.T("details.start"),
				Description: truncate(l.T("details.start_help", zoneLabel(zone, time.Now())), 100),
				Component: discordgo.TextInput{CustomID: "start", Style: discordgo.TextInputShort, Value: start,
					Placeholder: l.T("details.start_ph"), Required: &optional, MaxLength: 30},
			},
			discordgo.Label{
				Label: l.T("details.note"),
				Component: discordgo.TextInput{CustomID: "note", Style: discordgo.TextInputParagraph, Value: note,
					Placeholder: l.T("details.note_ph"), Required: &optional, MaxLength: 300},
			},
		},
	}
	if server != nil {
		m.Components = append(m.Components, serverInput(*server, l.T("details.server_help"), false, l))
	}
	return m
}

// startInput writes a start the way the form reads it back, in the
// leader's time zone.
func startInput(at time.Time, zone *time.Location) string {
	if at.IsZero() {
		return ""
	}
	return at.In(zone).Format("02.01.2006 15:04")
}

// detailsSummary is the Combat Power, start and note of a draft or a post;
// start is already written out.
func detailsSummary(minCP, gameCP int, start, note string, l i18n.Lang) string {
	cp := l.T("draft.cp_none")
	if minCP > 0 {
		cp = l.CP(minCP) + "+"
	}
	if gameCP > 0 {
		cp += l.T("draft.cp_game", l.CP(gameCP))
	}
	return l.T("draft.summary", cp, start, orDefault(escape(truncate(note, 120)), l.T("draft.no_note")))
}

// joinModal asks a player for their class, the role they fill with it, and
// their Combat Power. Only combinations the post is looking for are offered,
// and the player's saved profile is filled in; those that would take a
// place held for a role the party still needs say the role the player
// switches to, or that they'd be a reserve. A player the leader invited
// can bring any of them, and needs no Combat Power. reserve opens it for a
// reserve's place.
func (b *Bot) joinModal(p lfg.Post, prof lfg.Profile, invited, reserve bool, l i18n.Lang) modal {
	dungeon := b.game.DungeonOrUnknown(p.DungeonID)
	cp := ""
	if prof.CP > 0 {
		cp = strconv.Itoa(prof.CP)
	}
	required := p.MinCP > 0 && !invited
	cpHelp := l.T(textFor("join.cp_optional", p.Rally))
	if required {
		cpHelp = l.T("join.cp_required", l.CP(p.MinCP))
	}
	looking, choiceHelp := p.LookingFor, l.T("join.looking", b.lookingForNames(p.LookingFor, l))
	if invited {
		looking, choiceHelp, cpHelp = []string{config.AnyID}, l.T("join.invited_choice"), l.T("join.invited_cp")
	}
	reserve = reserve && !p.Rally
	title, formID := l.T("join.title", dungeon.Name), customID(actJoinForm, p.ID)
	if reserve {
		formID = customID(actReserveForm, p.ID)
	}
	if p.Status == lfg.StatusFull || reserve {
		title = l.T("join.title_reserve", dungeon.Name)
	}
	choices := b.choiceOptions(b.game.Choices(looking), profileChoice(prof))
	if p.Status == lfg.StatusOpen && !reserve {
		for n, o := range choices {
			classID, roleID, _ := strings.Cut(o.Value, "|")
			switch fitted, fits := p.Fit(lfg.Player{UserID: prof.UserID, ClassID: classID, RoleID: roleID}, b.roles()); {
			case !fits:
				choices[n].Description = truncate(l.T("join.role_held", b.stillNeeded(p, true)), 100)
			case fitted.RoleID != roleID:
				choices[n].Description = truncate(l.T("join.role_switch", b.plainRoleName(fitted.RoleID)), 100)
			}
		}
	}
	m := modal{
		CustomID: formID,
		Title:    truncate(title, 45),
		Components: []discordgo.MessageComponent{
			discordgo.Label{
				Label:       l.T("join.choice"),
				Description: truncate(choiceHelp, 100),
				Component: modalSelect{CustomID: "choice", Placeholder: l.T("join.choice_ph"),
					MinValues: 1, MaxValues: 1, Options: choices},
			},
			discordgo.Label{
				Label:       l.T("join.cp"),
				Description: cpHelp,
				Component: discordgo.TextInput{CustomID: "cp", Style: discordgo.TextInputShort, Value: cp,
					Placeholder: l.T("join.cp_ph"), Required: &required, MaxLength: cpInputLength},
			},
			charInput(prof.Char, l),
		},
	}
	// The faction and game server are asked only when the profile doesn't
	// already say the player fits: on an alt, or before they saved them.
	if f, ok := b.game.Faction(p.Faction); ok && prof.Faction != p.Faction {
		m.Components = append(m.Components, discordgo.Label{
			Label:       l.T("join.faction"),
			Description: truncate(l.T("join.faction_help", f.Name), 100),
			Component: modalSelect{CustomID: "faction", Placeholder: l.T("join.faction_ph"), MinValues: 1, MaxValues: 1,
				Options: b.factionOptions(prof.Faction)},
		})
	}
	if p.Rally && p.Server != "" && !sameServer(prof.Server, p.Server) {
		m.Components = append(m.Components, serverInput(prof.Server, l.T("join.server_help", p.Server), true, l))
	}
	return m
}

// managePanel is the leader's private control panel for a post.
func (b *Bot) managePanel(p lfg.Post, l i18n.Lang) discordgo.MessageComponent {
	return b.managePanelSaying(p, "", l)
}

// managePanelSaying is the manage panel with a line on what the leader
// just did. That line and the invitations take their room from the party
// list, which gives way further if the panel would still be too long for
// Discord, however busy the post.
func (b *Bot) managePanelSaying(p lfg.Post, done string, l i18n.Lang) discordgo.MessageComponent {
	var invites []discordgo.MessageComponent
	if p.Active() {
		invites = b.inviteControls(p, l)
	}
	room := rosterBudget - b.shownLength(done) - b.shownLength(texts(invites...)...)
	for {
		panel := b.manageView(p, done, invites, room, l)
		over := b.shownLength(texts(panel)...) - maxMessageText
		if over <= 0 || room <= 0 {
			return panel
		}
		room -= max(over, 100)
	}
}

// manageView is the manage panel with the party list in room characters.
func (b *Bot) manageView(p lfg.Post, done string, invites []discordgo.MessageComponent, room int, l i18n.Lang) discordgo.MessageComponent {
	dungeon := b.game.DungeonOrUnknown(p.DungeonID)
	head := l.T("manage.title", escape(dungeon.Name))
	if line := difficultyLine(dungeon, p.ModeID, 0, l); line != "" {
		head += line + "\n"
	}
	switch {
	case p.Status == lfg.StatusOpen && p.Rally:
		head += b.statusLine(p, l)
	case p.Status == lfg.StatusOpen:
		head += l.T("manage.looking", p.Missing, partyFill(dungeon, p), b.lookingForList(p.LookingFor, l))
	case p.Status == lfg.StatusFull:
		head += l.T(textFor("manage.full", p.Rally))
	default:
		head += l.T("manage.ended")
	}
	if line := b.roleNeedsLine(p, l); line != "" && p.Active() {
		head += "\n" + line
	}

	deleteButton := discordgo.Button{CustomID: customID(actDelete, p.ID), Label: l.T("manage.delete"),
		Style: discordgo.DangerButton, Emoji: emoji("🗑️")}
	copyButton := discordgo.Button{CustomID: customID(actCopy, p.ID), Label: l.T("manage.copy"),
		Style: discordgo.SecondaryButton, Emoji: emoji("📋")}
	comps := []discordgo.MessageComponent{text(head), text(detailsSummary(p.MinCP, 0, postStart(p, l), p.Note, l))}
	if done != "" {
		comps = append(comps, text(done))
	}
	comps = append(comps, divider(), text(b.rosterTextIn(p, "", true, room, l)))
	if !p.Active() {
		comps = append(comps,
			discordgo.ActionsRow{Components: []discordgo.MessageComponent{
				discordgo.Button{CustomID: customID(actReopen, p.ID), Label: l.T("manage.reopen"), Style: discordgo.SuccessButton,
					Emoji: emoji("🔓")},
				copyButton,
				deleteButton,
			}},
			text(l.T("manage.disappears", p.ClosedAt.Add(keepEndedPosts).Unix())+"\n"+l.T("manage.ended_reopen")))
		return container(statusColor(p.Status), comps...)
	}
	if p.Rally {
		return container(statusColor(p.Status), append(comps, b.rallyControls(p, invites, copyButton, deleteButton, l)...)...)
	}

	if waiting := p.Waiting(); len(waiting) > 0 && p.Missing > 0 {
		comps = append(comps, selectRow(customID(actAccept, p.ID), l.T("manage.accept_ph"),
			min(len(waiting), p.Missing), b.playerOptions(p, waiting, l)))
	}
	if all := slices.Concat(p.Accepted, p.Waiting()); len(all) > 0 {
		comps = append(comps, selectRow(customID(actKick, p.ID), l.T("manage.kick_ph"),
			len(all), b.playerOptions(p, all, l)))
	}
	comps = append(comps, b.whomMenus(p, l)...)
	comps = append(comps, invites...)
	comps = append(comps,
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{CustomID: customID(actEdit, p.ID), Label: l.T("draft.details"), Style: discordgo.SecondaryButton,
				Emoji: emoji("✏️")},
			rolesButton(customID(actRoles, p.ID), l),
			discordgo.Button{CustomID: customID(actMove, p.ID), Label: l.T("manage.move"), Style: discordgo.SecondaryButton,
				Emoji: emoji("🗺️")},
			discordgo.Button{CustomID: customID(actLess, p.ID), Label: l.T("manage.less"),
				Style: discordgo.SecondaryButton, Disabled: p.Missing == 0},
			discordgo.Button{CustomID: customID(actMore, p.ID), Label: l.T("manage.more"),
				Style: discordgo.SecondaryButton, Disabled: p.Missing >= dungeon.MaxMissing(p.ModeID, b.game.MaxMissing)},
		}},
		discordgo.ActionsRow{Components: slices.Concat(b.groupsButton(p, l), []discordgo.MessageComponent{
			copyButton,
			discordgo.Button{CustomID: customID(actClose, p.ID), Label: l.T("manage.close"), Style: discordgo.SecondaryButton,
				Emoji: emoji("🔒")},
			deleteButton,
		})},
		text(l.T("manage.footer")),
	)
	return container(statusColor(p.Status), comps...)
}

// groupsButton opens the panel that moves the party members between the
// groups, on a post whose party splits into them.
func (b *Bot) groupsButton(p lfg.Post, l i18n.Lang) []discordgo.MessageComponent {
	if p.Groups <= 0 {
		return nil
	}
	return []discordgo.MessageComponent{discordgo.Button{CustomID: customID(actGroups, p.ID), Label: l.T("manage.groups"),
		Style: discordgo.SecondaryButton, Emoji: emoji("🔀")}}
}

// groupsPanel lets the leader move the party members between the groups
// the party splits into in the game. Each group has a menu of the players
// who aren't in it, which moves those picked there; a swap is two moves.
// The button splits the party afresh, by role. done says what the leader
// just did.
func (b *Bot) groupsPanel(p lfg.Post, done string, l i18n.Lang) discordgo.MessageComponent {
	dungeon := b.game.DungeonOrUnknown(p.DungeonID)
	comps := []discordgo.MessageComponent{text(l.T("groups.title", escape(dungeon.Name)) + l.T("groups.help", b.groupSize(p)))}
	if done != "" {
		comps = append(comps, text(done))
	}
	line := func(pl lfg.Player) string { return b.memberLine(p, pl, "", true, l) }
	comps = append(comps, divider(), text(b.fitText(rosterBudget, func(room int) string {
		return strings.TrimSpace(b.groupLists(p, line, &room, l))
	})))

	back := discordgo.Button{CustomID: customID(actPanel, p.ID), Label: l.T("move.back"), Style: discordgo.SecondaryButton}
	if !p.Active() || p.Groups <= 0 {
		return container(statusColor(p.Status), append(comps, discordgo.ActionsRow{Components: []discordgo.MessageComponent{back}})...)
	}
	placed := p.Clone()
	placed.PlaceGroups()
	party := b.partyByRole(placed)
	for g := 1; g <= placed.Groups; g++ {
		others := slices.DeleteFunc(slices.Clone(party), func(pl lfg.Player) bool { return pl.Group == g })
		if len(others) == 0 {
			continue
		}
		opts := b.playerOptions(placed, others, l)
		for n := range opts {
			opts[n].Description = truncate(l.T("groups.in", others[n].Group)+" · "+opts[n].Description, 100)
		}
		comps = append(comps, selectRow(customID(actGroupTo, p.ID+":"+strconv.Itoa(g)), l.T("groups.move_ph", g), len(opts), opts))
	}
	return container(statusColor(p.Status), append(comps, discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{CustomID: customID(actRegroup, p.ID), Label: l.T("groups.balance"), Style: discordgo.PrimaryButton,
			Emoji: emoji("⚖️")},
		back,
	}})...)
}

// rallyControls are the leader's controls for an open rally: remove
// players, change the group size, invite players, and the buttons. Nobody
// waits to be accepted, as players join straight in.
func (b *Bot) rallyControls(p lfg.Post, invites []discordgo.MessageComponent, copyButton, deleteButton discordgo.Button,
	l i18n.Lang) []discordgo.MessageComponent {
	var comps []discordgo.MessageComponent
	// The menu holds 25 players. In a bigger rally it offers the latest to
	// join, the likeliest to be removed.
	if all := slices.Concat(p.Accepted, p.Reserves); len(all) > 0 {
		all = all[max(0, len(all)-maxSelectValues):]
		comps = append(comps, selectRow(customID(actKick, p.ID), l.T("manage.abyss_kick_ph"), len(all), b.playerOptions(p, all, l)))
	}
	comps = append(comps, b.whomMenus(p, l)...)
	comps = append(comps,
		text(l.T("draft.size")),
		selectRow(customID(actSize, p.ID), l.T("draft.size_ph"), 1, sizeOptions(p.Size, len(p.Party()), l)))
	comps = append(comps, invites...)
	return append(comps,
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{CustomID: customID(actEdit, p.ID), Label: l.T("draft.details"), Style: discordgo.SecondaryButton,
				Emoji: emoji("✏️")},
			discordgo.Button{CustomID: customID(actMove, p.ID), Label: l.T("manage.abyss_move"), Style: discordgo.SecondaryButton,
				Emoji: emoji("🗺️")},
			copyButton,
			discordgo.Button{CustomID: customID(actClose, p.ID), Label: l.T("manage.close"), Style: discordgo.SecondaryButton,
				Emoji: emoji("🔒")},
			deleteButton,
		}},
		text(l.T("manage.abyss_footer")),
	)
}

// whomMenus are the menus that change whom an open post is looking for and
// which faction it is for, and hand it over to a party member. A rally
// offers the first 25 to join, who have been with it the longest.
func (b *Bot) whomMenus(p lfg.Post, l i18n.Lang) []discordgo.MessageComponent {
	comps := []discordgo.MessageComponent{
		text(l.T("draft.looking")),
		selectRow(customID(actLooking, p.ID), l.T("draft.looking_ph"), maxSelectValues, b.lookingForOptions(p.LookingFor, l)),
	}
	comps = append(comps, b.factionMenu(customID(actFaction, p.ID), p.Faction, p.Rally, l)...)
	if len(p.Accepted) > 0 {
		comps = append(comps, b.handOverMenu(p, l.T("manage.hand_ph"), l))
	}
	return comps
}

// handOverMenu offers the party members who can take over a post.
func (b *Bot) handOverMenu(p lfg.Post, placeholder string, l i18n.Lang) discordgo.ActionsRow {
	return selectRow(customID(actHandTo, p.ID), placeholder, 1, b.playerOptions(p, p.Accepted, l))
}

// handOverPanel asks before a party member takes over a post: from the
// leader, who stays in the party or leaves it, or from moderators, for
// whom the leader may have gone missing.
func (b *Bot) handOverPanel(p lfg.Post, userID string, byLeader bool, l i18n.Lang) discordgo.MessageComponent {
	i := slices.IndexFunc(p.Accepted, func(pl lfg.Player) bool { return pl.UserID == userID })
	if i < 0 || !p.Active() {
		return notice(colorClosed, errorText(lfg.ErrNotInParty, l))
	}
	next := p.Accepted[i]
	title, stay, leave := l.T("hand.title", b.game.LeaderEmoji, b.runName(p)), l.T("hand.stay"), l.T("hand.leave")
	if !byLeader {
		name := escape(truncate(p.LeaderName, 32))
		title = l.T("hand.mod_title", b.game.LeaderEmoji, b.runName(p), name)
		stay, leave = l.T("hand.mod_stay", p.LeaderName), l.T("hand.mod_leave", p.LeaderName)
	}
	confirm := func(how, label string, style discordgo.ButtonStyle) discordgo.Button {
		return discordgo.Button{CustomID: customID(actHandYes, p.ID+":"+userID+":"+how), Label: truncate(label, 80), Style: style}
	}
	return container(statusColor(p.Status),
		text(title+"\n"+l.T("hand.who", b.playerLine(p, next, l))+"\n"+l.T("hand.help")),
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			confirm("stay", stay, discordgo.SuccessButton),
			confirm("leave", leave, discordgo.PrimaryButton),
			discordgo.Button{CustomID: customID(actPanel, p.ID), Label: l.T("move.back"), Style: discordgo.SecondaryButton},
		}},
	)
}

// confirmDelete asks the leader, or a moderator, before a post disappears
// everywhere.
func (b *Bot) confirmDelete(p lfg.Post, mod bool, l i18n.Lang) discordgo.MessageComponent {
	dungeon := b.game.DungeonOrUnknown(p.DungeonID)
	ask := l.T("delete.confirm", escape(dungeon.Name))
	if mod {
		ask = l.T("delete.mod_confirm", escape(dungeon.Name), escape(p.LeaderName))
	}
	return container(colorClosed,
		text(ask),
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{CustomID: customID(actDeleteYes, p.ID), Label: l.T("delete.yes"), Style: discordgo.DangerButton},
			discordgo.Button{CustomID: customID(actPanel, p.ID), Label: l.T("delete.keep"), Style: discordgo.SecondaryButton},
		}},
	)
}

// movePanel lets the leader take the post, with everyone on it, to
// another dungeon or mode. The pick travels in the custom IDs until the
// leader confirms it, so nothing is kept in memory.
//
// A rally moves among the Abyss events only, and a dungeon post among the
// dungeons.
func (b *Bot) movePanel(p lfg.Post, dungeonID, modeID string, l i18n.Lang) discordgo.MessageComponent {
	key := func(k string) string { return l.T(textFor(k, p.Rally)) }
	to, chosen := b.game.Dungeon(dungeonID)
	if chosen = chosen && to.Abyss == p.Rally; !chosen {
		dungeonID, modeID = "", ""
	} else if _, ok := to.Mode(modeID); !ok {
		modeID = firstMode(to)
	}

	comps := []discordgo.MessageComponent{
		text(key("move.title") + "\n" + l.T(textFor("move.help", p.Rally), b.runName(p))),
		text(key("draft.dungeon")),
		selectRow(customID(actMoveTo, p.ID), key("draft.dungeon_ph"), 1, b.dungeonOptions(b.game.Content(p.Rally), dungeonID, l)),
	}
	if chosen && len(to.Modes) > 0 {
		comps = append(comps,
			text(key("draft.mode")),
			selectRow(customID(actMoveMode, p.ID+":"+dungeonID), key("draft.mode_ph"), 1, modeOptions(to, modeID, l)))
	}

	confirm := discordgo.Button{CustomID: customID(actMoveYes, p.ID+":"+dungeonID+":"+modeID), Label: key("move.yes"),
		Style: discordgo.SuccessButton, Emoji: emoji("✅")}
	moved := p
	fromSize := b.game.DungeonOrUnknown(p.DungeonID).PartySizeFor(p.ModeID)
	size := to.PartySizeFor(modeID)
	switch {
	case !chosen || !p.Active() || dungeonID == p.DungeonID && modeID == p.ModeID:
		confirm.Disabled = true
	// With the post active, a move only fails when the party doesn't fit.
	case moved.Move(dungeonID, modeID, fromSize, size, to.MaxMissing(modeID, b.game.MaxMissing)) != nil:
		confirm.Disabled = true
		moved.DungeonID, moved.ModeID = dungeonID, modeID
		comps = append(comps, divider(),
			text("⚠️ "+l.T("move.too_big", l.N(p.Filled(fromSize), "n.player"), b.runName(moved), size)))
	default:
		comps = append(comps, divider(), text(l.T("move.preview", b.runName(moved), b.statusLine(moved, l))))
	}
	// Custom IDs hold at most 100 characters.
	confirm.Disabled = confirm.Disabled || len(confirm.CustomID) > 100

	comps = append(comps, discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		confirm,
		discordgo.Button{CustomID: customID(actPanel, p.ID), Label: l.T("move.back"), Style: discordgo.SecondaryButton},
	}})
	return container(statusColor(p.Status), comps...)
}

// firstMode is the easiest mode of a dungeon, or none.
func firstMode(d config.Dungeon) string {
	if len(d.Modes) == 0 {
		return ""
	}
	return d.Modes[0].ID
}

// dungeonOptions describes each dungeon as "Expedition · 5 players ·
// CP 40,000–120,000": its type from the config, then the party size and
// Combat Power range in the reader's language. Abyss events have no party size.
func (b *Bot) dungeonOptions(dungeons []config.Dungeon, selected string, l i18n.Lang) []discordgo.SelectMenuOption {
	opts := make([]discordgo.SelectMenuOption, 0, len(dungeons))
	for _, d := range dungeons {
		var desc []string
		if d.Description != "" {
			desc = append(desc, d.Description)
		}
		if d.PartySize > 0 {
			desc = append(desc, l.N(d.PartySize, "n.player"))
		}
		if cp := cpRange(d, l); cp != "" {
			desc = append(desc, cp)
		}
		opts = append(opts, discordgo.SelectMenuOption{
			Label: d.Name, Value: d.ID, Description: truncate(strings.Join(desc, " · "), 100),
			Emoji: emoji(d.Emoji), Default: d.ID == selected,
		})
	}
	return opts
}

// cpRange is "CP 40,000–120,000" across a dungeon's modes.
func cpRange(d config.Dungeon, l i18n.Lang) string {
	lo, hi := 0, 0
	for _, m := range d.Modes {
		if m.CP == 0 {
			continue
		}
		if lo == 0 || m.CP < lo {
			lo = m.CP
		}
		hi = max(hi, m.CP)
	}
	switch {
	case lo == 0:
		return ""
	case lo == hi:
		return "CP " + l.CP(lo)
	}
	return "CP " + l.CP(lo) + "–" + l.CP(hi)
}

func modeOptions(d config.Dungeon, selected string, l i18n.Lang) []discordgo.SelectMenuOption {
	opts := make([]discordgo.SelectMenuOption, 0, len(d.Modes))
	for _, m := range d.Modes {
		var desc []string
		if m.CP > 0 {
			desc = append(desc, "CP "+l.CP(m.CP)+"+")
		}
		if size := d.PartySizeFor(m.ID); size > 0 {
			desc = append(desc, l.N(size, "n.player"))
		}
		opts = append(opts, discordgo.SelectMenuOption{
			Label: m.Name, Value: m.ID, Description: strings.Join(desc, " · "), Default: m.ID == selected,
		})
	}
	return opts
}

func missingOptions(maxMissing, selected int, l i18n.Lang) []discordgo.SelectMenuOption {
	opts := make([]discordgo.SelectMenuOption, 0, maxMissing)
	for n := 1; n <= maxMissing; n++ {
		opts = append(opts, discordgo.SelectMenuOption{
			Label: l.N(n, "n.player"), Value: strconv.Itoa(n), Default: n == selected,
		})
	}
	return opts
}

// lookingForOptions lists the roles first, then "Any class", then every
// class with the roles it can fill.
func (b *Bot) lookingForOptions(selected []string, l i18n.Lang) []discordgo.SelectMenuOption {
	var opts []discordgo.SelectMenuOption
	for _, r := range b.game.Roles {
		var classes []string
		for _, c := range b.game.Classes {
			if slices.Contains(c.Roles, r.ID) {
				classes = append(classes, c.Name)
			}
		}
		opts = append(opts, discordgo.SelectMenuOption{
			Label: r.Name, Value: r.ID, Description: truncate(strings.Join(classes, ", "), 100),
			Emoji: emoji(r.Emoji), Default: slices.Contains(selected, r.ID),
		})
	}
	opts = append(opts, discordgo.SelectMenuOption{
		Label: l.T("any.name"), Value: config.AnyID, Description: l.T("any.desc"),
		Emoji: emoji(anyEmoji), Default: slices.Contains(selected, config.AnyID),
	})
	for _, c := range b.game.Classes {
		opts = append(opts, discordgo.SelectMenuOption{
			Label: c.Name, Value: c.ID, Description: b.roleNames(c.Roles),
			Emoji: emoji(c.Emoji), Default: slices.Contains(selected, c.ID),
		})
	}
	return opts
}

const anyEmoji = "🎲"

// want resolves one "Looking for" entry: a role, a class, or anyone.
func (b *Bot) want(id string, l i18n.Lang) (name, emoji string) {
	if id == config.AnyID {
		return l.T("any.name"), anyEmoji
	}
	if r, ok := b.game.Role(id); ok {
		return r.Name, r.Emoji
	}
	c := b.game.ClassOrUnknown(id)
	return c.Name, c.Emoji
}

// lookingForList is "🟦 Tank · 🟩 Healer · ✨ Cleric".
func (b *Bot) lookingForList(ids []string, l i18n.Lang) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		name, emoji := b.want(id, l)
		parts = append(parts, strings.TrimSpace(emoji+" "+name))
	}
	return strings.Join(parts, " · ")
}

// lookingForNames is lookingForList without emojis, for plain text fields.
func (b *Bot) lookingForNames(ids []string, l i18n.Lang) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		name, _ := b.want(id, l)
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}

func (b *Bot) roleNames(ids []string) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if r, ok := b.game.Role(id); ok {
			names = append(names, r.Name)
		}
	}
	return strings.Join(names, " / ")
}

// roleBullet marks a player with their role's colour.
func (b *Bot) roleBullet(roleID string) string {
	if r, ok := b.game.Role(roleID); ok && r.Emoji != "" {
		return r.Emoji
	}
	return "•"
}

// bringing is how a player is in p: "🟦 Tank · ⚔️ Gladiator".
func (b *Bot) bringing(p lfg.Post, pl lfg.Player) string {
	return b.choiceText(pl.ClassID, b.shownRole(p, pl))
}

// shownRole is the role a player shows as on p. A backup, like a Chanter
// healing, shows as its main role while someone in the party fills the
// role for real, like the leader or an accepted Cleric.
func (b *Bot) shownRole(p lfg.Post, pl lfg.Player) string {
	instead, ok := b.game.Backup(pl.ClassID, pl.RoleID)
	if !ok {
		return pl.RoleID
	}
	for _, m := range p.Party() {
		if _, backup := b.game.Backup(m.ClassID, m.RoleID); m.RoleID == pl.RoleID && !backup {
			return instead
		}
	}
	return pl.RoleID
}

func (b *Bot) playerOptions(p lfg.Post, players []lfg.Player, l i18n.Lang) []discordgo.SelectMenuOption {
	players = players[:min(len(players), maxSelectValues)]
	opts := make([]discordgo.SelectMenuOption, 0, len(players))
	for _, pl := range players {
		c := b.game.ClassOrUnknown(pl.ClassID)
		desc := c.Name
		icon := c.Emoji
		if r, ok := b.game.Role(b.shownRole(p, pl)); ok {
			desc = r.Name + " · " + desc
			icon = orDefault(r.Emoji, icon)
		}
		if pl.UserID == p.LeaderID {
			icon = b.game.LeaderEmoji
		}
		if pl.CP > 0 {
			desc += " · CP " + l.CP(pl.CP)
		}
		if pl.GuildName != "" {
			desc += " · " + pl.GuildName
		}
		label := pl.Name
		if pl.Char != "" {
			label += " · " + pl.Char
		}
		if p.IsReserve(pl.UserID) {
			label = "🪑 " + label
		}
		opts = append(opts, discordgo.SelectMenuOption{
			Label: truncate(label, 100), Value: pl.UserID, Description: truncate(desc, 100), Emoji: emoji(icon),
		})
	}
	return opts
}

// Discord allows at most 25 options per select menu.
const maxSelectValues = 25

func selectRow(id, placeholder string, maxValues int, opts []discordgo.SelectMenuOption) discordgo.ActionsRow {
	one := 1
	return discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.SelectMenu{
		MenuType: discordgo.StringSelectMenu, CustomID: id, Placeholder: placeholder,
		MinValues: &one, MaxValues: min(maxValues, len(opts)), Options: opts,
	}}}
}

func statusColor(s lfg.Status) int {
	switch s {
	case lfg.StatusOpen:
		return colorOpen
	case lfg.StatusFull:
		return colorFull
	}
	return colorClosed
}

func container(color int, comps ...discordgo.MessageComponent) discordgo.Container {
	return discordgo.Container{AccentColor: &color, Components: comps}
}

func text(s string) discordgo.TextDisplay { return discordgo.TextDisplay{Content: s} }

// maxMessageText is Discord's limit for all the text in a Components V2
// message.
const maxMessageText = 4000

// texts are the contents of every text display in comps, nested ones too.
func texts(comps ...discordgo.MessageComponent) []string {
	var out []string
	for _, c := range comps {
		switch v := c.(type) {
		case discordgo.TextDisplay:
			out = append(out, v.Content)
		case discordgo.Container:
			out = append(out, texts(v.Components...)...)
		case discordgo.Section:
			out = append(out, texts(v.Components...)...)
		}
	}
	return out
}

// shownLength is how many characters the strings take once their emojis
// are swapped for the bot's icons, which are far longer.
func (b *Bot) shownLength(strs ...string) int {
	n := 0
	for _, s := range strs {
		if b.icons.text != nil {
			s = b.icons.text.Replace(s)
		}
		n += utf8.RuneCountInString(s)
	}
	return n
}

func divider() discordgo.Separator {
	on, size := true, discordgo.SeparatorSpacingSizeSmall
	return discordgo.Separator{Divider: &on, Spacing: &size}
}

// notice is a one-line container used for confirmations and errors.
func notice(color int, s string) discordgo.MessageComponent { return container(color, text(s)) }

var customEmoji = regexp.MustCompile(`^<(a?):(\w+):(\d+)>$`)

// emoji accepts a unicode emoji or a custom one written as <:name:id>.
func emoji(s string) *discordgo.ComponentEmoji {
	if s == "" {
		return nil
	}
	if m := customEmoji.FindStringSubmatch(s); m != nil {
		return &discordgo.ComponentEmoji{Name: m[2], ID: m[3], Animated: m[1] == "a"}
	}
	return &discordgo.ComponentEmoji{Name: s}
}

// zeroWidthSpace after "@" stops @everyone and @here from working.
const zeroWidthSpace = string(rune(0x200B))

var markdownChars = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, ">", `\>`, "#", `\#`,
	"@", "@"+zeroWidthSpace)

var markdownEscapes = strings.NewReplacer(`\\`, `\`, `\*`, "*", `\_`, "_", `\~`, "~", "\\`", "`", `\|`, "|", `\>`, ">", `\#`, "#",
	"@"+zeroWidthSpace, "@")

// escape keeps user-written text from breaking the layout or pinging anyone.
func escape(s string) string { return markdownChars.Replace(s) }

// unescape reads back what escape wrote.
func unescape(s string) string { return markdownEscapes.Replace(s) }

func quote(s string) string { return "> " + strings.ReplaceAll(s, "\n", "\n> ") }

// threadName names the thread under a post, e.g. "17.12. 20:00 CET · Krao
// Cave · Conquest · Leader": the start comes first, so the threads read as
// a schedule. Thread names are plain text of up to 100 characters, which
// can't show a time in each reader's own zone the way the card does; the
// start is in the leader's zone, named for readers in another.
func (b *Bot) threadName(p lfg.Post) string {
	var parts []string
	if !p.StartAt.IsZero() {
		zone := b.leaderZone(p)
		parts = append(parts, p.StartAt.In(zone).Format("02.01. 15:04")+" "+zoneName(zone, p.StartAt))
	}
	dungeon := b.game.DungeonOrUnknown(p.DungeonID)
	parts = append(parts, dungeon.Name)
	if m, ok := dungeon.Mode(p.ModeID); ok {
		parts = append(parts, m.Name)
	}
	if p.LeaderName != "" {
		parts = append(parts, p.LeaderName)
	}
	return truncate(strings.Join(parts, " · "), 100)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
