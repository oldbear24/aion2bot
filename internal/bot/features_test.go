package bot

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/config"
	"aion2bot/internal/i18n"
	"aion2bot/internal/lfg"
)

// storeBot is a test bot with a database, for features that read profiles.
func storeBot(t *testing.T) *Bot {
	t.Helper()
	b := testBot(t)
	store, err := lfg.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	b.store = store
	return b
}

// jsonOf is a component as Discord gets it, with mentions left readable:
// discordgo's components escape < and > however they are encoded, so the
// JSON is decoded and written again without that.
func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(tree); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

func TestFullCardTakesReserves(t *testing.T) {
	b := testBot(t)
	p := lfg.Post{ID: "abc123", LeaderID: "L", LeaderName: "Lea", LeaderChar: "Lunaria", GuildID: "g1", DungeonID: "krao-cave",
		LookingFor: []string{config.AnyID}, Status: lfg.StatusFull,
		Accepted: []lfg.Player{{UserID: "A", Name: "Ann", ClassID: "cleric", RoleID: "healer", GuildID: "g1", Char: "Annie"}},
		Reserves: []lfg.Player{{UserID: "R", Name: "Rex", ClassID: "ranger", RoleID: "dps", GuildID: "g1"}}}
	for _, l := range i18n.Langs {
		card := jsonOf(t, b.postCard(p, "g1", "", l))
		for _, want := range []string{l.T("card.join_reserve"), l.T("roster.reserves", 1), "`Lunaria`", "`Annie`", "<@R>"} {
			if !strings.Contains(card, want) {
				t.Errorf("%s full card lacks %q:\n%s", l, want, card)
			}
		}
	}

	// The leader can accept the reserve once a slot is free.
	p.Status, p.Missing = lfg.StatusOpen, 1
	panel := jsonOf(t, b.managePanel(p, i18n.English))
	if !strings.Contains(panel, customID(actAccept, p.ID)) || !strings.Contains(panel, "🪑 Rex") {
		t.Errorf("manage panel doesn't offer the reserve:\n%s", panel)
	}
	if card := jsonOf(t, b.postCard(p, "g1", "", i18n.English)); strings.Contains(card, "Join as reserve") {
		t.Error("a post with room takes players, not reserves")
	}
}

func TestPromotedReserveIsWelcomedOnce(t *testing.T) {
	p := lfg.Post{LeaderID: "L", Missing: 1, Status: lfg.StatusOpen}
	p.AddApplicant(lfg.Player{UserID: "a", RoleID: "healer"}, nil)
	p.Accept([]string{"a"}, nil)
	for _, id := range []string{"r1", "r2"} {
		p.AddApplicant(lfg.Player{UserID: id, RoleID: "healer"}, nil)
	}

	// Removing a party member and the reserve who took their slot at once
	// welcomes only the next reserve.
	var removed []lfg.Removal
	for _, id := range []string{"a", "r1"} {
		r, _ := p.Remove(id)
		removed = append(removed, r)
	}
	if got := firstPings(&p, removed...); len(got) != 1 || got[0].UserID != "r2" {
		t.Fatalf("welcomed %+v", got)
	}
	if got := firstPings(&p, removed...); len(got) != 0 {
		t.Fatalf("welcomed twice: %+v", got)
	}
}

func TestCleanChar(t *testing.T) {
	for in, want := range map[string]string{
		"  Lunaria ":            "Lunaria",
		"Lu`na`ria":             "Lunaria",
		"Two\nlines\there":      "Two lines here",
		strings.Repeat("x", 30): strings.Repeat("x", maxChar-1) + "…",
		"":                      "",
	} {
		if got := cleanChar(in); got != want {
			t.Errorf("cleanChar(%q) = %q, want %q", in, got, want)
		}
	}
	if charSuffix("") != "" || charSuffix("Lea") != " · `Lea`" {
		t.Errorf("charSuffix: %q", charSuffix("Lea"))
	}
}

