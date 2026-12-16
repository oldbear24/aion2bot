package bot

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/config"
	"aion2bot/internal/i18n"
	"aion2bot/internal/lfg"
)

// Discord's limits for Components V2 messages.
const (
	maxComponents = 40
	maxTextLength = 4000
)

// testBot has every slash command registered, as in production, where each
// mention, "</lfg-find:1234567890123456789>", is about 20 characters
// longer than the "`/lfg-find`" shown before the commands are registered.
func testBot(t *testing.T) *Bot {
	t.Helper()
	game, err := config.LoadGame("../../game.json")
	if err != nil {
		t.Fatal(err)
	}
	b := &Bot{game: game, commandIDs: map[string]string{}}
	for _, c := range commandList(game) {
		b.commandIDs[c.Name] = "1234567890123456789"
	}
	return b
}

// iconBot uses application emojis for roles and classes, as in production,
// where each is far longer than the emoji in game.json. They're written as
// emoji.Sync names them: "lfg_", the id and a hash of the image. Like
// production, it also has the interface icons, so panels that make room
// for them count them in.
func iconBot(t *testing.T) *Bot {
	b := testBot(t)
	icons := map[string]string{}
	for _, r := range b.game.Roles {
		icons[r.ID] = gameIcon(r.ID)
	}
	for _, c := range b.game.Classes {
		icons[c.ID] = gameIcon(c.ID)
	}
	for _, f := range b.game.Factions {
		icons[f.ID] = gameIcon(f.ID)
	}
	icons["leader"] = gameIcon("leader")
	b.game.UseIcons(icons)
	b.icons = testIcons
	return b
}

// gameIcon is how a message shows the icon of a role, class or faction.
func gameIcon(id string) string { return "<:lfg_" + id + "_a1b2c3:1234567890123456789>" }

// busyPost is the largest post the bot allows, with long names everywhere.
func busyPost(b *Bot) lfg.Post {
	long := strings.Repeat("W", 32)
	char := strings.Repeat("C", maxChar)
	dungeon := b.game.Dungeons[0]
	p := lfg.Post{
		ID: "abc123", LeaderID: "1", LeaderName: long, LeaderChar: char, GuildName: strings.Repeat("G", 100),
		DungeonID: dungeon.ID, ModeID: dungeon.Modes[len(dungeon.Modes)-1].ID, MinCP: maxCP,
		LookingFor: []string{"tank", "healer", "dps", "gladiator", "chanter"}, Missing: 2,
		Start: strings.Repeat("s", 60), Note: strings.Repeat("note *with* _markdown_\n", 13),
		Status: lfg.StatusOpen, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
	}
	for n := range lfg.MaxApplicants {
		pl := lfg.Player{UserID: fmt.Sprint(100 + n), Name: long, ClassID: "cleric", RoleID: "healer", CP: maxCP, GuildID: "g2", GuildName: p.GuildName, Char: char}
		if n < lfg.MaxApplicants-5 {
			p.Applicants = append(p.Applicants, pl)
		} else {
			p.Reserves = append(p.Reserves, pl)
		}
	}
	for n := range 9 {
		p.Accepted = append(p.Accepted, lfg.Player{UserID: fmt.Sprint(200 + n), Name: long, ClassID: "gladiator", RoleID: "tank", CP: maxCP, GuildID: "g2", GuildName: p.GuildName, Char: char})
	}
	return p
}

// measure counts every component (nested ones included, as Discord does)
// and the characters in all text displays.
func measure(t *testing.T, comps ...discordgo.MessageComponent) (count, textLen int) {
	t.Helper()
	// Measured with every icon in place, the longest a message gets.
	raw, err := json.Marshal(testIcons.apply(comps))
	if err != nil {
		t.Fatal(err)
	}
	var tree []any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, c := range v {
				walk(c)
			}
		case map[string]any:
			count++
			if v["type"] == float64(discordgo.TextDisplayComponent) {
				textLen += len([]rune(v["content"].(string)))
			}
			for _, key := range []string{"components", "component", "accessory"} {
				if child, ok := v[key]; ok && child != nil {
					walk(child)
				}
			}
		}
	}
	walk(tree)
	return count, textLen
}

func checkSelects(t *testing.T, comps ...discordgo.MessageComponent) {
	t.Helper()
	raw, _ := json.Marshal(comps)
	var tree any
	json.Unmarshal(raw, &tree)
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, c := range v {
				walk(c)
			}
		case map[string]any:
			if v["type"] == float64(discordgo.SelectMenuComponent) {
				opts, _ := v["options"].([]any)
				maxValues, _ := v["max_values"].(float64)
				if len(opts) == 0 || len(opts) > 25 || int(maxValues) > len(opts) {
					t.Errorf("select %v: %d options, max_values %v", v["custom_id"], len(opts), maxValues)
				}
				if id, _ := v["custom_id"].(string); len(id) > 100 {
					t.Errorf("custom_id too long: %s", id)
				}
			}
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(tree)
}

func TestPostCardFitsDiscordLimits(t *testing.T) {
	b := iconBot(t)
	p := busyPost(b)
	p.RoleNeeds = map[string]int{"tank": 9, "healer": 9, "dps": 9}
	for _, l := range i18n.Langs {
		for _, status := range []lfg.Status{lfg.StatusOpen, lfg.StatusFull, lfg.StatusClosed, lfg.StatusExpired} {
			p.Status = status
			count, textLen := measure(t, b.postCard(p, "g1", "999", l)...)
			if count > maxComponents || textLen > maxTextLength {
				t.Errorf("%s %s card: %d components, %d characters", l, status, count, textLen)
			}
		}
	}
}

func TestManagePanelFitsDiscordLimits(t *testing.T) {
	b := iconBot(t)
	for _, l := range i18n.Langs {
		p := busyPost(b)
		p.RoleNeeds = map[string]int{"tank": 9, "healer": 9, "dps": 9}
		panel := b.managePanel(p, l)
		count, textLen := measure(t, panel)
		if count > maxComponents || textLen > maxTextLength {
			t.Errorf("%s manage panel: %d components, %d characters", l, count, textLen)
		}
		checkSelects(t, panel)

		p.Applicants, p.Accepted = nil, nil
		checkSelects(t, b.managePanel(p, l))
	}
}

