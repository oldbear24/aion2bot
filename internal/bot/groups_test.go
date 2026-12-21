package bot

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/config"
	"aion2bot/internal/i18n"
	"aion2bot/internal/lfg"
)

// raidParty is the party of the lost card, in two groups as a leader might
// have them: the leader and a tank in each.
func raidParty() lfg.Post {
	p := lostParty()
	p.Groups, p.LeaderGroup = 2, 2
	groups := map[string]int{"101": 1, "102": 2, "103": 1, "104": 1, "105": 2, "106": 2, "107": 1, "108": 2}
	for n := range p.Accepted {
		p.Accepted[n].Group = groups[p.Accepted[n].UserID]
	}
	return p
}

// groupedRoster is the part of a roster from the first group on, and the
// groups' headings in it.
func groupedRoster(t *testing.T, comps []discordgo.MessageComponent) (string, []string) {
	t.Helper()
	all := strings.Join(texts(comps...), "\n")
	var headings []string
	for _, line := range strings.Split(all, "\n") {
		if cardGroup.MatchString(line) {
			headings = append(headings, line)
		}
	}
	return all, headings
}

func TestTheCardShowsTheGroups(t *testing.T) {
	b := testBot(t)
	p := raidParty()
	for _, l := range i18n.Langs {
		card, headings := groupedRoster(t, b.postCard(p, "g1", "", l))
		want := []string{l.T("roster.group", 1, 4, 5), l.T("roster.group", 2, 5, 5)}
		if !slices.Equal(headings, want) {
			t.Fatalf("%s headings %q, want %q", l, headings, want)
		}
		// Each group lists its own, by role: the tank first.
		one, two := strings.Index(card, want[0]), strings.Index(card, want[1])
		// A player shows linked on their own server, and by name elsewhere.
		lineOf := func(pl lfg.Player) int {
			return max(strings.Index(card, "<@"+pl.UserID+">"), strings.Index(card, "**"+pl.Name+"**"))
		}
		for _, pl := range p.Party() {
			at, in := lineOf(pl), 1
			if at > two {
				in = 2
			}
			if at < one || in != pl.Group {
				t.Errorf("%s: %s isn't in group %d:\n%s", l, pl.Name, pl.Group, card)
			}
		}
		if lineOf(p.Accepted[1]) > lineOf(p.Leader()) {
			t.Errorf("%s: group 2 isn't by role, the tank first:\n%s", l, card)
		}
	}

	// A group with more than a party in the game takes is marked.
	over := p
	over.LeaderGroup = 1
	if _, headings := groupedRoster(t, b.postCard(over, "g1", "", i18n.English)); headings[0] != i18n.English.T("roster.group", 1, 5, 5) ||
		strings.Contains(headings[0], "⚠️") {
		t.Errorf("a full group: %q", headings)
	}
	over.Accepted[1].Group = 1
	if _, headings := groupedRoster(t, b.postCard(over, "g1", "", i18n.English)); !strings.HasSuffix(headings[0], " · 6/5 ⚠️") {
		t.Errorf("a group over the limit: %q", headings)
	}

	// Players who aren't in a group yet show where they'll go; a post without
	// groups has none.
	fresh := lostParty()
	fresh.Groups = 2
	if _, headings := groupedRoster(t, b.postCard(fresh, "g1", "", i18n.English)); len(headings) != 2 {
		t.Errorf("a party not placed yet: %q", headings)
	}
	if _, headings := groupedRoster(t, b.postCard(lostParty(), "g1", "", i18n.English)); len(headings) != 0 {
		t.Errorf("a post without groups shows %q", headings)
	}
}