func TestProfileAsksForCharacterAndReminders(t *testing.T) {
	b := testBot(t)
	prof := lfg.Profile{ClassID: "cleric", RoleID: "healer", Char: "Lunaria", Server: "Siel", CP: 3150, Faction: "asmodian",
		SkipReminders: true, ByDM: true}
	m := b.profileForm(prof, i18n.English)
	values := map[string]string{}
	for _, c := range m.Components {
		ti := c.(discordgo.Label).Component.(discordgo.TextInput)
		values[ti.CustomID] = ti.Value
	}
	if values["char"] != "Lunaria" || values["server"] != "Siel" || values["cp"] != "3150" {
		t.Errorf("profile form filled in with %v", values)
	}

	// The panel shows the profile, and its menus start from it; the time
	// zone is guessed until the player picks one.
	panel := b.profilePanel(prof, "cs", "", i18n.English)
	defaults := map[string][]string{}
	for _, c := range panel.(discordgo.Container).Components {
		if row, ok := c.(discordgo.ActionsRow); ok {
			if sel, ok := row.Components[0].(discordgo.SelectMenu); ok {
				for _, o := range sel.Options {
					if o.Default {
						defaults[sel.CustomID] = append(defaults[sel.CustomID], o.Value)
					}
				}
			}
		}
	}
	for id, want := range map[string]string{profChoice: "cleric|healer", profFaction: "asmodian", profZone: "Europe/Prague",
		profRemind: "off", profDM: "on"} {
		if got := defaults[profilePrefix+id]; !slices.Equal(got, []string{want}) {
			t.Errorf("%s menu starts at %v, want %s", id, got, want)
		}
	}
	raw := jsonOf(t, panel)
	for _, want := range []string{"`Lunaria`", "Siel", "3,150", profilePrefix + profEdit} {
		if !strings.Contains(raw, want) {
			t.Errorf("profile panel lacks %q:\n%s", want, raw)
		}
	}
	for _, l := range i18n.Langs {
		for _, p := range []lfg.Profile{{}, prof} {
			panel := b.profilePanel(p, "en-US", "✅", l)
			if count, textLen := measure(t, panel); count > maxComponents || textLen > maxTextLength {
				t.Errorf("%s profile panel: %d components, %d characters", l, count, textLen)
			}
			checkSelects(t, panel)
		}
	}

	join := b.joinModal(busyPost(b), lfg.Profile{Char: "Lunaria"}, false, false, i18n.English)
	if ti := join.Components[2].(discordgo.Label).Component.(discordgo.TextInput); ti.CustomID != "char" || ti.Value != "Lunaria" {
		t.Errorf("join form character: %+v", ti)
	}
}

