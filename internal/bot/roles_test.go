package bot

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/config"
	"aion2bot/internal/i18n"
	"aion2bot/internal/lfg"
)

// A dungeon run with room offers a reserve's place next to Join, on the card
// and in its threads; a full one signs everyone up as a reserve through Join
// already, and a rally takes players straight in.
func TestReserveButton(t *testing.T) {
	b := testBot(t)
	p, _ := notePost()
	has := func(comps ...discordgo.MessageComponent) bool {
		return strings.Contains(jsonOf(t, comps), customID(actReserve, p.ID))
	}
	if !has(b.postCard(p, "g1", "", i18n.English)...) || !has(threadButtons(p.ID, false, i18n.English)...) {
		t.Error("an open run doesn't offer a reserve's place")
	}
	full := p
	full.Status = lfg.StatusFull
	if has(b.postCard(full, "g1", "", i18n.English)...) {
		t.Error("a full run offers a second reserve button")
	}
	if r := rally(10, 3); has(b.postCard(r, "g1", "", i18n.English)...) || has(threadButtons(r.ID, true, i18n.English)...) {
		t.Error("a rally offers a reserve's place")
	}
	ended := p
	ended.Close(lfg.StatusClosed, p.StartAt)
	if has(b.postCard(ended, "g1", "", i18n.English)...) {
		t.Error("an ended run offers a reserve's place")
	}

	// The form for it says so, and is sent back as one.
	for _, l := range i18n.Langs {
		m := b.joinModal(p, lfg.Profile{}, false, true, l)
		if m.CustomID != customID(actReserveForm, p.ID) || m.Title != truncate(l.T("join.title_reserve", "Krao Cave"), 45) {
			t.Errorf("%s reserve form %q %q", l, m.CustomID, m.Title)
		}
	}
	if r := rally(10, 3); b.joinModal(r, lfg.Profile{}, false, true, i18n.English).CustomID != customID(actJoinForm, r.ID) {
		t.Error("a rally's join form signs players up as reserves")
	}
}

// The card and the manage panel count the players of each role needed, as
// they show; the join form marks the roles that make a player switch to a
// role still needed, or a reserve.
func TestRoleNeedsShow(t *testing.T) {
	b := testBot(t)
	// Lea heals and Tom tanks; two players missing, one of them a healer.
	p, _ := notePost()
	p.RoleNeeds = map[string]int{"tank": 1, "healer": 2}
	for _, l := range i18n.Langs {
		line := l.T("card.roles", "🟦 Tank 1/1 · 🟩 Healer 1/2")
		if card := jsonOf(t, b.postCard(p, "g1", "", l)); !strings.Contains(card, line) {
			t.Errorf("%s card lacks %q:\n%s", l, line, card)
		}
		if panel := jsonOf(t, b.managePanel(p, l)); !strings.Contains(panel, line) || !strings.Contains(panel, customID(actRoles, p.ID)) {
			t.Errorf("%s manage panel lacks the roles needed:\n%s", l, panel)
		}
	}
	if rally := rally(10, 3); b.roleNeedsLine(rally, i18n.English) != "" ||
		strings.Contains(jsonOf(t, b.managePanel(rally, i18n.English)), customID(actRoles, rally.ID)) {
		t.Error("a rally shows roles needed")
	}
	options := func(p lfg.Post, reserve bool) []discordgo.SelectMenuOption {
		return b.joinModal(p, lfg.Profile{}, false, reserve, i18n.English).Components[0].(discordgo.Label).Component.(modalSelect).Options
	}

	// With a place free, every choice joins as it is.
	for _, o := range options(p, false) {
		if o.Description != "" {
			t.Errorf("option %s with a place free: %q", o.Value, o.Description)
		}
	}
	// Once the place left is held for a healer, a Cleric would heal, and the
	// rest would be reserves: beside Lea the Cleric, a Chanter heals only as
	// a backup, and counts as DPS.
	busy := p
	busy.Accepted = append(slices.Clone(p.Accepted), lfg.Player{UserID: "S", ClassID: "sorcerer", RoleID: "dps"})
	busy.Missing, busy.LookingFor = 1, []string{"tank", "dps", "healer"}
	for _, o := range options(busy, false) {
		want := i18n.English.T("join.role_held", "Healer")
		switch o.Value {
		case "cleric|healer":
			want = ""
		case "cleric|dps":
			want = i18n.English.T("join.role_switch", "Healer")
		}
		if o.Description != want {
			t.Errorf("option %s: %q, want %q", o.Value, o.Description, want)
		}
	}
	// Signing up as a reserve, nothing is held.
	for _, o := range options(busy, true) {
		if o.Description != "" {
			t.Errorf("reserve form option %s: %q", o.Value, o.Description)
		}
	}

	// /lfg-find tells a Cleric they'd heal, and a Templar they'd be a
	// reserve.
	for prof, want := range map[lfg.Profile]string{
		{UserID: "X", ClassID: "cleric", RoleID: "dps"}:   i18n.English.T("find.option_switch", "Healer"),
		{UserID: "X", ClassID: "templar", RoleID: "tank"}: i18n.English.T("find.option_held", "Healer"),
	} {
		if find := jsonOf(t, b.findPanel([]lfg.Post{busy}, "g1", prof, i18n.English)); !strings.Contains(find, want) {
			t.Errorf("/lfg-find lacks %q:\n%s", want, find)
		}
		if find := jsonOf(t, b.findPanel([]lfg.Post{p}, "g1", prof, i18n.English)); strings.Contains(find, want) {
			t.Errorf("/lfg-find says %q with a place free", want)
		}
	}
}