// A card with groups reads back with everyone in their group.
func TestCardsReadBackWithGroups(t *testing.T) {
	shared := goneBot(t, &fakeDiscord{})
	for _, l := range i18n.Langs {
		for _, icons := range []bool{false, true} {
			b := testBot(t)
			b.s, b.store = shared.s, shared.store
			if icons {
				productionIcons(b)
			}
			p := raidParty()
			r, ok := b.readCard(sentCard(t, b, p, "g1", "", l), p.ID)
			if !ok {
				t.Fatal("card not read")
			}
			named := map[string]string{}
			for _, pl := range p.People() {
				named[pl.Name] = pl.UserID
			}
			if r.leader.UserID == "" {
				r.leader.UserID = named[r.leader.Name]
			}
			for n := range r.post.Accepted {
				if r.post.Accepted[n].UserID == "" {
					r.post.Accepted[n].UserID = named[r.post.Accepted[n].Name]
				}
			}
			got, _ := b.restoredPost(r, "1234567890", "g1", time.Now())
			if got.Groups != 2 || got.LeaderGroup != 2 || r.shown != 9 {
				t.Errorf("%s icons=%v: %d groups, leader in %d, %d shown", l, icons, got.Groups, got.LeaderGroup, r.shown)
			}
			for _, pl := range got.Accepted {
				want := p.Accepted[slices.IndexFunc(p.Accepted, func(x lfg.Player) bool { return x.UserID == pl.UserID })]
				if pl.Group != want.Group {
					t.Errorf("%s icons=%v: %s in group %d, want %d", l, icons, pl.Name, pl.Group, want.Group)
				}
			}
		}
	}
}

func TestGroupsPanel(t *testing.T) {
	b := testBot(t)
	p := raidParty()
	l := i18n.English
	panel := b.groupsPanel(p, "", l)
	ids := selectIDs(t, panel)
	if !slices.Equal(ids, []string{customID(actGroupTo, p.ID+":1"), customID(actGroupTo, p.ID+":2")}) {
		t.Fatalf("menus %v", ids)
	}
	// Each menu offers the players in the other group, the leader too.
	opts := selectOptions(t, panel, customID(actGroupTo, p.ID+":1"))
	var values []string
	for _, o := range opts {
		values = append(values, o.Value)
		if !strings.HasPrefix(o.Description, l.T("groups.in", 2)+" · ") {
			t.Errorf("option %+v doesn't say the group", o)
		}
	}
	slices.Sort(values)
	if !slices.Equal(values, []string{lostLeader, "102", "105", "106", "108"}) {
		t.Errorf("group 1 offers %v", values)
	}
	if _, buttons := noteParts(t, panel); !slices.Equal(buttons, []string{customID(actRegroup, p.ID), customID(actPanel, p.ID)}) {
		t.Errorf("buttons %v", buttons)
	}

	// The manage panel opens it only on a post with groups.
	if _, buttons := noteParts(t, b.managePanel(p, l)); !slices.Contains(buttons, customID(actGroups, p.ID)) {
		t.Errorf("no groups button: %v", buttons)
	}
	if _, buttons := noteParts(t, b.managePanel(lostParty(), l)); slices.Contains(buttons, customID(actGroups, p.ID)) {
		t.Errorf("a groups button on a post without groups: %v", buttons)
	}
	// An ended post shows its groups, with nothing to change.
	ended := p
	ended.Close(lfg.StatusClosed, time.Now())
	if ids := selectIDs(t, b.groupsPanel(ended, "", l)); len(ids) != 0 {
		t.Errorf("an ended post's groups panel has menus %v", ids)
	}
}

func TestGroupsFitDiscordLimits(t *testing.T) {
	b := iconBot(t)
	for _, groups := range []int{2, config.MaxGroups} {
		for _, l := range i18n.Langs {
			p := busyPost(b)
			p.RoleNeeds = map[string]int{"tank": 9, "healer": 9, "dps": 9}
			p.Groups = groups
			p.PlaceGroups()
			long := strings.Repeat("W", 32)
			var names []string
			for range 10 {
				names = append(names, "**"+long+"**")
			}
			done := l.T("groups.moved", 1, strings.Join(names, ", ")) + "\n" + l.T("groups.over", 1, l.N(10, "n.player"), 5)
			for name, panel := range map[string][]discordgo.MessageComponent{
				"card":   b.postCard(p, "g1", "999", l),
				"manage": {b.managePanel(p, l)},
				"groups": {b.groupsPanel(p, done, l)},
			} {
				count, textLen := measure(t, panel...)
				if count > maxComponents || textLen > maxTextLength {
					t.Errorf("%s %s with %d groups: %d components, %d characters", l, name, groups, count, textLen)
				}
				checkSelects(t, panel...)
			}
		}
	}
}