func TestDraftPanelFitsDiscordLimits(t *testing.T) {
	b := testBot(t)
	empty := draft{LookingFor: []string{config.AnyID}, Missing: 1}
	full := empty
	most := b.game.Dungeons[0]
	for _, d := range b.game.Dungeons {
		if len(d.Modes) > len(most.Modes) {
			most = d
		}
	}
	b.selectDungeon(&full, most.ID)
	full.StartInput, full.StartAt = "21.09.2026 10:15", time.Now().Add(time.Hour)
	full.Note = strings.Repeat("n", 300)
	full.Problem = "draft.need_looking"

	for _, l := range i18n.Langs {
		for name, d := range map[string]draft{"empty": empty, "full": full} {
			panel := b.draftPanel(d, l)
			count, textLen := measure(t, panel)
			if count > maxComponents || textLen > maxTextLength {
				t.Errorf("%s %s draft panel: %d components, %d characters", l, name, count, textLen)
			}
			checkSelects(t, panel)
		}
	}
}

func TestModalsFitDiscordLimits(t *testing.T) {
	b := testBot(t)
	d := draft{LookingFor: []string{config.AnyID}, Missing: 1}
	b.selectDungeon(&d, "krao-cave")
	abyss := draft{Abyss: true, LookingFor: []string{config.AnyID}}
	b.selectDungeon(&abyss, "artifact-siege")
	prof := lfg.Profile{ClassID: "gladiator", RoleID: "tank", CP: maxCP}
	// A rally of a faction and game server the profile doesn't have asks
	// the most when joining.
	r := rally(0, 1)
	r.Faction, r.Server = "elyos", strings.Repeat("S", maxChar)
	for _, lang := range i18n.Langs {
		for _, m := range []modal{b.detailsModal(d, lang), b.detailsModal(abyss, lang), b.editModal(r, time.UTC, lang),
			b.rolesModal("x", 10, map[string]int{"dps": 30}, lang), b.joinModal(busyPost(b), prof, false, true, lang),
			b.joinModal(busyPost(b), prof, false, false, lang), b.joinModal(busyPost(b), prof, true, false, lang), b.joinModal(r, prof, false, false, lang), b.profileForm(prof, lang)} {
			if len(m.Components) > 5 || len([]rune(m.Title)) > 45 || len(m.CustomID) > 100 {
				t.Fatalf("%s modal %q has %d components", lang, m.Title, len(m.Components))
			}
			for _, c := range m.Components {
				l := c.(discordgo.Label)
				if len([]rune(l.Label)) > 45 || len([]rune(l.Description)) > 100 {
					t.Errorf("%s label %q is too long", lang, l.Label)
				}
				if ti, ok := l.Component.(discordgo.TextInput); ok && len([]rune(ti.Placeholder)) > 100 {
					t.Errorf("%s placeholder %q is too long", lang, ti.Placeholder)
				}
			}
			checkSelects(t, m.Components...)
		}
	}
}

func TestOtherPanelsFitDiscordLimits(t *testing.T) {
	b := testBot(t)
	p := busyPost(b)
	var open []lfg.Post
	for range 9 {
		open = append(open, p)
	}
	for _, l := range i18n.Langs {
		for name, panel := range map[string]discordgo.MessageComponent{
			"confirm delete": b.confirmDelete(p, false, l),
			"mod delete":     b.confirmDelete(p, true, l),
			"hand over":      b.handOverPanel(p, p.Accepted[0].UserID, true, l),
			"mod hand over":  b.handOverPanel(p, p.Accepted[0].UserID, false, l),
			"too many runs":  b.tooManyRuns(open, l),
			"legend":         iconBot(t).legendPanel(l),
		} {
			if count, textLen := measure(t, panel); count > maxComponents || textLen > maxTextLength {
				t.Errorf("%s %s: %d components, %d characters", l, name, count, textLen)
			}
		}
	}
}

func TestJoinFormStartsFromProfile(t *testing.T) {
	b := testBot(t)
	p := busyPost(b)
	m := b.joinModal(p, lfg.Profile{ClassID: "gladiator", RoleID: "tank", CP: 3150}, false, false, i18n.English)
	sel := m.Components[0].(discordgo.Label).Component.(modalSelect)
	var picked []string
	for _, o := range sel.Options {
		if o.Default {
			picked = append(picked, o.Value)
		}
	}
	if !slices.Equal(picked, []string{"gladiator|tank"}) {
		t.Errorf("pre-selected %v", picked)
	}
	if cp := m.Components[1].(discordgo.Label).Component.(discordgo.TextInput).Value; cp != "3150" {
		t.Errorf("Combat Power prefilled as %q", cp)
	}

	// A saved combination the post doesn't ask for isn't forced on the player.
	p.LookingFor = []string{"healer"}
	sel = b.joinModal(p, lfg.Profile{ClassID: "gladiator", RoleID: "tank"}, false, false, i18n.English).Components[0].(discordgo.Label).Component.(modalSelect)
	for _, o := range sel.Options {
		if o.Default {
			t.Errorf("%s pre-selected on a healer-only post", o.Value)
		}
	}
}

