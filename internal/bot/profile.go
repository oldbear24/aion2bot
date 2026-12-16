package bot

import (
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/config"
	"aion2bot/internal/i18n"
	"aion2bot/internal/lfg"
)

// The /profile panel uses "lfgp:<field>"; every change is saved at once.
// Its button opens the form for what is typed, whose answer is
// idProfileModal.
const (
	profilePrefix  = "lfgp:"
	profChoice     = "choice"
	profFaction    = "faction"
	profZone       = "tz"
	profRemind     = "remind"
	profDM         = "dm"
	profEdit       = "edit"
	idProfileModal = profilePrefix + "save"
)

// maxChar is the longest in-game character or game server name the bot
// keeps.
const maxChar = 24

// /profile shows what a player saved about themselves, to change it: their
// main role and class, which the join form starts from, their faction,
// character, game server and Combat Power, which /lfg-find and /lfg-notify
// match runs to, their time zone, whether they want reminders before runs
// start, and whether the bot pings them in the threads or by DM.
func (b *Bot) cmdProfile(i *discordgo.Interaction) error {
	userID, _ := interactionUser(i)
	prof, _ := b.store.Profile(userID)
	return b.reply(i, b.profilePanel(prof, string(i.Locale), "", lang(i)))
}

// profilePanel shows a profile with a menu for each choice and a button for
// what is typed. Until the player picks a time zone, it shows the one
// guessed from their Discord language, which start times are read in.
func (b *Bot) profilePanel(prof lfg.Profile, locale, done string, l i18n.Lang) discordgo.MessageComponent {
	unset := l.T("profile.unset")
	plays := unset
	if prof.ClassID != "" {
		plays = b.choiceText(prof.ClassID, prof.RoleID)
	}
	char := orDefault(charTag(prof.Char), unset)
	cp := unset
	if prof.CP > 0 {
		cp = l.CP(prof.CP)
	}
	summary := l.T("profile.plays", plays) + "\n" + l.T("profile.char_line", char) + "\n" +
		l.T("profile.server_line", orDefault(escape(prof.Server), unset)) + "\n" + l.T("profile.cp_line", cp)
	zone := prof.TimeZone
	if zone == "" {
		zone = guessZone(locale)
	}

	head := l.T("profile.title_panel")
	if done != "" {
		head += "\n" + done
	}
	comps := []discordgo.MessageComponent{
		text(head),
		text(summary),
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{CustomID: profilePrefix + profEdit, Label: l.T("profile.edit"), Style: discordgo.PrimaryButton,
				Emoji: emoji("✏️")},
		}},
		divider(),
		text(l.T("profile.choice_label")),
		selectRow(profilePrefix+profChoice, l.T("profile.choice_ph"), 1,
			b.choiceOptions(b.game.Choices([]string{config.AnyID}), profileChoice(prof))),
	}
	if len(b.game.Factions) > 0 {
		comps = append(comps,
			text(l.T("profile.faction_label")),
			selectRow(profilePrefix+profFaction, l.T("profile.faction_ph"), 1, b.factionOptions(prof.Faction)))
	}
	comps = append(comps,
		text(l.T("profile.tz_label")),
		selectRow(profilePrefix+profZone, l.T("profile.tz_ph"), 1, zoneOptions(zone, l, time.Now())),
		text(l.T("profile.remind_label", l.N(b.game.ReminderMinutes, "n.minutes"))),
		selectRow(profilePrefix+profRemind, l.T("profile.remind"), 1, []discordgo.SelectMenuOption{
			{Label: l.T("profile.remind_on"), Value: "on", Emoji: emoji("⏰"), Default: !prof.SkipReminders},
			{Label: l.T("profile.remind_off"), Value: "off", Emoji: emoji("🔕"), Default: prof.SkipReminders},
		}),
		text(l.T("profile.dm_label")),
		selectRow(profilePrefix+profDM, l.T("profile.dm"), 1, []discordgo.SelectMenuOption{
			{Label: l.T("profile.dm_off"), Value: "off", Emoji: emoji("💬"), Default: !prof.ByDM},
			{Label: l.T("profile.dm_on"), Value: "on", Emoji: emoji("📩"), Default: prof.ByDM},
		}),
		text(l.T("profile.footer")),
	)
	return container(colorFull, comps...)
}

