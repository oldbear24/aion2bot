package bot

import (
	"maps"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/i18n"
	"aion2bot/internal/lfg"
)

// The notes the bot posts in the threads under a post are cards like the
// post itself, in the colour of what happened: a heading and who it is
// for, a divider, then the details and a small footer. Each is rendered
// for one server, in its language, so the people on it are linked with
// mentions where Discord can resolve them; only the users the caller lets
// through allowed_mentions are pinged.

// joinNote tells the leader that a player wants to join, or signed up as a
// reserve, with a Manage button to accept them.
//
// A rally's player is in already, and so is a player the leader invited;
// the leader hears about the first one.
func (b *Bot) joinNote(p lfg.Post, pl lfg.Player, reserve bool, guildID string, l i18n.Lang) discordgo.MessageComponent {
	color, title, intro, hint := colorOpen, "thread.join_title", "thread.join", "thread.join_hint"
	switch {
	case reserve:
		color, title, intro, hint = colorFull, "thread.reserve_title", "thread.reserve", "thread.reserve_hint"
	// Only an invitation takes a player into a dungeon party at once.
	case !p.Rally && p.InParty(pl.UserID):
		title, intro, hint = "thread.invite_joined_title", "thread.invite_joined", "thread.invite_joined_hint"
	}
	intro, hint = textFor(intro, p.Rally), textFor(hint, p.Rally)
	leader := who(p.LeaderID, p.LeaderName, b.mentionable(p.LeaderID, p.GuildID, guildID))
	return container(color,
		text(l.T(title)+"\n"+l.T(intro, leader, b.runName(p))+"\n"+b.memberLine(p, pl, guildID, false, l)),
		divider(),
		discordgo.Section{Components: []discordgo.MessageComponent{text(l.T(hint))}, Accessory: manageButton(p.ID, true, l)},
		text(l.T("thread.join_footer")),
	)
}

// welcomeNote tells a player they are in the party: accepted by the
// leader, or moved up from the reserves.
func (b *Bot) welcomeNote(p lfg.Post, pl lfg.Player, promoted bool, guildID string, l i18n.Lang) discordgo.MessageComponent {
	title, intro := "thread.accepted_title", "thread.accepted"
	if promoted {
		title, intro = "thread.promoted_title", "thread.promoted"
	}
	player := who(pl.UserID, pl.Name, b.mentionable(pl.UserID, pl.GuildID, guildID))
	leader := who(p.LeaderID, p.LeaderName, b.mentionable(p.LeaderID, p.GuildID, guildID))
	details := []string{
		l.T("thread.playing", b.bringing(p, pl)),
		l.T("card.start") + postStart(p, l),
	}
	if p.LeaderChar != "" {
		details = append(details, l.T("thread.leader_char", charTag(p.LeaderChar)))
	}
	return container(colorOpen,
		text(l.T(title)+"\n"+l.T(intro, player, leader, b.runName(p))),
		divider(),
		text(strings.Join(details, "\n")+"\n"+l.T("thread.invite_footer")),
	)
}

// leaveNote tells the threads a player left the post: the party, the
// reserves, or the players waiting for the leader. It shows how the party
// stands now; a reserve who moved up into the slot gets a welcome of their
// own.
func (b *Bot) leaveNote(p lfg.Post, r lfg.Removal, guildID string, l i18n.Lang) discordgo.MessageComponent {
	intro := "thread.left_applicant"
	switch {
	case r.WasAccepted:
		intro = textFor("thread.left", p.Rally)
	case r.WasReserve:
		intro = "thread.left_reserve"
	}
	return container(colorClosed,
		text(l.T("thread.left_title")+"\n"+l.T(intro, b.runName(p))+"\n"+b.memberLine(p, r.Player, guildID, false, l)),
		divider(),
		text(b.statusLine(p, l)),
	)
}

// reminderNote tells the party the run starts soon, and lists who is in
// it, by role. The roster shows the leader's character name, so it needs
// no line of its own.
func (b *Bot) reminderNote(p lfg.Post, guildID string, l i18n.Lang) discordgo.MessageComponent {
	at := p.StartAt.Unix()
	party := b.partyByRole(p)
	room := rosterBudget
	roster := l.T("roster.in_party", len(party)) +
		playerList(party, func(pl lfg.Player) string { return b.memberLine(p, pl, guildID, false, l) }, &room, l)
	return container(colorFull,
		text(l.T("thread.reminder_title", at)+"\n"+l.T("thread.reminder", b.runName(p), at)),
		divider(),
		text(roster),
	)
}

// rallyReminderNote is the reminder for a rally, which may be too big for
// its roster to name everyone: it mentions the users pinged with it
// instead, followed by how the group stands.
func (b *Bot) rallyReminderNote(p lfg.Post, users []string, l i18n.Lang) discordgo.MessageComponent {
	at := p.StartAt.Unix()
	mentions := make([]string, 0, len(users))
	for _, id := range users {
		mentions = append(mentions, "<@"+id+">")
	}
	return container(colorFull,
		text(l.T("thread.reminder_title", at)+"\n"+l.T("thread.reminder", b.runName(p), at)),
		divider(),
		text(strings.Join(mentions, " ")+"\n-# "+b.statusLine(p, l)),
	)
}