// The roles needed form offers no minimum, then up to the party's size, and
// reads back what the leader picked.
func TestRolesModal(t *testing.T) {
	b := testBot(t)
	m := b.rolesModal("x", 5, map[string]int{"healer": 2, "dps": 7}, i18n.Czech)
	if len(m.Components) != len(b.game.Roles) || len([]rune(m.Title)) > 45 {
		t.Fatalf("form %q with %d parts", m.Title, len(m.Components))
	}
	values := map[string][]string{}
	for n, c := range m.Components {
		label := c.(discordgo.Label)
		sel := label.Component.(modalSelect)
		if len([]rune(label.Label)) > 45 || len([]rune(label.Description)) > 100 || len(sel.Options) > 25 {
			t.Errorf("%q too long", label.Label)
		}
		if sel.Options[0].Value != "0" || sel.Options[0].Label != i18n.Czech.T("roles.no_min") {
			t.Errorf("%s starts with %+v", sel.CustomID, sel.Options[0])
		}
		var picked []string
		for _, o := range sel.Options {
			if o.Default {
				picked = append(picked, o.Value)
			}
		}
		want := map[string]string{"tank": "0", "healer": "2", "dps": "7"}[b.game.Roles[n].ID]
		if !slices.Equal(picked, []string{want}) {
			t.Errorf("%s picks %v, want %s", sel.CustomID, picked, want)
		}
		values[sel.CustomID] = picked
	}
	if got := b.roleNeeds(values); !maps.Equal(got, map[string]int{"healer": 2, "dps": 7}) {
		t.Errorf("read back %v", got)
	}
	if got := b.roleNeeds(map[string][]string{roleNeedID("tank"): {"0"}}); got != nil {
		t.Errorf("no needs read back as %v", got)
	}
	// Without a party size, it offers up to the most players a post misses.
	if opts := b.rolesModal("x", 0, nil, i18n.English).Components[0].(discordgo.Label).Component.(modalSelect).Options; len(opts) != b.game.MaxMissing+2 {
		t.Errorf("%d options without a party size", len(opts))
	}
}

