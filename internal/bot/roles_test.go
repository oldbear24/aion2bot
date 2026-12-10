package bot

import (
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

// The card and the manage panel count the players of each limited role, as
// they show; the join form marks the roles that make a player switch to
// DPS, or a reserve.
func TestRoleLimitsShow(t *testing.T) {
	b := testBot(t)
	p, _ := notePost()
	p.RoleLimits = map[string]int{"tank": 1, "healer": 2}
	for _, l := range i18n.Langs {
		line := l.T("card.roles", "🟦 Tank 1/1 · 🟩 Healer 1/2")
		if card := jsonOf(t, b.postCard(p, "g1", "", l)); !strings.Contains(card, line) {
			t.Errorf("%s card lacks %q:\n%s", l, line, card)
		}
		if panel := jsonOf(t, b.managePanel(p, l)); !strings.Contains(panel, line) || !strings.Contains(panel, customID(actRoles, p.ID)) {
			t.Errorf("%s manage panel lacks the limits:\n%s", l, panel)
		}
	}
	if rally := rally(10, 3); b.roleLimitsLine(rally, i18n.English) != "" ||
		strings.Contains(jsonOf(t, b.managePanel(rally, i18n.English)), customID(actRoles, rally.ID)) {
		t.Error("a rally shows role limits")
	}

	// A Templar or Gladiator tank would play DPS.
	m := b.joinModal(p, lfg.Profile{}, false, false, i18n.English)
	for _, o := range m.Components[0].(discordgo.Label).Component.(modalSelect).Options {
		want := ""
		if strings.HasSuffix(o.Value, "|tank") {
			want = i18n.English.T("join.role_switch", "DPS")
		}
		if o.Description != want {
			t.Errorf("option %s: %q, want %q", o.Value, o.Description, want)
		}
	}
	// With the DPS full too, tanks and DPS would be reserves.
	busy := p
	busy.Accepted = append(slices.Clone(p.Accepted), lfg.Player{UserID: "S", ClassID: "sorcerer", RoleID: "dps"})
	busy.Missing, busy.RoleLimits = 1, map[string]int{"tank": 1, "healer": 2, "dps": 1}
	m = b.joinModal(busy, lfg.Profile{}, false, false, i18n.English)
	for _, o := range m.Components[0].(discordgo.Label).Component.(modalSelect).Options {
		if o.Description != i18n.English.T("join.role_full") {
			t.Errorf("option %s with the DPS full: %q", o.Value, o.Description)
		}
	}
	// Signing up as a reserve, nothing is full.
	m = b.joinModal(p, lfg.Profile{}, false, true, i18n.English)
	for _, o := range m.Components[0].(discordgo.Label).Component.(modalSelect).Options {
		if o.Description != "" {
			t.Errorf("reserve form option %s: %q", o.Value, o.Description)
		}
	}

	// /lfg-find tells a tank they'd play DPS, or be a reserve.
	templar := lfg.Profile{UserID: "X", ClassID: "templar", RoleID: "tank"}
	for post, want := range map[*lfg.Post]string{
		&p:    i18n.English.T("find.option_role_switch", "Tank", "DPS"),
		&busy: i18n.English.T("find.option_role_full", "Tank"),
	} {
		if find := jsonOf(t, b.findPanel([]lfg.Post{*post}, "g1", templar, i18n.English)); !strings.Contains(find, want) {
			t.Errorf("/lfg-find lacks %q:\n%s", want, find)
		}
	}
}

// The role limits form offers no limit, then up to the party's size, and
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
		if sel.Options[0].Value != "0" || sel.Options[0].Label != i18n.Czech.T("roles.no_limit") {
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
	if got := b.roleLimits(values); !maps.Equal(got, map[string]int{"healer": 2, "dps": 7}) {
		t.Errorf("read back %v", got)
	}
	if got := b.roleLimits(map[string][]string{roleLimitID("tank"): {"0"}}); got != nil {
		t.Errorf("no limits read back as %v", got)
	}
	// Without a party size, it offers up to the most players a post misses.
	if opts := b.rolesModal("x", 0, nil, i18n.English).Components[0].(discordgo.Label).Component.(modalSelect).Options; len(opts) != b.game.MaxMissing+2 {
		t.Errorf("%d options without a party size", len(opts))
	}
}

// The /lfg panel takes role limits from its form; /lfg-abyss doesn't ask.
func TestDraftTakesRoleLimits(t *testing.T) {
	f := inviteDiscord()
	b := goneBot(t, f)
	b.drafts = map[string]*draft{}
	b.putDraft("L", draft{LookingFor: []string{config.AnyID}, Missing: 1})
	b.onInteraction(nil, interaction(t, discordgo.InteractionMessageComponent, "L",
		fmt.Sprintf(`{"custom_id":%q,"component_type":2}`, draftID(fieldRoles, false))))
	if got := answers(f); len(got) != 1 || !strings.Contains(got[0], roleLimitID("healer")) {
		t.Fatalf("the form: %q", got)
	}
	b.onInteraction(nil, interaction(t, discordgo.InteractionModalSubmit, "L", fmt.Sprintf(`{"custom_id":%q,"components":[
		{"type":18,"component":{"type":3,"custom_id":%q,"values":["1"]}},
		{"type":18,"component":{"type":3,"custom_id":%q,"values":["0"]}},
		{"type":18,"component":{"type":3,"custom_id":%q,"values":["2"]}}]}`,
		draftID(fieldRoles, false), roleLimitID("tank"), roleLimitID("dps"), roleLimitID("healer"))))
	d, _ := b.getDraft("L", false)
	if !maps.Equal(d.RoleLimits, map[string]int{"tank": 1, "healer": 2}) {
		t.Errorf("draft limits %v", d.RoleLimits)
	}
	if got := answers(f); len(got) != 2 || !strings.Contains(got[1], i18n.Czech.T("draft.roles", "")) {
		t.Errorf("the panel: %q", got)
	}

	abyss := draft{Abyss: true, LookingFor: []string{config.AnyID}}
	if strings.Contains(jsonOf(t, b.draftPanel(abyss, i18n.English)), draftID(fieldRoles, false)) {
		t.Error("the /lfg-abyss panel asks for role limits")
	}
}

// From the card: a player signs up as a reserve, the leader limits the roles,
// a tank past the limit becomes a reserve and can't be accepted.
func TestReserveAndRoleLimitsFlow(t *testing.T) {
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
	join := func(userID, form, choice string) {
		t.Helper()
		b.onInteraction(nil, interaction(t, discordgo.InteractionModalSubmit, userID, fmt.Sprintf(`{"custom_id":%q,"components":[
			{"type":18,"component":{"type":3,"custom_id":"choice","values":[%q]}},
			{"type":18,"component":{"type":4,"custom_id":"gs","value":"3100"}}]}`, form, choice)))
		b.syncWG.Wait()
	}
	limit := func(userID, tanks, dps string) {
		t.Helper()
		b.onInteraction(nil, interaction(t, discordgo.InteractionModalSubmit, userID, fmt.Sprintf(`{"custom_id":%q,"components":[
			{"type":18,"component":{"type":3,"custom_id":%q,"values":[%q]}},
			{"type":18,"component":{"type":3,"custom_id":%q,"values":[%q]}}]}`,
			customID(actRolesForm, p.ID), roleLimitID("tank"), tanks, roleLimitID("dps"), dps)))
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

	// Only the leader limits the roles.
	limit("B", "1", "0")
	if p, _ = b.store.Post(p.ID); p.RoleLimits != nil {
		t.Fatalf("a player set limits: %v", p.RoleLimits)
	}
	click("L", customID(actRoles, p.ID))
	if !strings.Contains(last(), customID(actRolesForm, p.ID)) {
		t.Fatalf("the limits form: %s", last())
	}
	notes := len(notesIn(f, "m1"))
	limit("L", "1", "0")
	if p, _ = b.store.Post(p.ID); !maps.Equal(p.RoleLimits, map[string]int{"tank": 1}) {
		t.Fatalf("limits %v", p.RoleLimits)
	}
	if got := notesIn(f, "m1"); len(got) != notes+1 || !strings.Contains(got[len(got)-1], "Limity rolí") {
		t.Errorf("the threads weren't told: %q", got[notes:])
	}

	// The tanks are full, so Una the Gladiator tank waits for the leader
	// as DPS, and hears so.
	join("U", customID(actJoinForm, p.ID), "gladiator|tank")
	p, _ = b.store.Post(p.ID)
	if len(p.Applicants) != 1 || p.Applicants[0].UserID != "U" || p.Applicants[0].RoleID != "dps" {
		t.Fatalf("Una doesn't wait as DPS: %+v", p)
	}
	if !strings.Contains(last(), "Parta už nemá místo pro 🟦 Tank, takže se přidáváš jako 🟥 DPS") {
		t.Errorf("Una was told %s", last())
	}
	// Rita the Templar signs up as a reserve tank.
	join("R", customID(actReserveForm, p.ID), "templar|tank")
	if p, _ = b.store.Post(p.ID); !p.IsReserve("R") || p.Reserves[1].RoleID != "tank" {
		t.Fatalf("Rita isn't a reserve tank: %+v", p.Reserves)
	}

	// With one DPS allowed, the leader takes Rita, who plays it, but not Bob.
	limit("L", "1", "1")
	b.onInteraction(nil, interaction(t, discordgo.InteractionMessageComponent, "L", fmt.Sprintf(`{"custom_id":%q,"component_type":3,
		"values":["R","B"]}`, customID(actAccept, p.ID))))
	b.syncWG.Wait()
	p, _ = b.store.Post(p.ID)
	if rita, _ := personOn(p, "R"); !p.InParty("R") || rita.RoleID != "dps" || p.InParty("B") || p.Missing != 1 {
		t.Fatalf("accepted past the limits: %+v", p)
	}
	if got := last(); !strings.Contains(got, "Přijato v jiné roli") || !strings.Contains(got, "**R** (🟦 Tank → 🟥 DPS)") ||
		!strings.Contains(got, "Nepřijato") || !strings.Contains(got, "**B**") {
		t.Errorf("the panel doesn't say what happened: %s", got)
	}

	// Gus the Gladiator finds tanks and DPS full: he is a reserve tank, and
	// takes Tom's place once Tom leaves.
	join("G", customID(actJoinForm, p.ID), "gladiator|tank")
	if p, _ = b.store.Post(p.ID); !p.IsReserve("G") {
		t.Fatalf("Gus isn't a reserve: %+v", p)
	}
	if !strings.Contains(last(), "Parta už nemá místo pro 🟦 Tank") {
		t.Errorf("Gus was told %s", last())
	}
	click("T", customID(actLeave, p.ID))
	if p, _ = b.store.Post(p.ID); !p.InParty("G") || p.InParty("T") {
		t.Errorf("Gus didn't move up: %+v", p)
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