// changesNote tells the threads what the leader changed on the post. The
// caller checks that something did.
func (b *Bot) changesNote(before, after lfg.Post, guildID string, l i18n.Lang) discordgo.MessageComponent {
	var lines []string
	if !before.StartAt.Equal(after.StartAt) {
		lines = append(lines, l.T("card.start")+postStart(after, l))
	}
	if before.MinGS != after.MinGS {
		gs := l.T("thread.gs_none")
		if after.MinGS > 0 {
			gs = l.GS(after.MinGS) + "+"
		}
		lines = append(lines, l.T("thread.gs", gs))
	}
	if before.Note != after.Note {
		lines = append(lines, l.T("thread.note", orDefault(escape(after.Note), l.T("draft.no_note"))))
	}
	if !slices.Equal(before.LookingFor, after.LookingFor) {
		lines = append(lines, l.T("thread.looking", b.lookingForList(after.LookingFor, l)))
	}
	if before.Faction != after.Faction {
		icon, name := "👥", l.T("draft.faction_any")
		if f, ok := b.game.Faction(after.Faction); ok {
			icon, name = f.Emoji, f.Name
		}
		lines = append(lines, strings.TrimSpace(l.T("thread.faction", icon, name)))
	}
	if before.Server != after.Server {
		lines = append(lines, serverSummary(after.Server, l))
	}
	if !maps.Equal(before.RoleLimits, after.RoleLimits) {
		lines = append(lines, l.T("draft.roles", b.limitsList(after.RoleLimits, l)))
	}
	leader := who(after.LeaderID, after.LeaderName, b.mentionable(after.LeaderID, after.GuildID, guildID))
	return container(statusColor(after.Status),
		text(l.T("thread.edited_title")+"\n"+l.T("thread.edited", leader)),
		divider(),
		text(strings.Join(lines, "\n")),
	)
}

// moveNote tells the threads the leader took the post to another dungeon
// or mode, and how the party stands there.
func (b *Bot) moveNote(before, after lfg.Post, guildID string, l i18n.Lang) discordgo.MessageComponent {
	leader := who(after.LeaderID, after.LeaderName, b.mentionable(after.LeaderID, after.GuildID, guildID))
	return container(statusColor(after.Status),
		text(l.T(textFor("thread.moved_title", after.Rally))+"\n"+l.T("thread.moved", leader, b.runName(before), b.runName(after))),
		divider(),
		text(b.statusLine(after, l)),
	)
}

// reopenNote tells the threads the leader put an ended post back up.
func (b *Bot) reopenNote(p lfg.Post, guildID string, l i18n.Lang) discordgo.MessageComponent {
	leader := who(p.LeaderID, p.LeaderName, b.mentionable(p.LeaderID, p.GuildID, guildID))
	return container(statusColor(p.Status),
		text(l.T("thread.reopened_title")+"\n"+l.T("thread.reopened", leader)),
		divider(),
		text(b.statusLine(p, l)),
	)
}

// restoredNote tells the threads the post is back after the bot lost it, and
// who has to join again. They go by name, as the bot can't tell who they are.
func (b *Bot) restoredNote(p lfg.Post, left []string, l i18n.Lang) discordgo.MessageComponent {
	return container(statusColor(p.Status),
		text(l.T("thread.reopened_title")+"\n"+l.T("thread.restored")),
		divider(),
		text(b.statusLine(p, l)+rejoinLine(left, l)),
	)
}

// handOverNote tells the threads a party member took over the post, and
// the new leader, who is pinged with it, how to manage it. byGuild is the
// server whose moderators handed it over, or empty for the old leader.
func (b *Bot) handOverNote(before, after lfg.Post, stayed bool, byGuild, guildID string, l i18n.Lang) discordgo.MessageComponent {
	next := who(after.LeaderID, after.LeaderName, b.mentionable(after.LeaderID, after.GuildID, guildID))
	old := who(before.LeaderID, before.LeaderName, b.mentionable(before.LeaderID, before.GuildID, guildID))
	what := l.T("thread.hand_left", old)
	if stayed {
		what = l.T("thread.hand_stayed", old)
	}
	what += "\n" + l.T("thread.hand_hint")
	if byGuild != "" {
		what += "\n" + l.T("thread.hand_by_mods", escape(orDefault(b.guildName(byGuild), byGuild)))
	}
	return container(statusColor(after.Status),
		text(l.T("thread.hand_title", b.game.LeaderEmoji)+"\n"+l.T("thread.hand", next, b.runName(after), old)),
		divider(),
		discordgo.Section{Components: []discordgo.MessageComponent{text(what)}, Accessory: manageButton(after.ID, true, l)},
	)
}

// threadButtons are the card's Join, Leave and Manage, posted first in the
// thread under a post, with the button for a reserve's place on a dungeon
// run. Discord shows the card again at the top of the thread, but its
// buttons can't be pressed there.
//
// They never change: the handlers go by the post as it is, and once the post
// ends its threads are archived, so nothing in them can be pressed until it
// is reopened. They sit outside a box, unlike the card's, so a click on them
// after the post is gone isn't taken for one on a card left behind (see
// findCard).
func threadButtons(postID string, rally bool, l i18n.Lang) []discordgo.MessageComponent {
	buttons := []discordgo.MessageComponent{joinButton(postID, l)}
	if !rally {
		buttons = append(buttons, reserveButton(postID, l))
	}
	buttons = append(buttons, leaveButton(postID, l), manageButton(postID, true, l))
	return []discordgo.MessageComponent{text(l.T("thread.buttons")), discordgo.ActionsRow{Components: buttons}}
}

// manageButton opens the leader's panel. It is grey where everyone sees
// it, on the card and in the threads, and green where only the leader
// does.
func manageButton(postID string, public bool, l i18n.Lang) discordgo.Button {
	style := discordgo.SuccessButton
	if public {
		style = discordgo.SecondaryButton
	}
	return discordgo.Button{CustomID: customID(actManage, postID), Label: l.T("card.manage"), Style: style, Emoji: emoji("⚙️")}
}