// The /lfg panel takes the roles needed from its form, and won't post more
// than the party misses; /lfg-abyss doesn't ask.
func TestDraftTakesRoleNeeds(t *testing.T) {
	f := inviteDiscord()
	b := goneBot(t, f)
	b.drafts = map[string]*draft{}
	b.putDraft("L", draft{LookingFor: []string{config.AnyID}, Missing: 1})
	b.onInteraction(nil, interaction(t, discordgo.InteractionMessageComponent, "L",
		fmt.Sprintf(`{"custom_id":%q,"component_type":2}`, draftID(fieldRoles, false))))
	if got := answers(f); len(got) != 1 || !strings.Contains(got[0], roleNeedID("healer")) {
		t.Fatalf("the form: %q", got)
	}
	b.onInteraction(nil, interaction(t, discordgo.InteractionModalSubmit, "L", fmt.Sprintf(`{"custom_id":%q,"components":[
		{"type":18,"component":{"type":3,"custom_id":%q,"values":["1"]}},
		{"type":18,"component":{"type":3,"custom_id":%q,"values":["0"]}},
		{"type":18,"component":{"type":3,"custom_id":%q,"values":["2"]}}]}`,
		draftID(fieldRoles, false), roleNeedID("tank"), roleNeedID("dps"), roleNeedID("healer"))))
	d, _ := b.getDraft("L", false)
	if !maps.Equal(d.RoleNeeds, map[string]int{"tank": 1, "healer": 2}) {
		t.Errorf("draft needs %v", d.RoleNeeds)
	}
	if got := answers(f); len(got) != 2 || !strings.Contains(got[1], i18n.Czech.T("draft.roles", "")) {
		t.Errorf("the panel: %q", got)
	}
	// Three players needed, one missing; a healer leading needs one fewer.
	if !b.needsTooMany(d) {
		t.Error("the draft needs more players than it misses")
	}
	d.Missing, d.Class, d.Role = 2, "cleric", "healer"
	if b.needsTooMany(d) {
		t.Error("the leader doesn't count")
	}

	abyss := draft{Abyss: true, LookingFor: []string{config.AnyID}}
	if strings.Contains(jsonOf(t, b.draftPanel(abyss, i18n.English)), draftID(fieldRoles, false)) {
		t.Error("the /lfg-abyss panel asks for roles needed")
	}
}