func TestCardLinksUsersWhereTheyAreMembers(t *testing.T) {
	b := testBot(t)
	p := lfg.Post{
		ID: "abc123", LeaderID: "L", LeaderName: "Lea", GuildID: "g1", GuildName: "One",
		DungeonID: "krao-cave", LookingFor: []string{config.AnyID}, Missing: 2, Status: lfg.StatusOpen,
		Applicants: []lfg.Player{
			{UserID: "A", Name: "Ann", ClassID: "cleric", RoleID: "healer", GuildID: "g1", GuildName: "One"},
			{UserID: "B", Name: "Bob", ClassID: "ranger", RoleID: "dps", GuildID: "g2", GuildName: "Two"},
		},
	}
	render := func(guildID string) string {
		var sb strings.Builder
		var walk func(c discordgo.MessageComponent)
		walk = func(c discordgo.MessageComponent) {
			switch v := c.(type) {
			case discordgo.Container:
				for _, cc := range v.Components {
					walk(cc)
				}
			case discordgo.Section:
				for _, cc := range v.Components {
					walk(cc)
				}
			case discordgo.TextDisplay:
				sb.WriteString(v.Content + "\n")
			}
		}
		for _, c := range b.postCard(p, guildID, "", i18n.English) {
			walk(c)
		}
		return sb.String()
	}
	home, away := render("g1"), render("g2")
	for _, want := range []string{`<@L>`, `<@A>`, `**Bob**`, `*Two*`} {
		if !strings.Contains(home, want) {
			t.Errorf("server one's copy lacks %s", want)
		}
	}
	for _, want := range []string{`**Lea**`, `**Ann**`, `<@B>`, `*One*`} {
		if !strings.Contains(away, want) {
			t.Errorf("server two's copy lacks %s", want)
		}
	}
	if strings.Contains(away, `<@L>`) || strings.Contains(home, `<@B>`) {
		t.Error("users are mentioned on a server they aren't from")
	}

	// Once the bot knows the leader is also on server two and Bob isn't on
	// server one, the leader is linked there too, the same as a player.
	now := time.Now()
	b.members.set("g2", "L", true, now)
	b.members.set("g1", "B", false, now)
	home, away = render("g1"), render("g2")
	if !strings.Contains(away, `<@L>`) || strings.Contains(away, `**Lea**`) {
		t.Errorf("leader who is a member of server two should be mentioned there:\n%s", away)
	}
	if !strings.Contains(home, `**Bob**`) || strings.Contains(home, `<@B>`) {
		t.Errorf("Bob isn't on server one:\n%s", home)
	}
}

func TestMemberCacheExpires(t *testing.T) {
	var c memberCache
	now := time.Now()
	if _, known := c.get("g", "u", now); known {
		t.Fatal("empty cache knows a member")
	}
	c.set("g", "u", true, now)
	if member, known := c.get("g", "u", now.Add(memberTTL/2)); !member || !known {
		t.Fatal("fresh entry lost")
	}
	if _, known := c.get("g", "u", now.Add(memberTTL+time.Minute)); known {
		t.Fatal("stale entry still trusted")
	}
	c.dropStale(now.Add(memberTTL + time.Minute))
	if len(c.entries) != 0 {
		t.Fatalf("stale entries kept: %v", c.entries)
	}
}

func TestSetupReport(t *testing.T) {
	all := int64(discordgo.PermissionViewChannel | discordgo.PermissionSendMessages |
		discordgo.PermissionCreatePublicThreads | discordgo.PermissionSendMessagesInThreads | discordgo.PermissionManageWebhooks |
		discordgo.PermissionAddReactions | discordgo.PermissionReadMessageHistory | discordgo.PermissionUseExternalEmojis)
	if report, ready := setupReport(all, "c", nil, i18n.English); !ready || strings.ContainsAny(report, "❌⚠") {
		t.Errorf("all permissions: ready %v\n%s", ready, report)
	}
	// Both thread permissions are needed to ping in a thread.
	if report, ready := setupReport(all&^discordgo.PermissionSendMessagesInThreads, "c", nil, i18n.English); !ready ||
		!strings.Contains(report, "⚠️ **Create Public Threads + Send Messages in Threads**") {
		t.Errorf("missing thread permission should warn but still work: ready %v\n%s", ready, report)
	}
	if report, ready := setupReport(all&^discordgo.PermissionSendMessages, "c", nil, i18n.English); ready || !strings.Contains(report, "❌ **Send Messages**") {
		t.Errorf("missing send must block setup: ready %v\n%s", ready, report)
	}

	quiet := &discordgo.Role{ID: "r"}
	if report, _ := setupReport(all, "c", quiet, i18n.English); !strings.Contains(report, "isn't mentionable") {
		t.Errorf("unmentionable role without Mention Everyone:\n%s", report)
	}
	if report, _ := setupReport(all|discordgo.PermissionMentionEveryone, "c", quiet, i18n.English); !strings.Contains(report, "✅ New posts will notify") {
		t.Errorf("Mention Everyone lets the bot ping any role:\n%s", report)
	}
}

func TestThreadName(t *testing.T) {
	b := storeBot(t)
	if err := b.store.SetGuild(lfg.GuildConfig{GuildID: "cz", ChannelID: "c1", Lang: "cs"}); err != nil {
		t.Fatal(err)
	}
	p := lfg.Post{DungeonID: "krao-cave", ModeID: "conquest", LeaderID: "L", LeaderName: "Leader", GuildID: "cz"}
	if got := b.threadName(p); got != "Krao Cave · Conquest · Leader" {
		t.Errorf("thread name without a start %q", got)
	}

	// The start comes first, in the leader's time zone: a guess from their
	// server's language until they pick one in /profile.
	p.StartAt = time.Date(2026, 12, 17, 19, 0, 0, 0, time.UTC)
	if got := b.threadName(p); got != "17.12. 20:00 CET · Krao Cave · Conquest · Leader" {
		t.Errorf("thread name on a Czech server %q", got)
	}
	p.StartAt = time.Date(2026, 7, 2, 22, 30, 0, 0, time.UTC)
	if got := b.threadName(p); got != "03.07. 00:30 CEST · Krao Cave · Conquest · Leader" {
		t.Errorf("thread name in summer time %q", got)
	}
	p.GuildID = "elsewhere"
	if got := b.threadName(p); got != "02.07. 22:30 UTC · Krao Cave · Conquest · Leader" {
		t.Errorf("thread name on an English server %q", got)
	}
	if err := b.store.SetProfile(lfg.Profile{UserID: "L", TimeZone: "Asia/Seoul"}); err != nil {
		t.Fatal(err)
	}
	if got := b.threadName(p); got != "03.07. 07:30 KST · Krao Cave · Conquest · Leader" {
		t.Errorf("thread name in the leader's own zone %q", got)
	}

	p.LeaderName = strings.Repeat("Ž", 120)
	if got := b.threadName(p); utf8.RuneCountInString(got) > 100 {
		t.Errorf("thread name over Discord's 100 characters: %d", utf8.RuneCountInString(got))
	}
}