func TestFactionAndServer(t *testing.T) {
	b := testBot(t)
	p := lfg.Post{ID: "p", LeaderID: "L", DungeonID: "krao-cave", LookingFor: []string{config.AnyID}, Missing: 1,
		Status: lfg.StatusOpen, Faction: "elyos"}
	r := rally(0, 1)
	r.Faction, r.Server = "elyos", "Siel"

	for _, c := range []struct {
		name            string
		post            lfg.Post
		faction, server string
		want            bool
	}{
		{"same faction", p, "elyos", "", true},
		{"other faction", p, "asmodian", "", false},
		{"faction not saved", p, "", "", true},
		{"a dungeon ignores the server", p, "elyos", "Zikel", true},
		{"rally on the same server", r, "elyos", " siel ", true},
		{"rally on another server", r, "elyos", "Zikel", false},
		{"rally, server not saved", r, "elyos", "", true},
		{"rally of the other faction", r, "asmodian", "Siel", false},
	} {
		if got := sideFits(c.post, c.faction, c.server); got != c.want {
			t.Errorf("%s: sideFits %v, want %v", c.name, got, c.want)
		}
		if got := b.canJoin(c.post, "u", lfg.Profile{Faction: c.faction, Server: c.server}); got != c.want {
			t.Errorf("%s: canJoin %v, want %v", c.name, got, c.want)
		}
	}

	// The card says whom the post is for.
	if card := jsonOf(t, b.postCard(r, "g1", "", i18n.English)); !strings.Contains(card, "☀️ Elyos · Siel server") {
		t.Errorf("rally card lacks its faction and server:\n%s", card)
	}
	if card := jsonOf(t, b.postCard(p, "g1", "", i18n.Czech)); !strings.Contains(card, "☀️ Elyos") || strings.Contains(card, "server") {
		t.Errorf("dungeon card:\n%s", card)
	}

	// The join form asks only what the profile doesn't settle.
	ids := func(m modal) []string {
		var out []string
		for _, c := range m.Components {
			switch v := c.(discordgo.Label).Component.(type) {
			case discordgo.TextInput:
				out = append(out, v.CustomID)
			case modalSelect:
				out = append(out, v.CustomID)
			}
		}
		return out
	}
	for _, c := range []struct {
		name string
		post lfg.Post
		prof lfg.Profile
		want []string
	}{
		{"fitting profile", p, lfg.Profile{Faction: "elyos"}, []string{"choice", "cp", "char"}},
		{"no faction saved", p, lfg.Profile{}, []string{"choice", "cp", "char", "faction"}},
		{"alt of the other faction", p, lfg.Profile{Faction: "asmodian"}, []string{"choice", "cp", "char", "faction"}},
		{"rally, fitting profile", r, lfg.Profile{Faction: "elyos", Server: "SIEL"}, []string{"choice", "cp", "char"}},
		{"rally, nothing saved", r, lfg.Profile{}, []string{"choice", "cp", "char", "faction", "server"}},
	} {
		if got := ids(b.joinModal(c.post, c.prof, false, false, i18n.English)); !slices.Equal(got, c.want) {
			t.Errorf("%s: join form asks %v, want %v", c.name, got, c.want)
		}
	}

	// The /lfg panel posts without a faction, and its menu can clear one;
	// a rally needs one. A rally's details ask for its game server.
	d := draft{LookingFor: []string{"tank"}, Missing: 1}
	b.selectDungeon(&d, "krao-cave")
	if postDisabled(b.draftPanel(d, i18n.English)) {
		t.Error("a dungeon post without a faction can't be posted")
	}
	d.Faction = "asmodian"
	if postDisabled(b.draftPanel(d, i18n.English)) {
		t.Error("a post with a faction can't be posted")
	}
	if opts := selectOptions(t, b.draftPanel(d, i18n.English), draftID(fieldFaction, false)); len(opts) != 3 ||
		opts[0].Value != config.AnyID || opts[0].Default || !opts[2].Default {
		t.Errorf("dungeon faction menu %+v", opts)
	}
	rally := draft{Abyss: true, LookingFor: []string{config.AnyID}}
	b.selectDungeon(&rally, "artifact-siege")
	if !postDisabled(b.draftPanel(rally, i18n.English)) {
		t.Error("a rally without a faction can be posted")
	}
	if opts := selectOptions(t, b.draftPanel(rally, i18n.English), draftID(fieldFaction, true)); len(opts) != 2 {
		t.Errorf("a rally's faction menu offers %+v", opts)
	}
	rally.Faction = "elyos"
	if postDisabled(b.draftPanel(rally, i18n.English)) {
		t.Error("a rally with a faction can't be posted")
	}
	if got := ids(b.detailsModal(d, i18n.English)); slices.Contains(got, "server") {
		t.Errorf("a dungeon post asks for a game server: %v", got)
	}
	abyss := draft{Abyss: true, LookingFor: []string{config.AnyID}, Server: "Siel"}
	if got := ids(b.detailsModal(abyss, i18n.English)); !slices.Contains(got, "server") {
		t.Errorf("a rally's details don't ask for a game server: %v", got)
	}
	if got := ids(b.editModal(r, time.UTC, i18n.English)); !slices.Contains(got, "server") {
		t.Errorf("a rally's edit form doesn't ask for a game server: %v", got)
	}

	// Without factions in game.json, nothing asks for one.
	b.game.Factions = nil
	d.Faction = ""
	if postDisabled(b.draftPanel(d, i18n.English)) {
		t.Error("without factions, a post needs none")
	}
}