// From the card: a player signs up as a reserve, the leader needs another
// healer, and the place left is held for one: a Cleric who picked DPS
// heals, a DPS is a reserve and can't be accepted.
func TestReserveAndRoleNeedsFlow(t *testing.T) {
	t.Parallel()
	f := inviteDiscord()
	b := goneBot(t, f)
	// Lea leads as a healer, with Tom the tank; two players missing.
	p := postWithCard(t, b)
	click := func(userID, id string) {
		t.Helper()
		b.onInteraction(nil, interaction(t, discordgo.InteractionMessageComponent, userID, fmt.Sprintf(`{"custom_id":%q,"component_type":2}`, id)))
		b.syncWG.Wait()
	}
	pick := func(userID, id string, values ...string) {
		t.Helper()
		raw, _ := json.Marshal(values)
		b.onInteraction(nil, interaction(t, discordgo.InteractionMessageComponent, userID, fmt.Sprintf(`{"custom_id":%q,"component_type":3,
			"values":%s}`, id, raw)))
		b.syncWG.Wait()
	}
	join := func(userID, form, choice string) {
		t.Helper()
		b.onInteraction(nil, interaction(t, discordgo.InteractionModalSubmit, userID, fmt.Sprintf(`{"custom_id":%q,"components":[
			{"type":18,"component":{"type":3,"custom_id":"choice","values":[%q]}},
			{"type":18,"component":{"type":4,"custom_id":"gs","value":"3100"}}]}`, form, choice)))
		b.syncWG.Wait()
	}
	need := func(userID, tanks, healers string) {
		t.Helper()
		b.onInteraction(nil, interaction(t, discordgo.InteractionModalSubmit, userID, fmt.Sprintf(`{"custom_id":%q,"components":[
			{"type":18,"component":{"type":3,"custom_id":%q,"values":[%q]}},
			{"type":18,"component":{"type":3,"custom_id":%q,"values":[%q]}}]}`,
			customID(actRolesForm, p.ID), roleNeedID("tank"), tanks, roleNeedID("healer"), healers)))
		b.syncWG.Wait()
	}
	last := func() string {
		t.Helper()
		got := answers(f)
		if len(got) == 0 {
			t.Fatal("no answer")
		}
		return got[len(got)-1]
	}

	// Bob opens the reserve's form, and signs up with it.
	click("B", customID(actReserve, p.ID))
	if !strings.Contains(last(), customID(actReserveForm, p.ID)) {
		t.Fatalf("the reserve's form: %s", last())
	}
	join("B", customID(actReserveForm, p.ID), "sorcerer|dps")
	if p, _ = b.store.Post(p.ID); !p.IsReserve("B") || p.Missing != 2 || p.Status != lfg.StatusOpen {
		t.Fatalf("Bob isn't a reserve: %+v", p)
	}
	if want := "Jsi **1. náhradník**"; !strings.Contains(last(), want) {
		t.Errorf("Bob was told %s", last())
	}

	// Only the leader sets the roles needed, and no more than the party
	// misses.
	need("B", "0", "2")
	if p, _ = b.store.Post(p.ID); p.RoleNeeds != nil {
		t.Fatalf("a player set roles needed: %v", p.RoleNeeds)
	}
	click("L", customID(actRoles, p.ID))
	if !strings.Contains(last(), customID(actRolesForm, p.ID)) {
		t.Fatalf("the roles needed form: %s", last())
	}
	notes := len(notesIn(f, "m1"))
	need("L", "0", "2")
	if p, _ = b.store.Post(p.ID); !maps.Equal(p.RoleNeeds, map[string]int{"healer": 2}) {
		t.Fatalf("needs %v", p.RoleNeeds)
	}
	if got := notesIn(f, "m1"); len(got) != notes+1 || !strings.Contains(got[len(got)-1], "Potřebné role") {
		t.Errorf("the threads weren't told: %q", got[notes:])
	}
	need("L", "2", "3")
	if p, _ = b.store.Post(p.ID); !maps.Equal(p.RoleNeeds, map[string]int{"healer": 2}) || !strings.Contains(last(), "Nezměněno") {
		t.Fatalf("needs past the party: %v, told %s", p.RoleNeeds, last())
	}
	pick("L", customID(actLooking, p.ID), "tank", "dps", "healer")

	// One place is free, so Dan the DPS gets in; the other is held.
	join("D", customID(actJoinForm, p.ID), "sorcerer|dps")
	pick("L", customID(actAccept, p.ID), "D")
	if p, _ = b.store.Post(p.ID); !p.InParty("D") || p.Missing != 1 {
		t.Fatalf("Dan isn't in: %+v", p)
	}
	// Una the Ranger is a reserve, and hears why.
	join("U", customID(actJoinForm, p.ID), "ranger|dps")
	if p, _ = b.store.Post(p.ID); !p.IsReserve("U") {
		t.Fatalf("Una isn't a reserve: %+v", p)
	}
	if !strings.Contains(last(), "Zbylá místa v partě jsou držená pro 🟩 Healer, takže jsi **2. náhradník**") {
		t.Errorf("Una was told %s", last())
	}
	// Cora the Cleric, who picked DPS, waits as a healer, and hears so.
	join("C", customID(actJoinForm, p.ID), "cleric|dps")
	p, _ = b.store.Post(p.ID)
	if pl, ok := p.WaitingPlayer("C"); !ok || p.IsReserve("C") || pl.RoleID != "healer" {
		t.Fatalf("Cora doesn't wait as a healer: %+v", p)
	}
	if !strings.Contains(last(), "Zbylá místa v partě jsou držená pro 🟩 Healer, takže se přidáváš jako 🟩 Healer") {
		t.Errorf("Cora was told %s", last())
	}
	// Chad the Chanter would only stand in for a healer beside Lea, so he
	// is a reserve, as a healer or not.
	join("H", customID(actJoinForm, p.ID), "chanter|healer")
	if p, _ = b.store.Post(p.ID); !p.IsReserve("H") {
		t.Fatalf("Chad isn't a reserve: %+v", p)
	}

	// The leader can't take Bob in; Rita the Cleric, a reserve who picked
	// DPS, heals.
	pick("L", customID(actAccept, p.ID), "B")
	if p, _ = b.store.Post(p.ID); p.InParty("B") || !strings.Contains(last(), "Nepřijato, zbylá místa držíš pro 🟩 Healer: **B** (🟥 DPS)") {
		t.Fatalf("accepted past the places held: %+v, told %s", p, last())
	}
	join("R", customID(actReserveForm, p.ID), "cleric|dps")
	pick("L", customID(actAccept, p.ID), "R")
	p, _ = b.store.Post(p.ID)
	if rita, _ := personOn(p, "R"); !p.InParty("R") || rita.RoleID != "healer" || p.Status != lfg.StatusFull {
		t.Fatalf("Rita isn't healing: %+v", p)
	}
	if got := last(); !strings.Contains(got, "Přijato v roli, kterou parta ještě potřebuje: **R** (🟥 DPS → 🟩 Healer)") {
		t.Errorf("the panel doesn't say Rita switched: %s", got)
	}
}

// Each kind of form goes to its own handler.
func TestReserveFormIDs(t *testing.T) {
	for _, id := range []string{customID(actReserveForm, "abc123"), customID(actRolesForm, "abc123")} {
		if _, postID, ok := parseCustomID(id); !ok || postID != "abc123" || len(id) > 100 {
			t.Errorf("custom ID %q", id)
		}
	}
}