func TestDraftFollowsDungeonModes(t *testing.T) {
	b := testBot(t)
	d := draft{LookingFor: []string{config.AnyID}, Missing: 9}

	// The minimum Combat Power is optional, so picking a mode leaves it alone.
	b.selectDungeon(&d, "abyssal-forge-ludra")
	if d.ModeID != "conquest" || d.MinCP != 0 || d.Missing != 9 || b.gameMinCP(d) != 0 {
		t.Fatalf("ludra: mode %q cp %d missing %d", d.ModeID, d.MinCP, d.Missing)
	}

	// A 5-player dungeon caps the missing count at 4.
	b.selectDungeon(&d, "krao-cave")
	if d.ModeID != "exploration" || d.Missing != 4 {
		t.Fatalf("krao: mode %q missing %d", d.ModeID, d.Missing)
	}
	d.MinCP = 130000
	b.selectMode(&d, "conquest-hard")
	if d.MinCP != 130000 || b.gameMinCP(d) != 120000 {
		t.Fatalf("krao hard: leader's cp %d, game's %d", d.MinCP, b.gameMinCP(d))
	}

	b.selectDungeon(&d, "dredgion-depot")
	if d.ModeID != "easy" || d.Missing != 3 {
		t.Fatalf("dredgion: mode %q missing %d", d.ModeID, d.Missing)
	}
	b.selectMode(&d, "hard")
	if b.draftMaxMissing(d) != 3 {
		t.Fatalf("dredgion hard: max missing %d", b.draftMaxMissing(d))
	}
	b.selectMode(&d, "no-such-mode")
	if d.ModeID != "hard" {
		t.Fatalf("unknown mode accepted: %q", d.ModeID)
	}
}

