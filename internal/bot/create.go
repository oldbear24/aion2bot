package bot

import (
	"errors"
	"fmt"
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

// Drafts are dropped after this long without a click.
const draftTTL = time.Hour

// draft is a post being filled in on the /lfg or /lfg-abyss panel. Drafts
// live in memory only; after a restart the panel asks the user to run the
// command again.
type draft struct {
	// Abyss is set on the /lfg-abyss panel: the post is a rally to an
	// Abyss event, with a group size instead of a missing count.
	Abyss      bool
	DungeonID  string
	ModeID     string
	LookingFor []string
	Missing    int
	// Size is a rally's group size, the leader included; zero is no limit.
	Size int
	// Class and Role are what the leader plays, from their profile until
	// they pick something else.
	Class string
	Role  string
	// Faction is the side the post is for, and Server the game server a
	// rally gathers on; both start from the profile, except that a dungeon
	// run starts open to any faction.
	Faction string
	Server  string
	// RoleNeeds is how many players of each role a dungeon party needs at
	// least, the leader included. A form replaces it whole, so copies of a
	// draft never share a changed map.
	RoleNeeds map[string]int
	MinCP     int
	Note      string
	// StartAt is when the run starts, zero for "as soon as the party is
	// full". StartInput is what the leader typed, to show it again.
	StartAt    time.Time
	StartInput string
	// Zone is the leader's time zone, which typed start times are read in.
	Zone *time.Location
	// Problem is a catalog key shown on the panel after invalid input.
	Problem string
	touched time.Time
}

func (d draft) zone() *time.Location {
	if d.Zone != nil {
		return d.Zone
	}
	return time.UTC
}

// draftKey keeps a player's /lfg and /lfg-abyss drafts apart, so both
// panels can be open at once.
func draftKey(userID string, abyss bool) string {
	if abyss {
		return userID + ":abyss"
	}
	return userID
}

func (b *Bot) getDraft(userID string, abyss bool) (draft, bool) {
	b.draftMu.Lock()
	defer b.draftMu.Unlock()
	d, ok := b.drafts[draftKey(userID, abyss)]
	if !ok {
		return draft{}, false
	}
	return *d, true
}

func (b *Bot) putDraft(userID string, d draft) {
	b.draftMu.Lock()
	defer b.draftMu.Unlock()
	d.touched = time.Now()
	b.drafts[draftKey(userID, d.Abyss)] = &d
}

func (b *Bot) dropDraft(userID string, abyss bool) {
	b.draftMu.Lock()
	defer b.draftMu.Unlock()
	delete(b.drafts, draftKey(userID, abyss))
}

// draftCommand is the command that opens a draft's panel.
func draftCommand(abyss bool) string {
	if abyss {
		return "lfg-abyss"
	}
	return "lfg"
}

// draftDungeon is the draft's dungeon, or its Abyss event on the
// /lfg-abyss panel.
func (b *Bot) draftDungeon(d draft) (config.Dungeon, bool) {
	dungeon, ok := b.game.Dungeon(d.DungeonID)
	return dungeon, ok && dungeon.Abyss == d.Abyss
}

func (b *Bot) dropStaleDrafts(now time.Time) {
	b.draftMu.Lock()
	defer b.draftMu.Unlock()
	for id, d := range b.drafts {
		if now.Sub(d.touched) > draftTTL {
			delete(b.drafts, id)
		}
	}
}

// selectDungeon switches the draft to a dungeon, starting at its first
// mode. The /lfg-abyss panel takes only Abyss events, and /lfg only
// dungeons.
func (b *Bot) selectDungeon(d *draft, dungeonID string) {
	dungeon, ok := b.game.Dungeon(dungeonID)
	if !ok || dungeon.Abyss != d.Abyss {
		return
	}
	d.DungeonID, d.ModeID = dungeon.ID, ""
	if len(dungeon.Modes) > 0 {
		d.ModeID = dungeon.Modes[0].ID
	}
	b.applyMode(d)
}

func (b *Bot) selectMode(d *draft, modeID string) {
	dungeon, _ := b.draftDungeon(*d)
	if _, ok := dungeon.Mode(modeID); ok {
		d.ModeID = modeID
		b.applyMode(d)
	}
}

// applyMode keeps the missing count within the mode's party size. The
// minimum Combat Power is left alone: it is optional and up to the leader.
func (b *Bot) applyMode(d *draft) {
	d.Missing = min(d.Missing, b.draftMaxMissing(*d))
}

func (b *Bot) draftMaxMissing(d draft) int {
	if dungeon, ok := b.game.Dungeon(d.DungeonID); ok {
		return dungeon.MaxMissing(d.ModeID, b.game.MaxMissing)
	}
	return b.game.MaxMissing
}

// gameMinCP is the Combat Power the game itself requires for the draft's mode.
func (b *Bot) gameMinCP(d draft) int {
	dungeon, _ := b.game.Dungeon(d.DungeonID)
	m, _ := dungeon.Mode(d.ModeID)
	return m.CP
}

// /lfg opens the create panel, in the leader's language, open to any
// faction until the leader picks one; /lfg-abyss opens it for a rally to
// an Abyss event, on the faction from the profile (a rally needs one),
// open to any class until the leader says otherwise, and with no limit on
// its size.
func (b *Bot) cmdLFG(i *discordgo.Interaction, abyss bool) error {
	userID, _ := interactionUser(i)
	l := lang(i)
	if b.store.Blocked(userID, i.GuildID) {
		return b.reply(i, notice(colorClosed, l.T("blocked.post")))
	}
	if open := b.store.ActivePostsByLeader(userID); len(open) >= b.game.MaxRunsPerLeader {
		return b.reply(i, b.tooManyRuns(open, l))
	}
	if len(b.store.Targets(i.GuildID)) == 0 {
		return b.reply(i, notice(colorClosed, l.T("draft.nowhere")))
	}
	prof, _ := b.store.Profile(userID)
	d := draft{Abyss: abyss, Missing: 1, Class: prof.ClassID, Role: prof.RoleID,
		Server: prof.Server, Zone: b.timeZone(userID, i.Locale)}
	if abyss {
		d.LookingFor, d.Faction = []string{config.AnyID}, b.knownFaction(prof.Faction)
	}
	b.putDraft(userID, d)
	return b.reply(i, b.draftPanel(d, l))
}

func (b *Bot) onDraft(i *discordgo.Interaction, field string, values []string, abyss bool) error {
	userID, name := interactionUser(i)
	l := lang(i)
	d, ok := b.getDraft(userID, abyss)
	if !ok {
		return b.update(i, notice(colorClosed, l.T("draft.expired", b.cmd(draftCommand(abyss)))))
	}
	d.Problem = ""

	switch field {
	case fieldDungeon:
		b.selectDungeon(&d, first(values))
	case fieldMode:
		b.selectMode(&d, first(values))
	case fieldLookingFor:
		d.LookingFor = b.normalizeLookingFor(values, d.LookingFor)
	case fieldMissing:
		if n, err := strconv.Atoi(first(values)); err == nil && n >= 1 {
			d.Missing = min(n, b.draftMaxMissing(d))
		}
	case fieldSize:
		if n, err := strconv.Atoi(first(values)); err == nil && slices.Contains(rallySizes, n) {
			d.Size = n
		}
	case fieldPlays:
		if classID, roleID, _ := strings.Cut(first(values), "|"); b.game.Fits([]string{config.AnyID}, classID, roleID) {
			d.Class, d.Role = classID, roleID
		}
	case fieldFaction:
		if faction := b.knownFaction(first(values)); faction != "" {
			d.Faction = faction
		} else if first(values) == config.AnyID && !d.Abyss {
			d.Faction = ""
		}
	case fieldDetails:
		return b.showModal(i, b.detailsModal(d, l))
	case fieldRoles:
		if d.Abyss {
			break
		}
		dungeon, _ := b.draftDungeon(d)
		return b.showModal(i, b.rolesModal(draftID(fieldRoles, false), dungeon.PartySizeFor(d.ModeID), d.RoleNeeds, l))
	case fieldPost:
		return b.postDraft(i, userID, name, d)
	case fieldCancel:
		b.dropDraft(userID, abyss)
		return b.update(i, notice(colorClosed, l.T("draft.cancelled", b.cmd(draftCommand(abyss)))))
	}
	b.putDraft(userID, d)
	return b.update(i, b.draftPanel(d, l))
}

// onDraftDetails handles the Combat Power, time & note form. It was opened
// from the panel, so the answer updates the panel in place.
func (b *Bot) onDraftDetails(i *discordgo.Interaction, abyss bool) error {
	userID, _ := interactionUser(i)
	l := lang(i)
	d, ok := b.getDraft(userID, abyss)
	if !ok {
		return b.update(i, notice(colorClosed, l.T("draft.expired", b.cmd(draftCommand(abyss)))))
	}
	values := modalValues(i.ModalSubmitData().Components)
	d.Problem = ""
	d.Note = strings.TrimSpace(first(values["note"]))
	if d.Abyss {
		d.Server = cleanChar(first(values["server"]))
	}

	if cp, err := parseCP(first(values["cp"])); err != nil {
		d.Problem = "draft.bad_cp"
	} else {
		d.MinCP = cp
	}

	now := time.Now()
	d.StartInput = strings.TrimSpace(first(values["start"]))
	at, err := parseStart(d.StartInput, d.zone(), now)
	switch {
	case err != nil:
		d.Problem = "draft.bad_start"
	case startProblem(at, now) != "":
		d.Problem = startProblem(at, now)
	default:
		d.StartAt = at
	}
	b.putDraft(userID, d)
	return b.update(i, b.draftPanel(d, l))
}

// onDraftRoles handles the roles needed form of the /lfg panel, which it
// updates in place.
func (b *Bot) onDraftRoles(i *discordgo.Interaction) error {
	userID, _ := interactionUser(i)
	l := lang(i)
	d, ok := b.getDraft(userID, false)
	if !ok {
		return b.update(i, notice(colorClosed, l.T("draft.expired", b.cmd(draftCommand(false)))))
	}
	d.Problem = ""
	d.RoleNeeds = b.roleNeeds(modalValues(i.ModalSubmitData().Components))
	b.putDraft(userID, d)
	return b.update(i, b.draftPanel(d, l))
}

// needsTooMany reports whether the roles a draft needs take more players
// than it misses, besides the leader.
func (b *Bot) needsTooMany(d draft) bool {
	p := lfg.Post{LeaderClass: d.Class, LeaderRole: d.Role, Missing: d.Missing, RoleNeeds: d.RoleNeeds}
	_, total := p.StillNeeded(b.roles())
	return total > d.Missing
}

func (b *Bot) postDraft(i *discordgo.Interaction, userID, name string, d draft) error {
	l := lang(i)
	now := time.Now()
	switch _, ok := b.draftDungeon(d); {
	case !ok:
		d.Problem = textFor("draft.need_dungeon", d.Abyss)
	case len(d.LookingFor) == 0:
		d.Problem = "draft.need_looking"
	case b.needsFaction(d):
		d.Problem = "draft.need_faction"
	case b.store.Blocked(userID, i.GuildID):
		b.dropDraft(userID, d.Abyss)
		return b.update(i, notice(colorClosed, l.T("blocked.post")))
	case !d.StartAt.IsZero() && !d.StartAt.After(now):
		// The panel may have stayed open past the start time.
		d.Problem = "draft.start_past"
	case !d.Abyss && b.needsTooMany(d):
		d.Problem = "draft.roles_too_many"
	}
	if d.Problem != "" {
		b.putDraft(userID, d)
		return b.update(i, b.draftPanel(d, l))
	}

	// A run planned for later stays up until well after it starts.
	expires := now.Add(b.game.PostTTL())
	if d.StartAt.After(now) {
		expires = d.StartAt.Add(b.game.PostTTL())
	}
	// A rally counts its players against its size instead, and only a
	// rally is held on one game server.
	missing, server, needs := d.Missing, d.Server, d.RoleNeeds
	if d.Abyss {
		missing, needs = 0, nil
	} else {
		server = ""
	}
	prof, _ := b.store.Profile(userID)
	p, err := b.store.CreatePost(lfg.Post{
		LeaderID:    userID,
		LeaderName:  name,
		LeaderChar:  prof.Char,
		LeaderClass: d.Class,
		LeaderRole:  d.Role,
		LeaderCP:    prof.CP,
		GuildID:     i.GuildID,
		GuildName:   b.guildName(i.GuildID),
		DungeonID:   d.DungeonID,
		ModeID:      d.ModeID,
		MinCP:       d.MinCP,
		LookingFor:  d.LookingFor,
		Missing:     missing,
		Rally:       d.Abyss,
		Size:        d.Size,
		Faction:     b.knownFaction(d.Faction),
		Server:      server,
		RoleNeeds:   lfg.CleanNeeds(needs),
		Groups:      b.game.DungeonOrUnknown(d.DungeonID).Groups,
		StartAt:     d.StartAt,
		Note:        d.Note,
		Status:      lfg.StatusOpen,
		CreatedAt:   now,
		ExpiresAt:   expires,
	}, b.game.MaxRunsPerLeader)
	if errors.Is(err, lfg.ErrTooManyPosts) {
		b.dropDraft(userID, d.Abyss)
		return b.update(i, b.tooManyRuns(b.store.ActivePostsByLeader(userID), l))
	}
	if err != nil {
		return b.update(i, notice(colorClosed, errorText(err, l)))
	}
	b.dropDraft(userID, d.Abyss)
	b.rememberSide(userID, p.Faction, p.Server)

	// Answer within Discord's 3 second limit, then fill in the result.
	guilds := b.store.Targets(i.GuildID)
	if err := b.update(i, notice(colorOpen, l.T("draft.sending", l.N(len(guilds), "n.server")))); err != nil {
		log.Printf("acknowledge post %s: %v", p.ID, err)
	}
	sent, failed := b.broadcast(p, guilds, true)

	if sent == 0 {
		b.store.UpdatePost(p.ID, func(p *lfg.Post) error { return p.Close(lfg.StatusClosed, time.Now()) })
		return b.editReply(i, notice(colorClosed, l.T("draft.not_delivered")))
	}
	msg := l.T(textFor("draft.live", p.Rally), l.N(sent, "n.server"))
	if failed > 0 {
		msg += l.T("draft.unreachable", l.N(failed, "n.server"))
	}
	err = b.editReply(i, container(colorOpen, text(msg), manageRow(p.ID, l)))
	b.sendAlerts(p.ID)
	return err
}

// maxCP is the highest Combat Power the forms take, well above what
// characters reach.
const maxCP = 9_999_999

// cpInputLength fits maxCP typed with separators and a plus.
const cpInputLength = 12

// parseCP accepts "180000", "180,000", "180 000", "187.5k" and the Czech
// "187,5k". Empty means no requirement.
func parseCP(s string) (int, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(" ", "", nbsp, "", "+", "", "cp", "").Replace(s)
	if s == "" {
		return 0, nil
	}
	if k, ok := strings.CutSuffix(s, "k"); ok {
		f, err := strconv.ParseFloat(strings.ReplaceAll(k, ",", "."), 64)
		if err != nil || f < 0 || f > maxCP/1000 {
			return 0, errors.New("invalid combat power")
		}
		return int(f*1000 + 0.5), nil
	}
	n, err := strconv.Atoi(strings.NewReplacer(",", "", ".", "").Replace(s))
	if err != nil || n < 0 || n > maxCP {
		return 0, errors.New("invalid combat power")
	}
	return n, nil
}

// nbsp is the thousands separator Czech numbers are written with.
var nbsp = string(rune(0xA0))

// tooManyRuns lists the leader's open posts with a Manage button for each,
// so they can close one before starting another.
func (b *Bot) tooManyRuns(open []lfg.Post, l i18n.Lang) discordgo.MessageComponent {
	var lines strings.Builder
	var buttons []discordgo.MessageComponent
	for n, p := range open {
		dungeon := b.game.DungeonOrUnknown(p.DungeonID)
		fmt.Fprintf(&lines, "\n%d. **%s** %s", n+1, dungeon.Name, difficultyLine(dungeon, p.ModeID, 0, l))
		if len(buttons) < 5 {
			buttons = append(buttons, discordgo.Button{CustomID: customID(actManage, p.ID),
				Label: truncate(fmt.Sprintf("%d. %s", n+1, dungeon.Name), 80), Style: discordgo.SuccessButton, Emoji: emoji("⚙️")})
		}
	}
	comps := []discordgo.MessageComponent{text(l.T("draft.too_many", l.N(len(open), "n.post"), lines.String()))}
	if len(buttons) > 0 {
		comps = append(comps, discordgo.ActionsRow{Components: buttons})
	}
	return container(colorFull, comps...)
}