// The leader moves players between the groups, and splits the party afresh;
// nobody else can.
func TestLeaderMovesPlayersBetweenGroups(t *testing.T) {
	t.Parallel()
	f := &fakeDiscord{}
	b := goneBot(t, f)
	p := raidParty()
	p.CreatedAt, p.ExpiresAt = time.Now(), time.Now().Add(time.Hour)
	p, err := b.store.CreatePost(p, 5)
	if err != nil {
		t.Fatal(err)
	}
	moveTo := func(userID string, group int, players ...string) {
		values := `"` + strings.Join(players, `","`) + `"`
		b.onInteraction(nil, interaction(t, discordgo.InteractionMessageComponent, userID, fmt.Sprintf(`{"custom_id":%q,"component_type":3,
			"values":[%s]}`, customID(actGroupTo, p.ID+":"+fmt.Sprint(group)), values)))
		b.syncWG.Wait()
	}
	groupOf := func(userID string) int {
		p, _ := b.store.Post(p.ID)
		for _, pl := range p.Party() {
			if pl.UserID == userID {
				return pl.Group
			}
		}
		return -1
	}

	// Swapping players takes two moves; in between, a group is over.
	moveTo(lostLeader, 1, "102", "105")
	if groupOf("102") != 1 || groupOf("105") != 1 || !strings.Contains(lastAnswer(f), "Truplik") ||
		!strings.Contains(lastAnswer(f), i18n.Czech.T("groups.over", 1, i18n.Czech.N(6, "n.player"), 5)) {
		t.Errorf("Truplik in group %d; the panel says:\n%s", groupOf("102"), lastAnswer(f))
	}
	moveTo(lostLeader, 2, "101", lostLeader)
	if groupOf("101") != 2 || groupOf(lostLeader) != 2 {
		t.Errorf("Tomixus in group %d, the leader in %d", groupOf("101"), groupOf(lostLeader))
	}
	moveTo(lostLeader, 2, "101")
	if !strings.Contains(lastAnswer(f), i18n.Czech.T("groups.stayed", 2)) {
		t.Errorf("moving nobody says:\n%s", lastAnswer(f))
	}

	// Only the leader moves players.
	moveTo("101", 1, "101")
	if groupOf("101") != 2 {
		t.Error("a party member moved themselves")
	}

	b.onInteraction(nil, interaction(t, discordgo.InteractionMessageComponent, lostLeader,
		fmt.Sprintf(`{"custom_id":%q,"component_type":2}`, customID(actRegroup, p.ID))))
	b.syncWG.Wait()
	p, _ = b.store.Post(p.ID)
	for g := 1; g <= 2; g++ {
		tanks, healers := 0, 0
		for _, pl := range p.Group(g) {
			switch pl.RoleID {
			case "tank":
				tanks++
			case "healer":
				healers++
			}
		}
		if tanks != 1 || healers != 1 {
			t.Errorf("after splitting by role, group %d has %d tanks and %d healers", g, tanks, healers)
		}
	}
	if !strings.Contains(lastAnswer(f), i18n.Czech.T("groups.balanced")) {
		t.Errorf("splitting says:\n%s", lastAnswer(f))
	}
}

// Open posts take the groups game.json has for their dungeon when the bot
// starts.
func TestGroupsFollowGameJSON(t *testing.T) {
	b := goneBot(t, &fakeDiscord{})
	old := lostParty()
	old.CreatedAt = time.Now()
	old, _ = b.store.CreatePost(old, 5)
	krao, _ := notePost()
	krao.Groups, krao.ExpiresAt = 2, time.Now().Add(time.Hour)
	krao, _ = b.store.CreatePost(krao, 5)

	b.syncGroups()
	if old, _ = b.store.Post(old.ID); old.Groups != 2 || len(old.Group(1))+len(old.Group(2)) != 9 {
		t.Errorf("Ludra: %d groups, %+v", old.Groups, old.Party())
	}
	if krao, _ = b.store.Post(krao.ID); krao.Groups != 0 || krao.LeaderGroup != 0 {
		t.Errorf("Krao Cave: %d groups, leader in %d", krao.Groups, krao.LeaderGroup)
	}
}