func TestParseCP(t *testing.T) {
	for in, want := range map[string]int{
		"180000": 180000, "180,000": 180000, "187 432": 187432, "187.5k": 187500, "180K": 180000, "CP 180,000+": 180000,
		"180.000": 180000, "1,250,000": 1250000, "1250k": 1250000, "9,999,999": maxCP, "": 0,
	} {
		if got, err := parseCP(in); err != nil || got != want {
			t.Errorf("parseCP(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"abc", "-5", "-5k", "10000000", "10000k", "GS 2800"} {
		if _, err := parseCP(in); err == nil {
			t.Errorf("parseCP(%q) should fail", in)
		}
	}
	// Czech players write decimals with a comma and thousands with a space.
	for in, want := range map[string]int{"187,5k": 187500, "180" + nbsp + "000": 180000} {
		if got, err := parseCP(in); err != nil || got != want {
			t.Errorf("parseCP(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

// A join form submission as Discord sends it, with inputs wrapped in labels.
const joinSubmit = `{
	"id": "1", "type": 5, "token": "t", "guild_id": "42",
	"member": {"user": {"id": "7", "username": "player", "global_name": "Player"}},
	"data": {"custom_id": "lfg:joinform:abc123", "components": [
		{"type": 18, "id": 1, "component": {"type": 3, "id": 2, "custom_id": "choice", "values": ["gladiator|tank"]}},
		{"type": 18, "id": 3, "component": {"type": 4, "id": 4, "custom_id": "cp", "value": "3,150"}}
	]}
}`

func TestModalValues(t *testing.T) {
	var i discordgo.Interaction
	if err := json.Unmarshal([]byte(joinSubmit), &i); err != nil {
		t.Fatal(err)
	}
	data := i.ModalSubmitData()
	if action, postID, ok := parseCustomID(data.CustomID); !ok || action != actJoinForm || postID != "abc123" {
		t.Fatalf("custom id: %q %q %v", action, postID, ok)
	}
	v := modalValues(data.Components)
	if first(v["choice"]) != "gladiator|tank" || first(v["cp"]) != "3,150" {
		t.Fatalf("unexpected values: %v", v)
	}
	if id, name := interactionUser(&i); id != "7" || name != "Player" {
		t.Fatalf("user: %s %s", id, name)
	}
}

func TestNormalizeLookingFor(t *testing.T) {
	b := testBot(t)
	for _, c := range []struct {
		name           string
		picked, before []string
		want           []string
	}{
		// Roles come first, then classes, both in config order; unknown IDs drop.
		{"order", []string{"cleric", "dps", "nope", "tank"}, nil, []string{"tank", "dps", "cleric"}},
		{"ticking Any class clears the rest", []string{"cleric", "tank", "any"}, []string{"cleric", "tank"}, []string{"any"}},
		{"Any class on its own", []string{"any"}, nil, []string{"any"}},
		{"a pick after Any class replaces it", []string{"any", "healer"}, []string{"any"}, []string{"healer"}},
		{"several picks after Any class", []string{"any", "tank", "ranger"}, []string{"any"}, []string{"tank", "ranger"}},
		{"nothing picked", nil, []string{"tank"}, nil},
	} {
		if got := b.normalizeLookingFor(c.picked, c.before); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDraftStartsWithNothingPicked(t *testing.T) {
	b := testBot(t)
	d := draft{Missing: 1}
	b.selectDungeon(&d, "krao-cave")
	panel := b.draftPanel(d, i18n.English)
	found := false
	for _, c := range panel.(discordgo.Container).Components {
		row, ok := c.(discordgo.ActionsRow)
		if !ok {
			continue
		}
		if sel, ok := row.Components[0].(discordgo.SelectMenu); ok && sel.CustomID == draftID(fieldLookingFor, false) {
			found = true
			for _, o := range sel.Options {
				if o.Default {
					t.Errorf("%s is pre-selected", o.Value)
				}
			}
		}
	}
	if !found {
		t.Fatal("no Looking for menu on the panel")
	}
	if !postDisabled(panel) {
		t.Error("Post must stay disabled until the leader says who they need")
	}
	d.LookingFor, d.Faction = []string{"tank"}, "elyos"
	if postDisabled(b.draftPanel(d, i18n.English)) {
		t.Error("Post should be enabled with a dungeon, a role and a faction chosen")
	}
}

// postDisabled finds the Post button on the /lfg panel.
func postDisabled(panel discordgo.MessageComponent) bool {
	for _, c := range panel.(discordgo.Container).Components {
		if row, ok := c.(discordgo.ActionsRow); ok {
			for _, rc := range row.Components {
				if btn, ok := rc.(discordgo.Button); ok && (btn.CustomID == draftID(fieldPost, false) || btn.CustomID == draftID(fieldPost, true)) {
					return btn.Disabled
				}
			}
		}
	}
	return false
}

func TestJoinChoicesFollowRoles(t *testing.T) {
	b := testBot(t)
	labels := func(lookingFor ...string) []string {
		var out []string
		for _, c := range b.game.Choices(lookingFor) {
			out = append(out, c.Class.ID+"|"+c.Role.ID)
		}
		return out
	}
	if got := labels("brawler"); !slices.Equal(got, []string{"brawler|dps"}) {
		t.Errorf("brawler: %v", got)
	}
	if got := labels("tank"); !slices.Equal(got, []string{"gladiator|tank", "templar|tank"}) {
		t.Errorf("tank: %v", got)
	}
	// A wanted class brings all its roles; a wanted role brings all its classes.
	if got := labels("healer", "gladiator"); !slices.Equal(got, []string{"gladiator|tank", "gladiator|dps", "cleric|healer", "chanter|healer"}) {
		t.Errorf("healer + gladiator: %v", got)
	}
	if got := len(labels(config.AnyID)); got != 13 {
		t.Errorf("any: %d choices, want every class/role pair (13)", got)
	}

	for _, c := range []struct {
		lookingFor  []string
		class, role string
		fits        bool
	}{
		{[]string{"tank"}, "gladiator", "tank", true},
		{[]string{"tank"}, "gladiator", "dps", false},
		{[]string{"healer"}, "templar", "healer", false}, // templars can't heal
		{[]string{config.AnyID}, "templar", "dps", true},
		{[]string{"dps"}, "templar", "dps", true},
		{[]string{config.AnyID}, "cleric", "dps", true},
		{[]string{"healer"}, "cleric", "dps", false},
		{[]string{"cleric"}, "cleric", "healer", true},
		{[]string{"cleric"}, "cleric", "", false},
	} {
		if got := b.game.Fits(c.lookingFor, c.class, c.role); got != c.fits {
			t.Errorf("Fits(%v, %s, %s) = %v", c.lookingFor, c.class, c.role, got)
		}
	}
}

func TestChanterHealsWithoutCleric(t *testing.T) {
	b := testBot(t)
	chanter := lfg.Player{UserID: "c", ClassID: "chanter", RoleID: "healer"}
	chanter2 := lfg.Player{UserID: "c2", ClassID: "chanter", RoleID: "healer"}
	cleric := lfg.Player{UserID: "h", ClassID: "cleric", RoleID: "healer"}
	p := lfg.Post{Accepted: []lfg.Player{chanter, chanter2}, Applicants: []lfg.Player{cleric}}

	// A Cleric who only applied doesn't count, nor does another Chanter.
	if got := b.shownRole(p, chanter); got != "healer" {
		t.Errorf("chanter without a cleric in the party shows as %q", got)
	}

	p.Accepted, p.Applicants = []lfg.Player{chanter, cleric}, []lfg.Player{chanter2}
	for _, pl := range []lfg.Player{chanter, chanter2} {
		if got := b.shownRole(p, pl); got != "dps" {
			t.Errorf("chanter %s next to a cleric shows as %q", pl.UserID, got)
		}
	}
	if got := b.shownRole(p, cleric); got != "healer" {
		t.Errorf("cleric shows as %q", got)
	}
	// A Cleric playing DPS leaves the healing to the Chanter.
	dpsCleric := p
	dpsCleric.Accepted = []lfg.Player{chanter, {UserID: "h", ClassID: "cleric", RoleID: "dps"}}
	if got := b.shownRole(dpsCleric, chanter); got != "healer" {
		t.Errorf("chanter next to a DPS cleric shows as %q", got)
	}
	if got, want := b.bringing(p, chanter), b.choiceText("chanter", "dps"); got != want {
		t.Errorf("bringing %q, want %q", got, want)
	}
	roster := b.rosterText(p, "", true, i18n.English)
	if strings.Count(roster, b.roleBullet("healer")+" **") != 1 || strings.Count(roster, b.roleBullet("dps")+" **") != 2 {
		t.Errorf("roster marks the chanters as DPS and the cleric as healer:\n%s", roster)
	}
}

func TestLeaderIsInTheParty(t *testing.T) {
	b := testBot(t)
	chanter := lfg.Player{UserID: "c", Name: "Cha", ClassID: "chanter", RoleID: "healer"}
	p := lfg.Post{LeaderID: "L", LeaderName: "Lea", Status: lfg.StatusOpen, Missing: 3, Accepted: []lfg.Player{chanter}}

	// A leader who didn't pick a class still leads the party, without one.
	roster := b.rosterText(p, "", true, i18n.English)
	if !strings.HasPrefix(roster, "**✅ In the party (2)**\n👑 **Lea** <@L>\n") {
		t.Errorf("the leader must come first in the party:\n%s", roster)
	}
	if strings.Contains(roster, "❔") {
		t.Errorf("a leader without a class shows an unknown one:\n%s", roster)
	}
	if empty := i18n.English.T("roster.empty_open"); strings.Contains(roster, empty) {
		t.Errorf("a party with a player in it says %q:\n%s", empty, roster)
	}
	p.Accepted = nil
	if empty := i18n.English.T("roster.empty_open"); !strings.HasSuffix(b.rosterText(p, "", true, i18n.English), empty) {
		t.Errorf("a party of just the leader should say %q", empty)
	}
	p.Accepted = []lfg.Player{chanter}

	// A Cleric leading the party heals, so the Chanter shows as DPS.
	p.LeaderClass, p.LeaderRole, p.LeaderCP = "cleric", "healer", 3100
	if got := b.shownRole(p, chanter); got != "dps" {
		t.Errorf("chanter next to a cleric leader shows as %q", got)
	}
	roster = b.rosterText(p, "", true, i18n.English)
	want := b.roleBullet("healer") + " 👑 **Lea** <@L> — " + b.game.ClassOrUnknown("cleric").Emoji + " Cleric · CP 3,100"
	if !strings.Contains(roster, want) {
		t.Errorf("roster misses %q:\n%s", want, roster)
	}

	// With the bundled icons, the leader wears the custom crown.
	b = iconBot(t)
	roster = b.rosterText(p, "", true, i18n.English)
	if want := " " + gameIcon("leader") + " **Lea**"; !strings.Contains(roster, want) || strings.Contains(roster, "👑") {
		t.Errorf("roster misses %q:\n%s", want, roster)
	}
}

func TestPartyIsSortedByRole(t *testing.T) {
	b := testBot(t)
	pl := func(id, class, role string) lfg.Player {
		return lfg.Player{UserID: id, Name: "N" + id, ClassID: class, RoleID: role}
	}
	p := lfg.Post{LeaderID: "lead", LeaderName: "Nlead", LeaderClass: "sorcerer", LeaderRole: "dps", Status: lfg.StatusOpen, Missing: 1,
		Accepted: []lfg.Player{pl("heal", "cleric", "healer"), pl("chant", "chanter", "healer"), pl("dps", "ranger", "dps"),
			pl("tank1", "templar", "tank"), pl("tank2", "gladiator", "tank")}}
	ids := func() []string {
		var out []string
		for _, m := range b.partyByRole(p) {
			out = append(out, m.UserID)
		}
		return out
	}
	// Tanks, then DPS, then healers. The Chanter heals next to a Cleric, so
	// it shows and sorts as DPS; the leader leads their role, and the others
	// keep the order they were accepted in.
	want := []string{"tank1", "tank2", "lead", "chant", "dps", "heal"}
	if got := ids(); !slices.Equal(got, want) {
		t.Errorf("party %v, want %v", got, want)
	}
	roster := b.rosterText(p, "", true, i18n.English)
	last := -1
	for _, id := range want {
		at := strings.Index(roster, "<@"+id+">")
		if at < last {
			t.Errorf("roster lists %s out of order:\n%s", id, roster)
		}
		last = at
	}
	if p.Accepted[0].UserID != "heal" {
		t.Error("sorting the party changed the accepted players")
	}

	// A leader without a role leads the party.
	p.LeaderClass, p.LeaderRole = "", ""
	if got := ids(); got[0] != "lead" || !slices.Equal(got[1:], []string{"tank1", "tank2", "chant", "dps", "heal"}) {
		t.Errorf("party with a roleless leader %v", got)
	}
}

func TestLegendExplainsEveryIcon(t *testing.T) {
	b := iconBot(t)
	texts := func(l i18n.Lang) string {
		var sb strings.Builder
		for _, c := range b.legendPanel(l).(discordgo.Container).Components {
			if td, ok := c.(discordgo.TextDisplay); ok {
				sb.WriteString(td.Content + "\n")
			}
		}
		return sb.String()
	}
	for _, l := range i18n.Langs {
		legend := texts(l)
		for _, want := range []string{b.game.LeaderEmoji, anyEmoji} {
			if !strings.Contains(legend, want) {
				t.Errorf("%s legend lacks %s", l, want)
			}
		}
		for _, r := range b.game.Roles {
			if !strings.Contains(legend, r.Emoji+" "+r.Name) {
				t.Errorf("%s legend lacks the %s role", l, r.Name)
			}
		}
		for _, c := range b.game.Classes {
			if !strings.Contains(legend, c.Emoji+` **`+c.Name+`**`) {
				t.Errorf("%s legend lacks the %s class", l, c.Name)
			}
		}
	}
	// The Chanter only heals while no one else does.
	if want := "Chanter joining as " + b.roleBullet("healer") + " Healer shows as " + b.roleBullet("dps") + " DPS"; !strings.Contains(texts(i18n.English), want) {
		t.Errorf("legend lacks %q", want)
	}
}

func TestCustomIDRoundTrip(t *testing.T) {
	action, postID, ok := parseCustomID(customID(actAccept, "abc123"))
	if !ok || action != actAccept || postID != "abc123" {
		t.Fatalf("got %q %q %v", action, postID, ok)
	}
	if _, _, ok := parseCustomID("other:thing"); ok {
		t.Fatal("foreign custom ID accepted")
	}
}

func TestDungeonPartySizeLimitsMissing(t *testing.T) {
	b := testBot(t)
	for _, c := range []struct {
		dungeon, mode string
		want          int
	}{
		{"draupnir", "conquest-hard", 4},
		{"dredgion-depot", "hard", 3},
		{"abyssal-forge-ludra", "conquest", 9},
		{"abyssal-forge-ludra", "easy", 9},
		{"cradle-of-nihility", "conquest", 4},
		{"dying-dramatas-nest", "conquest-hard", 4},
		{"submerged-life-temple", "stage-3", 4},
		{"fire-temple", "conquest-hard", 4},
		{"ferocious-horn-den", "conquest-hard", 4},
	} {
		d, ok := b.game.Dungeon(c.dungeon)
		if !ok {
			t.Fatalf("dungeon %s missing from game.json", c.dungeon)
		}
		if _, ok := d.Mode(c.mode); !ok {
			t.Fatalf("%s has no mode %s", c.dungeon, c.mode)
		}
		if got := d.MaxMissing(c.mode, b.game.MaxMissing); got != c.want {
			t.Errorf("%s %s: max missing %d, want %d", c.dungeon, c.mode, got, c.want)
		}
	}
}

// helpSent has a member with the given permissions use /help, or
// /help-public, with Discord in language l, and returns the messages the
// bot sent, as Discord got them: the answer, then any follow-ups. Every
// command has an ID and every icon is in place, as in production.
func helpSent(t *testing.T, public bool, l i18n.Lang, perms int64) []discordgo.Message {
	t.Helper()
	f := &fakeDiscord{}
	b := goneBot(t, f)
	b.game, b.icons = iconBot(t).game, testIcons
	name := "help"
	if public {
		name = "help-public"
	}
	raw := fmt.Sprintf(`{"id":"9","application_id":"8","type":2,"token":"tok","guild_id":"g1","channel_id":"c1","locale":%q,
		"member":{"user":{"id":"someone","username":"someone"},"permissions":"%d"},
		"data":{"id":"1","name":%q,"type":1}}`, l, perms, name)
	var ic discordgo.InteractionCreate
	if err := json.Unmarshal([]byte(raw), &ic); err != nil {
		t.Fatal(err)
	}
	if err := b.cmdHelp(ic.Interaction, public); err != nil {
		t.Fatal(err)
	}
	var sent []discordgo.Message
	for n, call := range f.calls {
		var m discordgo.Message
		var err error
		switch call {
		case callback:
			err = json.Unmarshal([]byte(f.bodies[n]), &struct{ Data *discordgo.Message }{&m})
		case "POST /webhooks/8/tok":
			err = json.Unmarshal([]byte(f.bodies[n]), &m)
		default:
			t.Fatalf("/help made %s", call)
		}
		if err != nil {
			t.Fatalf("%s: %v", call, err)
		}
		sent = append(sent, m)
	}
	return sent
}

// /help and /help-public are measured as Discord gets them, with every
// command mention and icon in place: an admin's /help is the guide, then
// the admin section, each a message within the limits in every language.
func TestHelpFitsDiscordLimits(t *testing.T) {
	for _, l := range i18n.Langs {
		for _, public := range []bool{false, true} {
			sent := helpSent(t, public, l, discordgo.PermissionManageGuild)
			if len(sent) == 0 {
				t.Fatalf("%s: no help sent", l)
			}
			for n, m := range sent {
				if count, textLen := measure(t, m.Components...); count > maxComponents || textLen > maxTextLength {
					t.Errorf("%s help (public %v), message %d: %d components, %d characters", l, public, n+1, count, textLen)
				}
				raw := jsonOf(t, m.Components)
				if !strings.Contains(raw, "</lfg") {
					t.Errorf("%s help (public %v), message %d, sent without command mentions:\n%s", l, public, n+1, raw)
				}
				for e := range testIcons.byKey {
					if strings.Contains(raw, e) {
						t.Errorf("%s help (public %v), message %d, sent with %s instead of its icon", l, public, n+1, e)
					}
				}
			}
		}
	}

	b := testBot(t)
	b.commandIDs = map[string]string{"lfg": "111", "lfg-network": "222"}
	if b.cmd("lfg") != "</lfg:111>" || b.cmd("lfg-network join") != "</lfg-network join:222>" || b.cmd("profile") != "`/profile`" {
		t.Errorf("command mentions: %s %s %s", b.cmd("lfg"), b.cmd("lfg-network join"), b.cmd("profile"))
	}
}

// Only server admins asking privately get the admin section, in a second
// private message; /help-public posts the guide alone, for everyone.
func TestOnlyAdminsSeeAdminCommands(t *testing.T) {
	for _, l := range i18n.Langs {
		for _, c := range []struct {
			name   string
			public bool
			perms  int64
			admin  bool
		}{
			{"player", false, discordgo.PermissionSendMessages, false},
			{"admin", false, discordgo.PermissionManageGuild, true},
			{"admin posting it", true, discordgo.PermissionManageGuild, false},
		} {
			sent := helpSent(t, c.public, l, c.perms)
			want := 1
			if c.admin {
				want = 2
			}
			if len(sent) != want {
				t.Errorf("%s %s: %d messages, want %d", l, c.name, len(sent), want)
				continue
			}
			for n, m := range sent {
				if private := m.Flags&discordgo.MessageFlagsEphemeral != 0; private == c.public {
					t.Errorf("%s %s: message %d private: %v", l, c.name, n+1, private)
				}
			}
			guide := jsonOf(t, sent[0].Components)
			for _, cmd := range []string{"/lfg-setup", "/lfg-check", "/lfg-network", "/lfg-disable", "/help-public"} {
				if strings.Contains(guide, cmd) {
					t.Errorf("%s %s: the guide shows %s", l, c.name, cmd)
				}
				if c.admin && !strings.Contains(jsonOf(t, sent[1].Components), cmd) {
					t.Errorf("%s %s: the admin section lacks %s", l, c.name, cmd)
				}
			}
		}
	}

	member := func(perms int64) *discordgo.Interaction {
		return &discordgo.Interaction{Member: &discordgo.Member{Permissions: perms}}
	}
	for _, c := range []struct {
		name string
		i    *discordgo.Interaction
		want bool
	}{
		{"DM", &discordgo.Interaction{User: &discordgo.User{ID: "u"}}, false},
		{"player", member(discordgo.PermissionSendMessages), false},
		{"moderator", member(discordgo.PermissionManageMessages), false},
		{"manage server", member(discordgo.PermissionManageGuild), true},
		{"administrator", member(discordgo.PermissionAdministrator), true},
	} {
		if got := managesServer(c.i); got != c.want {
			t.Errorf("%s: managesServer %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCardSpeaksTheServersLanguage(t *testing.T) {
	b := testBot(t)
	p := lfg.Post{ID: "abc123", LeaderID: "L", LeaderName: "Lea", GuildID: "g1", DungeonID: "krao-cave",
		ModeID: "conquest-hard", MinCP: 2600, LookingFor: []string{"tank", config.AnyID}, Missing: 3, Status: lfg.StatusOpen}
	texts := func(l i18n.Lang) string {
		raw, _ := json.Marshal(b.postCard(p, "g1", "", l))
		return string(raw)
	}
	cs, en := texts(i18n.Czech), texts(i18n.English)
	for _, want := range []string{"Hledáme ještě 3", "Libovolné povolání", "Přidat se", "CP 2", "V partě (1)"} {
		if !strings.Contains(cs, want) {
			t.Errorf("Czech card lacks %q", want)
		}
	}
	for _, want := range []string{"Looking for 3 more", "Any class", "Join", "CP 2,600+", "In the party (1)"} {
		if !strings.Contains(en, want) {
			t.Errorf("English card lacks %q", want)
		}
	}
	if report, _ := setupReport(0, "c", nil, i18n.Czech); !strings.Contains(report, "Odesílat zprávy") {
		t.Errorf("Czech permission report:\n%s", report)
	}
}

func TestParseStart(t *testing.T) {
	prague, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		t.Fatal(err)
	}
	// Thursday 30 October 2026, 22:00 in Prague.
	now := time.Date(2026, 10, 30, 22, 0, 0, 0, prague)
	at := func(y int, mo time.Month, d, h, mi int) time.Time { return time.Date(y, mo, d, h, mi, 0, 0, prague) }

	for in, want := range map[string]time.Time{
		"21.09.2027 10:15":   at(2027, 9, 21, 10, 15),
		"21. 9. 2027 10:15":  at(2027, 9, 21, 10, 15),
		"21.9.27 10:15":      at(2027, 9, 21, 10, 15),
		"2027-09-21 10:15":   at(2027, 9, 21, 10, 15),
		"1.11. 20:30":        at(2026, 11, 1, 20, 30),
		"1.11 20:30":         at(2026, 11, 1, 20, 30),
		"23:30":              at(2026, 10, 30, 23, 30), // still today
		"10:15":              at(2026, 10, 31, 10, 15), // already passed today, so tomorrow
		"9.30":               at(2026, 10, 31, 9, 30),
		"  31.12.2026 0:00 ": at(2026, 12, 31, 0, 0),
	} {
		got, err := parseStart(in, prague, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseStart(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if got, err := parseStart("", prague, now); err != nil || !got.IsZero() {
		t.Errorf("empty start: %v %v", got, err)
	}
	for _, in := range []string{"tomorrow", "31.02.2027 10:00", "21.09.2027 25:00", "21.09.2027 10:61", "21.13. 10:00", "21.09.2027"} {
		if _, err := parseStart(in, prague, now); err == nil {
			t.Errorf("parseStart(%q) should fail", in)
		}
	}

	// The same typed time means a different moment in another zone.
	ny, _ := time.LoadLocation("America/New_York")
	inPrague, _ := parseStart("21.09.2027 10:15", prague, now)
	inNY, _ := parseStart("21.09.2027 10:15", ny, now)
	if inNY.Sub(inPrague) != 6*time.Hour {
		t.Errorf("New York is 6 hours behind Prague, got %v", inNY.Sub(inPrague))
	}
}

func TestTimeZones(t *testing.T) {
	prague, _ := time.LoadLocation("Europe/Prague")
	winter, summer := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if zoneLabel(prague, winter) != "CET (UTC+1)" || zoneLabel(prague, summer) != "CEST (UTC+2)" || zoneLabel(time.UTC, winter) != "UTC" {
		t.Errorf("labels: %q %q %q", zoneLabel(prague, winter), zoneLabel(prague, summer), zoneLabel(time.UTC, winter))
	}
	for locale, want := range map[string]string{"cs": "Europe/Prague", "en-GB": "Europe/London", "en-US": "America/New_York", "pt-BR": "America/Sao_Paulo", "xx": "UTC"} {
		if got := guessZone(locale); got != want {
			t.Errorf("guessZone(%q) = %q, want %q", locale, got, want)
		}
	}
	for _, name := range timeZones {
		if _, err := time.LoadLocation(name); err != nil {
			t.Errorf("time zone %s can't be loaded: %v", name, err)
		}
	}
	for _, l := range i18n.Langs {
		if opts := zoneOptions("Europe/Prague", l, winter); len(opts) != len(timeZones) || len(opts) > 25 {
			t.Errorf("%s: %d time zone options", l, len(opts))
		}
	}
}

func TestCardShowsStartAsTimestamp(t *testing.T) {
	b := testBot(t)
	start := time.Date(2026, 11, 1, 19, 30, 0, 0, time.UTC)
	p := lfg.Post{ID: "abc123", LeaderID: "L", DungeonID: "krao-cave", LookingFor: []string{"tank"}, Missing: 1,
		Status: lfg.StatusOpen, StartAt: start}
	raw, _ := json.Marshal(b.postCard(p, "g1", "", i18n.Czech))
	if !strings.Contains(string(raw), fmt.Sprintf("t:%d:f", start.Unix())) || !strings.Contains(string(raw), fmt.Sprintf("t:%d:R", start.Unix())) {
		t.Errorf("start isn't a Discord timestamp: %s", raw)
	}
	p.StartAt, p.Start = time.Time{}, "after reset"
	if raw, _ := json.Marshal(b.postCard(p, "g1", "", i18n.English)); !strings.Contains(string(raw), "after reset") {
		t.Error("posts from before the date field lose their start text")
	}
}

// A start has to be still to come, and not so far away that the post, which
// stays up until after it, would never end.
func TestStartProblem(t *testing.T) {
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Time{}, ""},
		{now.Add(time.Minute), ""},
		{now.Add(maxStartAhead), ""},
		{now, "draft.start_past"},
		{now.Add(-time.Hour), "draft.start_past"},
		{now.Add(maxStartAhead + time.Minute), "draft.start_far"},
		{time.Date(2062, 9, 21, 10, 15, 0, 0, time.UTC), "draft.start_far"},
	} {
		if got := startProblem(c.at, now); got != c.want {
			t.Errorf("startProblem(%v) = %q, want %q", c.at, got, c.want)
		}
	}
	for _, l := range i18n.Langs {
		if text := l.T("draft.start_far"); text == "" || text == "draft.start_far" {
			t.Errorf("%s has no text for a start too far away", l)
		}
	}
}