// profileForm asks for what a player types about themselves: their
// character's name and game server, and their Combat Power.
func (b *Bot) profileForm(prof lfg.Profile, l i18n.Lang) modal {
	optional := false
	cp := ""
	if prof.CP > 0 {
		cp = strconv.Itoa(prof.CP)
	}
	return modal{
		CustomID: idProfileModal,
		Title:    l.T("profile.title"),
		Components: []discordgo.MessageComponent{
			charInput(prof.Char, l),
			serverInput(prof.Server, l.T("profile.server_help"), false, l),
			discordgo.Label{
				Label:       l.T("profile.cp"),
				Description: l.T("profile.cp_help"),
				Component: discordgo.TextInput{CustomID: "cp", Style: discordgo.TextInputShort, Value: cp,
					Placeholder: l.T("join.cp_ph"), Required: &optional, MaxLength: cpInputLength},
			},
		},
	}
}

// onProfile saves a choice made on the /profile panel, or opens the form.
func (b *Bot) onProfile(i *discordgo.Interaction, field string, values []string) error {
	userID, _ := interactionUser(i)
	l := lang(i)
	prof, ok := b.store.Profile(userID)
	if !ok {
		prof = lfg.Profile{UserID: userID}
	}
	old := prof
	value := first(values)
	switch field {
	case profEdit:
		return b.showModal(i, b.profileForm(prof, l))
	case profChoice:
		classID, roleID, _ := strings.Cut(value, "|")
		if !b.game.Fits([]string{config.AnyID}, classID, roleID) {
			return b.update(i, b.profilePanel(prof, string(i.Locale), "⚠️ "+l.T("profile.bad_choice"), l))
		}
		prof.ClassID, prof.RoleID = classID, roleID
	case profFaction:
		if faction := b.knownFaction(value); faction != "" {
			prof.Faction = faction
		}
	case profZone:
		if slices.Contains(timeZones, value) {
			prof.TimeZone = value
		}
	case profRemind:
		prof.SkipReminders = value == "off"
	case profDM:
		if value == "on" && !prof.ByDM {
			return b.turnOnDMs(i, prof)
		}
		prof.ByDM = value == "on"
	}
	return b.updateProfile(i, old, prof)
}

// turnOnDMs has the player's pings sent by DM from now on, once a first DM
// says so. Discord refuses DMs from the bot to a player who doesn't take
// DMs from the members of the servers they share; they stay pinged in the
// threads, and the panel says what to change. The panel is redrawn once the
// DM went out, as it may take longer than Discord waits for an answer.
func (b *Bot) turnOnDMs(i *discordgo.Interaction, prof lfg.Profile) error {
	l := lang(i)
	if err := b.respond(i, discordgo.InteractionResponseDeferredMessageUpdate, nil); err != nil {
		return err
	}
	if !b.dm(prof.UserID, notice(colorOpen, l.T("dm.by_dm", b.cmd("profile")))) {
		return b.editReply(i, b.profilePanel(prof, string(i.Locale), "⚠️ "+l.T("profile.dm_refused"), l))
	}
	// A join meanwhile may have changed the profile.
	if now, ok := b.store.Profile(prof.UserID); ok {
		prof = now
	}
	prof.ByDM = true
	if err := b.store.SetProfile(prof); err != nil {
		b.editReply(i, notice(colorClosed, errorText(err, l)))
		return err
	}
	return b.editReply(i, b.profilePanel(prof, string(i.Locale), l.T("profile.dm_saved"), l))
}

// onProfileSubmit saves the character, game server and Combat Power from the
// form opened on the /profile panel.
func (b *Bot) onProfileSubmit(i *discordgo.Interaction) error {
	userID, _ := interactionUser(i)
	l := lang(i)
	values := modalValues(i.ModalSubmitData().Components)
	prof, ok := b.store.Profile(userID)
	if !ok {
		prof = lfg.Profile{UserID: userID}
	}
	cp, err := parseCP(first(values["cp"]))
	if err != nil {
		return b.update(i, b.profilePanel(prof, string(i.Locale), "⚠️ "+l.T("profile.bad_cp"), l))
	}
	old := prof
	prof.CP, prof.Char, prof.Server = cp, cleanChar(first(values["char"])), cleanChar(first(values["server"]))
	return b.updateProfile(i, old, prof)
}

// updateProfile saves a profile changed from old, redraws the panel it was
// changed on, and shows the change on the player's runs.
func (b *Bot) updateProfile(i *discordgo.Interaction, old, prof lfg.Profile) error {
	l := lang(i)
	if err := b.store.SetProfile(prof); err != nil {
		b.update(i, notice(colorClosed, errorText(err, l)))
		return err
	}
	err := b.update(i, b.profilePanel(prof, string(i.Locale), l.T("profile.saved_now"), l))
	b.followProfile(old, prof)
	return err
}

