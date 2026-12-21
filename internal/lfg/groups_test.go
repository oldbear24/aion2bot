package lfg

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// raid is an open post for a party of ten in two groups of five, led by a
// DPS.
func raid() Post {
	p := newPost(9)
	p.LeaderName, p.LeaderRole, p.Groups = "Lea", "dps", 2
	return p
}

// groupRoles is "tank dps healer" and so on for each group, for messages.
func groupRoles(p Post) string {
	var out string
	for g := 1; g <= p.Groups; g++ {
		out += fmt.Sprintf("[group %d:", g)
		for _, pl := range p.Group(g) {
			out += " " + pl.UserID + "/" + pl.RoleID
		}
		out += "] "
	}
	return out
}

func countRole(players []Player, role string) int {
	n := 0
	for _, pl := range players {
		if pl.RoleID == role {
			n++
		}
	}
	return n
}

// Players get a group as they get into the party, the one that needs their
// role most, and the groups never take more than their share of the party.
func TestPlayersGetTheGroupThatNeedsTheirRole(t *testing.T) {
	roles := []string{"tank", "tank", "healer", "healer", "dps", "dps", "dps", "dps", "dps"}
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 200 {
		p := raid()
		r.Shuffle(len(roles), func(i, j int) { roles[i], roles[j] = roles[j], roles[i] })
		for n, role := range roles {
			id := fmt.Sprintf("p%d", n)
			if err := p.AddApplicant(Player{UserID: id, RoleID: role}, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Accept([]string{id}, nil); err != nil {
				t.Fatal(err)
			}
			p.PlaceGroups()
		}
		for g := 1; g <= 2; g++ {
			group := p.Group(g)
			if len(group) != 5 || countRole(group, "tank") != 1 || countRole(group, "healer") != 1 {
				t.Fatalf("round %d, joined as %v: %s", round, roles, groupRoles(p))
			}
		}
	}
}

func TestOnlyThePartyIsInGroups(t *testing.T) {
	p := raid()
	p.Missing = 1
	p.AddApplicant(Player{UserID: "a", RoleID: "tank", Group: 2}, nil)
	p.AddReserve(Player{UserID: "b", RoleID: "tank", Group: 1}, nil)
	p.PlaceGroups()
	if p.LeaderGroup != 1 || p.Applicants[0].Group != 0 || p.Reserves[0].Group != 0 {
		t.Fatalf("leader in %d, waiting %+v, reserves %+v", p.LeaderGroup, p.Applicants, p.Reserves)
	}

	// The party of a post without groups is in none, and a group the post
	// no longer has counts as none.
	p.Accept([]string{"a"}, nil)
	p.Accepted[0].Group = 7
	p.PlaceGroups()
	if p.Accepted[0].Group != 2 {
		t.Errorf("a player in a group the post doesn't have went to %d", p.Accepted[0].Group)
	}
	p.Groups = 0
	p.PlaceGroups()
	if p.LeaderGroup != 0 || p.Accepted[0].Group != 0 {
		t.Errorf("a post without groups has the leader in %d, %+v", p.LeaderGroup, p.Accepted)
	}
}

func TestMoveToGroup(t *testing.T) {
	p := raid()
	for _, id := range []string{"a", "b", "c", "d"} {
		p.AddApplicant(Player{UserID: id, RoleID: "dps"}, nil)
	}
	p.Accept([]string{"a", "b", "c", "d"}, nil)
	p.PlaceGroups()
	before := p.Clone()

	// Moving players to the group they're in moves nobody; anyone not in the
	// party is left out.
	in1 := p.Group(1)
	moved, err := p.MoveToGroup([]string{in1[0].UserID, "nobody"}, 1)
	if err != nil || len(moved) != 0 {
		t.Fatalf("moved %v, %v", moved, err)
	}
	// A group can hold more than its share for a while, as the leader swaps
	// players one by one.
	moved, err = p.MoveToGroup([]string{"leader", "a", "b", "c", "d"}, 2)
	if err != nil || len(p.Group(2)) != 5 || len(p.Group(1)) != 0 || p.LeaderGroup != 2 {
		t.Fatalf("after moving everyone to 2: %s, moved %v, %v", groupRoles(p), moved, err)
	}
	if slices.ContainsFunc(moved, func(pl Player) bool { return before.Group(2)[0].UserID == pl.UserID }) ||
		len(moved) != len(before.Group(1)) || moved[0].UserID != "leader" || moved[0].Group != 2 {
		t.Errorf("moved %+v, from %s", moved, groupRoles(before))
	}
	// The store places only those without a group: the leader's moves stay.
	p.PlaceGroups()
	if len(p.Group(2)) != 5 {
		t.Errorf("placing undid the moves: %s", groupRoles(p))
	}

	for _, group := range []int{0, 3} {
		if _, err := p.MoveToGroup([]string{"a"}, group); !errors.Is(err, ErrNoGroups) {
			t.Errorf("move to group %d: %v", group, err)
		}
	}
	plain := newPost(2)
	if _, err := plain.MoveToGroup([]string{"leader"}, 1); !errors.Is(err, ErrNoGroups) {
		t.Errorf("move on a post without groups: %v", err)
	}
	p.Close(StatusClosed, time.Now())
	if _, err := p.MoveToGroup([]string{"a"}, 1); !errors.Is(err, ErrNotOpen) {
		t.Errorf("move on a closed post: %v", err)
	}
}

func TestRegroupSpreadsTheRoles(t *testing.T) {
	p := raid()
	roles := []string{"tank", "tank", "healer", "healer", "dps", "dps", "dps", "dps", "dps"}
	for n, role := range roles {
		id := fmt.Sprintf("p%d", n)
		p.AddApplicant(Player{UserID: id, RoleID: role}, nil)
		p.Accept([]string{id}, nil)
	}
	p.PlaceGroups()
	// Everyone in one group, as a leader might leave it mid-swap.
	var all []string
	for _, pl := range p.Party() {
		all = append(all, pl.UserID)
	}
	p.MoveToGroup(all, 2)

	if err := p.Regroup(); err != nil {
		t.Fatal(err)
	}
	if p.LeaderGroup != 1 {
		t.Errorf("the leader went to group %d", p.LeaderGroup)
	}
	for g := 1; g <= 2; g++ {
		group := p.Group(g)
		if len(group) != 5 || countRole(group, "tank") != 1 || countRole(group, "healer") != 1 {
			t.Fatalf("after regrouping: %s", groupRoles(p))
		}
	}
	// The order the players were accepted in stays.
	for n, pl := range p.Accepted {
		if pl.UserID != fmt.Sprintf("p%d", n) {
			t.Fatalf("regrouping reordered the party: %+v", p.Accepted)
		}
	}

	plain := newPost(2)
	if err := plain.Regroup(); !errors.Is(err, ErrNoGroups) {
		t.Errorf("regroup a post without groups: %v", err)
	}
}

// A reserve who moves up takes the group of the player who left, and a
// handover keeps everyone in their group.
func TestGroupsFollowTheParty(t *testing.T) {
	p := raid()
	p.Missing = 2
	p.AddApplicant(Player{UserID: "a", RoleID: "tank"}, nil)
	p.AddApplicant(Player{UserID: "b", RoleID: "healer"}, nil)
	p.Accept([]string{"a", "b"}, nil)
	p.AddApplicant(Player{UserID: "c", RoleID: "tank"}, nil)
	p.PlaceGroups()
	// The tank's group is the healer's, and the leader's.
	p.MoveToGroup([]string{"a"}, 1)

	r, _ := p.Remove("a")
	if r.Promoted == nil || r.Promoted.Group != 1 || p.Accepted[len(p.Accepted)-1].Group != 1 {
		t.Fatalf("removal %+v, party %+v", r, p.Accepted)
	}

	p.MoveToGroup([]string{"b"}, 2)
	if _, err := p.HandOver("b", true); err != nil {
		t.Fatal(err)
	}
	old := p.Accepted[slices.IndexFunc(p.Accepted, func(pl Player) bool { return pl.UserID == "leader" })]
	if p.LeaderID != "b" || p.LeaderGroup != 2 || old.Group != 1 {
		t.Errorf("after the handover the leader is in group %d, the old leader in %d", p.LeaderGroup, old.Group)
	}

	c := p.Copy(CopyParty, time.Now().Add(time.Hour), "", time.Hour, time.Now(), nil)
	if c.Groups != 2 || c.LeaderGroup != p.LeaderGroup || !slices.Equal(c.Accepted, p.Accepted) {
		t.Errorf("the copy's groups: %d, leader in %d, %+v", c.Groups, c.LeaderGroup, c.Accepted)
	}
}

func TestGroupsAreStored(t *testing.T) {
	s, _ := openTestStore(t)
	p, err := s.CreatePost(raid(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if p.LeaderGroup != 1 {
		t.Errorf("a new post has its leader in group %d", p.LeaderGroup)
	}
	p, err = s.UpdatePost(p.ID, func(p *Post) error {
		for _, pl := range []Player{{UserID: "a", RoleID: "dps"}, {UserID: "b", RoleID: "tank"}, {UserID: "c", RoleID: "dps"}} {
			if err := p.AddApplicant(pl, nil); err != nil {
				return err
			}
		}
		_, err := p.Accept([]string{"a", "b"}, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// What the store returns has the groups it saved.
	if p.Accepted[0].Group != 2 || p.Accepted[1].Group != 1 || p.Applicants[0].Group != 0 {
		t.Fatalf("after accepting: %s, waiting %+v", groupRoles(p), p.Applicants)
	}
	p, err = s.UpdatePost(p.ID, func(p *Post) error {
		_, err := p.MoveToGroup([]string{"leader", "b"}, 2)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Post(p.ID)
	if got.Groups != 2 || got.LeaderGroup != 2 || len(got.Group(2)) != 3 || len(got.Group(1)) != 0 {
		t.Errorf("stored groups: %d, %s", got.Groups, groupRoles(got))
	}
}