func TestCanJoinFollowsProfile(t *testing.T) {
	b := testBot(t)
	p := lfg.Post{ID: "p", LeaderID: "L", DungeonID: "krao-cave", LookingFor: []string{"healer"}, MinCP: 2600, Missing: 1,
		Status: lfg.StatusOpen}
	for _, c := range []struct {
		name   string
		user   string
		prof   lfg.Profile
		change func(p *lfg.Post)
		want   bool
	}{
		{"no profile", "u", lfg.Profile{}, nil, true},
		{"healer class", "u", lfg.Profile{ClassID: "cleric", CP: 2700}, nil, true},
		// A Chanter can heal, even if they saved DPS as their main role.
		{"class with a fitting role", "u", lfg.Profile{ClassID: "chanter", RoleID: "dps"}, nil, true},
		{"wrong class", "u", lfg.Profile{ClassID: "ranger"}, nil, false},
		{"Combat Power too low", "u", lfg.Profile{ClassID: "cleric", CP: 2500}, nil, false},
		{"leader", "L", lfg.Profile{}, nil, false},
		{"already on it", "u", lfg.Profile{}, func(p *lfg.Post) { p.Applicants = []lfg.Player{{UserID: "u"}} }, false},
		{"full takes reserves", "u", lfg.Profile{}, func(p *lfg.Post) { p.Status = lfg.StatusFull }, true},
		{"closed", "u", lfg.Profile{}, func(p *lfg.Post) { p.Status = lfg.StatusClosed }, false},
	} {
		post := p
		if c.change != nil {
			c.change(&post)
		}
		if got := b.canJoin(post, c.user, c.prof); got != c.want {
			t.Errorf("%s: canJoin %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSortRuns(t *testing.T) {
	now := time.Now()
	posts := []lfg.Post{
		{ID: "full-soon", Status: lfg.StatusFull, StartAt: now.Add(time.Minute)},
		{ID: "later", Status: lfg.StatusOpen, StartAt: now.Add(2 * time.Hour)},
		{ID: "when-full", Status: lfg.StatusOpen},
		{ID: "soon", Status: lfg.StatusOpen, StartAt: now.Add(30 * time.Minute)},
	}
	sortRuns(posts, now)
	var ids []string
	for _, p := range posts {
		ids = append(ids, p.ID)
	}
	if want := []string{"when-full", "soon", "later", "full-soon"}; !slices.Equal(ids, want) {
		t.Errorf("order %v, want %v", ids, want)
	}
}

func TestFindPanel(t *testing.T) {
	b := iconBot(t)
	p := busyPost(b)
	p.GuildID, p.Messages = "g1", []lfg.MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m1"}}
	var found []lfg.Post
	for n := range 25 {
		p.ID = fmt.Sprint("post", n)
		found = append(found, p)
	}
	for _, l := range i18n.Langs {
		for name, panel := range map[string]discordgo.MessageComponent{
			"many":       b.findPanel(found, "g1", lfg.Profile{ClassID: "cleric", CP: 3000}, l),
			"none":       b.findPanel(nil, "g1", lfg.Profile{}, l),
			"no profile": b.findPanel(found[:1], "g2", lfg.Profile{}, l),
		} {
			count, textLen := measure(t, panel)
			if count > maxComponents || textLen > maxTextLength {
				t.Errorf("%s %s find panel: %d components, %d characters", l, name, count, textLen)
			}
			checkSelects(t, panel)
		}
	}
	panel := jsonOf(t, b.findPanel(found[:1], "g2", lfg.Profile{}, i18n.English))
	if !strings.Contains(panel, "https://discord.com/channels/g1/c1/m1") || !strings.Contains(panel, idFindJoin) {
		t.Errorf("find panel links the leader's copy and offers to join:\n%s", panel)
	}
}

func TestAlerts(t *testing.T) {
	b := storeBot(t)
	p := lfg.Post{ID: "p", LeaderID: "L", LeaderName: "Lea", GuildID: "g1", DungeonID: "krao-cave", ModeID: "conquest-hard",
		LookingFor: []string{"healer"}, MinCP: 2600, Missing: 2, Status: lfg.StatusOpen,
		Messages: []lfg.MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m1"}}}
	alert := lfg.Alert{UserID: "u", Dungeons: []string{"krao-cave", "draupnir"}, Choices: []string{"ranger|dps", "chanter|healer"}}

	if !b.alertMatches(alert, p) {
		t.Error("a Chanter healer alert matches a post looking for healers")
	}
	other := p
	other.DungeonID = "draupnir"
	other.LookingFor = []string{"tank"}
	if b.alertMatches(alert, other) {
		t.Error("nobody in the alert tanks")
	}
	other = p
	other.DungeonID = "fire-temple"
	if b.alertMatches(alert, other) {
		t.Error("fire temple isn't among the alert's dungeons")
	}
	b.store.SetProfile(lfg.Profile{UserID: "u", ClassID: "chanter", RoleID: "healer", CP: 2500})
	if b.alertMatches(alert, p) {
		t.Error("the player's Combat Power is below the post's minimum")
	}

	for _, l := range i18n.Langs {
		for name, panel := range map[string]discordgo.MessageComponent{
			"on":  b.alertPanel(lfg.Alert{Dungeons: []string{"krao-cave"}, Choices: alert.Choices}, lfg.Profile{CP: 3000}, l),
			"off": b.alertPanel(lfg.Alert{}, lfg.Profile{}, l),
			"dm":  b.alertDM(busyPost(b), p.Messages[0], l),
		} {
			count, textLen := measure(t, panel)
			if count > maxComponents || textLen > maxTextLength {
				t.Errorf("%s %s alert: %d components, %d characters", l, name, count, textLen)
			}
			checkSelects(t, panel)
		}
	}
	// The game took its only dungeon out: no posts come for it anymore.
	gone := jsonOf(t, b.alertPanel(lfg.Alert{Dungeons: []string{"corroded-decontamination-facility"}, Choices: alert.Choices}, lfg.Profile{}, i18n.English))
	if !strings.Contains(gone, "Alerts are off") {
		t.Errorf("alert for a dungeon that's gone:\n%s", gone)
	}
	on := jsonOf(t, b.alertPanel(lfg.Alert{Dungeons: []string{"krao-cave"}, Choices: []string{"chanter|healer"}}, lfg.Profile{}, i18n.English))
	if !strings.Contains(on, "Alerts are on") || !strings.Contains(on, "Krao Cave") {
		t.Errorf("alert panel:\n%s", on)
	}
	if dm := jsonOf(t, b.alertDM(p, p.Messages[0], i18n.Czech)); !strings.Contains(dm, "https://discord.com/channels/g1/c1/m1") ||
		!strings.Contains(dm, "Nový nábor") {
		t.Errorf("Czech alert DM:\n%s", dm)
	}
}

func TestStats(t *testing.T) {
	now := time.Now()
	runs := []lfg.Run{
		{GuildID: "g1", DungeonID: "krao-cave", ModeID: "conquest-hard", Status: lfg.StatusClosed, CreatedAt: now, FilledAt: now.Add(10 * time.Minute), Players: 4},
		{GuildID: "g1", DungeonID: "krao-cave", ModeID: "conquest-hard", Status: lfg.StatusExpired, CreatedAt: now, FilledAt: now.Add(30 * time.Minute), Players: 4},
		{GuildID: "g2", DungeonID: "krao-cave", ModeID: "conquest", Status: lfg.StatusExpired, CreatedAt: now, FilledAt: now.Add(90 * time.Minute), Players: 4},
		{GuildID: "g2", DungeonID: "fire-temple", ModeID: "conquest", Status: lfg.StatusOpen, CreatedAt: now, Players: 1},
	}
	s := summarize(runs)
	switch {
	case s.Posted != 4 || s.Open != 1 || s.Filled != 3 || s.Players != 13:
		t.Fatalf("counts %+v", s)
	case s.FillTime != 30*time.Minute:
		t.Fatalf("median fill time %v", s.FillTime)
	case len(s.Dungeons) != 2 || s.Dungeons[0] != (tally{ID: "krao-cave", N: 3, Mode: "conquest-hard"}):
		t.Fatalf("dungeons %+v", s.Dungeons)
	case len(s.Guilds) != 2 || s.Guilds[0].ID != "g1" || s.Guilds[0].N != 2:
		t.Fatalf("guilds %+v", s.Guilds)
	}

	b := storeBot(t)
	for _, l := range i18n.Langs {
		for _, days := range statsPeriods {
			panel := b.statsPanel(s, days, 3, map[string]string{"g1": "One"}, l)
			if count, textLen := measure(t, panel); count > maxComponents || textLen > maxTextLength {
				t.Errorf("%s stats: %d components, %d characters", l, count, textLen)
			}
			if raw := jsonOf(t, panel); strings.Contains(raw, "stats.period") {
				t.Errorf("%s stats for %d days lacks a period name", l, days)
			}
		}
	}
	panel := jsonOf(t, b.statsPanel(s, 7, 3, map[string]string{"g1": "One"}, i18n.English))
	for _, want := range []string{"Filled: **3** (75%)", "30 min", "Krao Cave** — 3 runs · mostly Conquest [Hard]", "By server", "• One — 2 runs", "• g2 — 2 runs"} {
		if !strings.Contains(panel, want) {
			t.Errorf("stats lack %q:\n%s", want, panel)
		}
	}
	if alone := jsonOf(t, b.statsPanel(summarize(nil), 7, 1, nil, i18n.Czech)); !strings.Contains(alone, "nevznikl") {
		t.Errorf("empty stats:\n%s", alone)
	}
	if duration(150*time.Minute, i18n.English) != "2 h 30 min" || duration(10*time.Second, i18n.English) != "1 min" {
		t.Errorf("durations %q %q", duration(150*time.Minute, i18n.English), duration(10*time.Second, i18n.English))
	}
}

func TestCommandsFitDiscordLimits(t *testing.T) {
	b := testBot(t)
	commands := commandList(b.game)
	if len(commands) > 100 {
		t.Fatalf("%d commands", len(commands))
	}
	var walk func(opts []*discordgo.ApplicationCommandOption)
	walk = func(opts []*discordgo.ApplicationCommandOption) {
		for _, o := range opts {
			if len(o.Choices) > 25 || len(o.Description) > 100 || len(o.Description) == 0 {
				t.Errorf("option %s: %d choices, description %q", o.Name, len(o.Choices), o.Description)
			}
			for _, c := range o.Choices {
				if len(c.Name) == 0 || len(c.Name) > 100 {
					t.Errorf("option %s: choice name %q", o.Name, c.Name)
				}
			}
			walk(o.Options)
		}
	}
	for _, c := range commands {
		if len(c.Description) == 0 || len(c.Description) > 100 {
			t.Errorf("/%s: description %q", c.Name, c.Description)
		}
		walk(c.Options)
	}
}

// selectOptions lists the options of the panel's select menu with the
// given custom ID.
func selectOptions(t *testing.T, c discordgo.MessageComponent, customID string) []discordgo.SelectMenuOption {
	t.Helper()
	var walk func(c discordgo.MessageComponent) []discordgo.SelectMenuOption
	walk = func(c discordgo.MessageComponent) []discordgo.SelectMenuOption {
		var comps []discordgo.MessageComponent
		switch v := c.(type) {
		case discordgo.Container:
			comps = v.Components
		case discordgo.ActionsRow:
			comps = v.Components
		case discordgo.SelectMenu:
			if v.CustomID == customID {
				return v.Options
			}
		}
		for _, cc := range comps {
			if opts := walk(cc); opts != nil {
				return opts
			}
		}
		return nil
	}
	opts := walk(c)
	if opts == nil {
		t.Fatalf("no %s menu on the panel", customID)
	}
	return opts
}

// Any faction on the /lfg panel clears the faction from the profile; a
// rally keeps its faction.
func TestDungeonDraftClearsFaction(t *testing.T) {
	f := &fakeDiscord{}
	b := goneBot(t, f)
	b.drafts = map[string]*draft{}
	for _, abyss := range []bool{false, true} {
		b.putDraft("someone", draft{Abyss: abyss, LookingFor: []string{config.AnyID}, Missing: 1, Faction: "elyos"})
		ic := clickJSON(t, draftID(fieldFaction, abyss), discordgo.MessageFlagsIsComponentsV2, "en-US", "[]")
		if err := b.onDraft(ic.Interaction, fieldFaction, []string{config.AnyID}, abyss); err != nil {
			t.Fatal(err)
		}
		d, _ := b.getDraft("someone", abyss)
		if want := map[bool]string{false: "", true: "elyos"}[abyss]; d.Faction != want {
			t.Errorf("abyss %v: Any faction leaves the draft's faction %q, want %q", abyss, d.Faction, want)
		}
	}
}

// /lfg opens on Any faction even when the profile has one; /lfg-abyss
// opens on the profile's faction, because a rally needs one.
func TestNewDraftFaction(t *testing.T) {
	f := &fakeDiscord{}
	b := goneBot(t, f)
	b.drafts = map[string]*draft{}
	if err := b.store.SetProfile(lfg.Profile{UserID: "someone", Faction: "elyos"}); err != nil {
		t.Fatal(err)
	}
	for _, abyss := range []bool{false, true} {
		raw := fmt.Sprintf(`{"id":"9","application_id":"8","type":2,"token":"tok","guild_id":"g1","channel_id":"c1","locale":"en-US",
			"member":{"user":{"id":"someone","username":"someone"},"permissions":"0"},
			"data":{"id":"1","name":%q,"type":1}}`, draftCommand(abyss))
		var ic discordgo.InteractionCreate
		if err := json.Unmarshal([]byte(raw), &ic); err != nil {
			t.Fatal(err)
		}
		if err := b.cmdLFG(ic.Interaction, abyss); err != nil {
			t.Fatal(err)
		}
		d, ok := b.getDraft("someone", abyss)
		if want := map[bool]string{false: "", true: "elyos"}[abyss]; !ok || d.Faction != want {
			t.Errorf("abyss %v: the new draft's faction is %q, want %q", abyss, d.Faction, want)
		}
		if !abyss {
			opts := selectOptions(t, b.draftPanel(d, i18n.English), draftID(fieldFaction, false))
			if opts[0].Value != config.AnyID || !opts[0].Default || slices.ContainsFunc(opts[1:], func(o discordgo.SelectMenuOption) bool { return o.Default }) {
				t.Errorf("/lfg doesn't open on Any faction: %+v", opts)
			}
		}
	}
}

// A character name and Combat Power saved in /profile show on the open runs
// the player is on, but not on their alt's, nor on a run that ended.
func TestProfileFollowsToRuns(t *testing.T) {
	f := &fakeDiscord{}
	b := goneBot(t, f)
	b.drafts = map[string]*draft{}
	create := func(p lfg.Post) lfg.Post {
		t.Helper()
		p.DungeonID, p.LookingFor, p.Status, p.CreatedAt, p.ExpiresAt = "krao-cave", []string{config.AnyID}, lfg.StatusOpen,
			time.Now(), time.Now().Add(time.Hour)
		p, err := b.store.CreatePost(p, 5)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	led := create(lfg.Post{LeaderID: "someone", LeaderChar: "Lunaria", LeaderCP: 3000, Missing: 2})
	joined := create(lfg.Post{LeaderID: "L1", Missing: 2,
		Accepted: []lfg.Player{{UserID: "someone", ClassID: "cleric", Char: "lunaria", CP: 3000}}})
	alt := create(lfg.Post{LeaderID: "L2", Missing: 2,
		Applicants: []lfg.Player{{UserID: "someone", ClassID: "ranger", Char: "Shadow", CP: 2100}}})
	ended := create(lfg.Post{LeaderID: "L3", Missing: 2,
		Accepted: []lfg.Player{{UserID: "someone", ClassID: "cleric", Char: "Lunaria", CP: 3000}}})
	if _, err := b.store.UpdatePost(ended.ID, func(p *lfg.Post) error { return p.Close(lfg.StatusClosed, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	if err := b.store.SetProfile(lfg.Profile{UserID: "someone", Char: "Lunaria", CP: 3000}); err != nil {
		t.Fatal(err)
	}
	b.store.AddMessages(joined.ID, []lfg.MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m-joined"}})
	b.store.AddMessages(alt.ID, []lfg.MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m-alt"}})

	submit := func(char, cp string) {
		t.Helper()
		raw := fmt.Sprintf(`{"id":"9","application_id":"8","type":5,"token":"tok","guild_id":"g1","channel_id":"c1","locale":"cs",
			"member":{"user":{"id":"someone","username":"someone"},"permissions":"0"},
			"data":{"custom_id":%q,"components":[
				{"type":1,"components":[{"type":4,"custom_id":"char","value":%q}]},
				{"type":1,"components":[{"type":4,"custom_id":"server","value":""}]},
				{"type":1,"components":[{"type":4,"custom_id":"cp","value":%q}]}]}}`, idProfileModal, char, cp)
		var ic discordgo.InteractionCreate
		if err := json.Unmarshal([]byte(raw), &ic); err != nil {
			t.Fatal(err)
		}
		if err := b.onProfileSubmit(ic.Interaction); err != nil {
			t.Fatal(err)
		}
		b.syncWG.Wait()
	}
	shows := func(id string) (string, int) {
		p, _ := b.store.Post(id)
		for _, pl := range p.People() {
			if pl.UserID == "someone" {
				return pl.Char, pl.CP
			}
		}
		return "", 0
	}

	// A better Combat Power, and the name fixed.
	submit("Lunária", "3150")
	for name, id := range map[string]string{"led": led.ID, "joined": joined.ID} {
		if char, cp := shows(id); char != "Lunária" || cp != 3150 {
			t.Errorf("%s run shows %s %d", name, char, cp)
		}
	}
	if char, cp := shows(alt.ID); char != "Shadow" || cp != 2100 {
		t.Errorf("the alt's run shows %s %d", char, cp)
	}
	if char, cp := shows(ended.ID); char != "Lunaria" || cp != 3000 {
		t.Errorf("the ended run shows %s %d", char, cp)
	}
	if !f.made("PATCH /channels/c1/messages/m-joined") || f.made("PATCH /channels/c1/messages/m-alt") {
		t.Errorf("the changed run's card wasn't the one edited: %v", f.calls)
	}

	// Switching the profile to the alt it's already on a run with leaves
	// the main's runs alone.
	submit("Shadow", "2200")
	if char, cp := shows(joined.ID); char != "Lunária" || cp != 3150 {
		t.Errorf("the main's run shows %s %d after switching to the alt", char, cp)
	}
	if char, cp := shows(alt.ID); char != "Shadow" || cp != 2200 {
		t.Errorf("the alt's run shows %s %d", char, cp)
	}
}

// Discord refuses the DM of a player who left, closed their DMs or blocked
// the bot. After a few in a row the bot turns their alert off; nobody else
// would, and it would go on trying for every post that matches.
func TestAnAlertNobodyGetsIsTurnedOff(t *testing.T) {
	refused := &discordgo.RESTError{Message: &discordgo.APIErrorMessage{Code: discordgo.ErrCodeCannotSendMessagesToThisUser}}
	b := goneBot(t, &fakeDiscord{})
	alert := lfg.Alert{UserID: "A", GuildID: "g1", Lang: "en", Dungeons: []string{"krao-cave"}, Choices: []string{"cleric|healer"}}
	if err := b.store.SetAlert(alert); err != nil {
		t.Fatal(err)
	}
	on := func() bool { _, ok := b.store.Alert("A"); return ok }

	// A DM that got through in between starts the count again, and one that
	// failed for another reason doesn't count.
	b.alertSent("A", refused)
	b.alertSent("A", refused)
	b.alertSent("A", nil)
	b.alertSent("A", refused)
	b.alertSent("A", refused)
	b.alertSent("A", fmt.Errorf("Discord is down"))
	if !on() {
		t.Fatal("the alert was turned off before three DMs in a row were refused")
	}
	b.alertSent("A", refused)
	if on() {
		t.Error("the alert is still on after three refused DMs in a row")
	}

	// Setting the alert up again starts the count again too.
	b.store.SetAlert(alert)
	b.alertSent("A", refused)
	b.alertSent("A", refused)
	b.store.SetAlert(alert)
	b.alertSent("A", refused)
	if !on() {
		t.Error("an alert set up again was turned off for DMs refused before")
	}
}