// followProfile puts the character name and Combat Power a player saved in
// /profile on the open runs they are on, so the leader and the party see
// them. Their entries of the character the profile names, or of none,
// follow it. A new name counts as the character renamed, so the entries
// of the old name follow too, unless the player is already on a run as the
// new one: then they switched to another character, and the old one's
// entries stay, as on an alt.
func (b *Bot) followProfile(old, prof lfg.Profile) {
	if old.Char == prof.Char && old.CP == prof.CP {
		return
	}
	var posts []lfg.Post
	for _, p := range b.store.PostsOf(prof.UserID) {
		if p.Active() {
			posts = append(posts, p)
		}
	}
	of := []string{prof.Char}
	if old.Char != "" && prof.Char != "" && !strings.EqualFold(old.Char, prof.Char) &&
		!slices.ContainsFunc(posts, func(p lfg.Post) bool { return p.Plays(prof.UserID, prof.Char) }) {
		of = append(of, old.Char)
	}
	for _, p := range posts {
		_, err := b.store.UpdatePost(p.ID, func(stored *lfg.Post) error {
			if !stored.Active() || !stored.ShowCharacter(prof.UserID, of, prof.Char, prof.CP) {
				return errUnchanged
			}
			return nil
		})
		switch {
		case err == nil:
			b.scheduleSync(p.ID)
		case !errors.Is(err, errUnchanged):
			log.Printf("show the profile of %s on post %s: %v", prof.UserID, p.ID, err)
		}
	}
}

func (b *Bot) saveProfile(prof lfg.Profile) {
	if err := b.store.SetProfile(prof); err != nil {
		log.Printf("save profile of %s: %v", prof.UserID, err)
	}
}

// charInput asks for the in-game character name, in /profile and the join
// form.
func charInput(char string, l i18n.Lang) discordgo.Label {
	optional := false
	return discordgo.Label{
		Label:       l.T("profile.char"),
		Description: l.T("profile.char_help"),
		Component: discordgo.TextInput{CustomID: "char", Style: discordgo.TextInputShort, Value: char,
			Placeholder: l.T("profile.char_ph"), Required: &optional, MaxLength: maxChar},
	}
}

// cleanChar keeps a typed character name on one line and without
// backticks, which would break the code span it is shown in.
func cleanChar(s string) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "`", "")), " ")
	return truncate(s, maxChar)
}

// charTag shows a character name so it is easy to copy for an in-game
// whisper or invite.
func charTag(char string) string {
	if char == "" {
		return ""
	}
	return "`" + char + "`"
}

// charSuffix is " · `Name`" after a player's Discord name.
func charSuffix(char string) string {
	if char == "" {
		return ""
	}
	return " · " + charTag(char)
}

// rememberJoin keeps the player's profile current: the Combat Power,
// character name, faction and game server follow their latest join, as
// they belong to the character they joined with, while a main role and
// class they saved themselves stays.
func (b *Bot) rememberJoin(pl lfg.Player, faction, server string) {
	prof, ok := b.store.Profile(pl.UserID)
	if ok && pl.CP == 0 && pl.Char == "" && faction == "" && server == "" {
		return
	}
	if !ok {
		prof = lfg.Profile{UserID: pl.UserID, ClassID: pl.ClassID, RoleID: pl.RoleID}
	}
	if pl.CP > 0 {
		prof.CP = pl.CP
	}
	if pl.Char != "" {
		prof.Char = pl.Char
	}
	if faction != "" {
		prof.Faction = faction
	}
	if server != "" {
		prof.Server = server
	}
	b.saveProfile(prof)
}

// profileChoice is the class/role pair a player saved, as menus use it.
func profileChoice(prof lfg.Profile) []string {
	if prof.ClassID == "" {
		return nil
	}
	return []string{prof.ClassID + "|" + prof.RoleID}
}

// choiceOptions turns class/role combinations into menu options, with the
// selected "class|role" pairs pre-selected when they are on offer.
func (b *Bot) choiceOptions(choices []config.Choice, selected []string) []discordgo.SelectMenuOption {
	opts := make([]discordgo.SelectMenuOption, 0, len(choices))
	for _, c := range choices {
		value := c.Class.ID + "|" + c.Role.ID
		opts = append(opts, discordgo.SelectMenuOption{
			Label:   strings.TrimPrefix(c.Role.Name+" · "+c.Class.Name, " · "),
			Value:   value,
			Emoji:   emoji(orDefault(c.Role.Emoji, c.Class.Emoji)),
			Default: slices.Contains(selected, value),
		})
	}
	return opts
}

// choiceText is "🟦 Tank · ⚔️ Gladiator", or just the class without a role.
func (b *Bot) choiceText(classID, roleID string) string {
	c := b.game.ClassOrUnknown(classID)
	s := strings.TrimSpace(c.Emoji + " " + c.Name)
	if r, ok := b.game.Role(roleID); ok {
		s = strings.TrimSpace(r.Emoji+" "+r.Name) + " · " + s
	}
	return s
}
