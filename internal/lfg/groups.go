package lfg

import (
	"cmp"
	"slices"
)

// A party that splits into groups in the game, like the two parties of a
// raid, has its members in them: each in one, counted from one. Players get
// a group as they get into the party, the one that needs their role most,
// and the leader moves them between the groups.

// seat is a party member's place in the groups: the leader's or an
// accepted player's group, and the role they play.
type seat struct {
	group *int
	role  string
}

// seats are the places of the leader and the accepted players, in the
// party's order.
func (p *Post) seats() []seat {
	out := []seat{{&p.LeaderGroup, p.LeaderRole}}
	for i := range p.Accepted {
		out = append(out, seat{&p.Accepted[i].Group, p.Accepted[i].RoleID})
	}
	return out
}

// PlaceGroups puts every party member who isn't in one of the post's groups
// into one, and takes everyone else out of them: the players waiting, the
// reserves, and the whole party of a post without groups. Party members
// already in a group stay there. The store does this whenever it saves a
// post, so players get a group as they get into the party.
func (p *Post) PlaceGroups() {
	for _, list := range [][]Player{p.Applicants, p.Reserves} {
		for i := range list {
			list[i].Group = 0
		}
	}
	seats := p.seats()
	for _, s := range seats {
		if *s.group < 1 || *s.group > p.Groups {
			*s.group = 0
		}
	}
	p.fillGroups(seats)
}

// Regroup splits the party into its groups afresh, as evenly by role as it
// goes: the leader first, then the players of the rarest roles, so that
// each group gets its share of the tanks and healers.
func (p *Post) Regroup() error {
	switch {
	case !p.Active():
		return ErrNotOpen
	case p.Groups <= 0:
		return ErrNoGroups
	}
	seats := p.seats()
	often := map[string]int{}
	for _, s := range seats {
		*s.group = 0
		often[s.role]++
	}
	slices.SortStableFunc(seats[1:], func(a, b seat) int { return cmp.Compare(often[a.role], often[b.role]) })
	p.fillGroups(seats)
	return nil
}

// fillGroups puts the seats without a group into one, in the order given:
// a group with room that has the fewest players of their role, then the
// fewest players, then the first. Each group has room for its share of the
// party, counting the places it misses yet.
func (p *Post) fillGroups(seats []seat) {
	if p.Groups <= 0 {
		return
	}
	room := (len(seats) + max(0, p.Missing) + p.Groups - 1) / p.Groups
	players := make([]int, p.Groups+1)
	ofRole := make([]map[string]int, p.Groups+1)
	for g := range ofRole {
		ofRole[g] = map[string]int{}
	}
	for _, s := range seats {
		players[*s.group]++
		ofRole[*s.group][s.role]++
	}
	// A group is full once it has its share of the party.
	full := func(g int) int {
		if players[g] >= room {
			return 1
		}
		return 0
	}
	for _, s := range seats {
		if *s.group != 0 {
			continue
		}
		best := 1
		for g := 2; g <= p.Groups; g++ {
			if cmp.Or(cmp.Compare(full(g), full(best)), cmp.Compare(ofRole[g][s.role], ofRole[best][s.role]),
				cmp.Compare(players[g], players[best])) < 0 {
				best = g
			}
		}
		*s.group = best
		players[best]++
		ofRole[best][s.role]++
	}
}

// MoveToGroup puts party members, the leader too, into one of the party's
// groups, and returns those who weren't in it yet. A group may hold more
// players than its share of the party for a while, as the leader swaps
// two players one by one.
func (p *Post) MoveToGroup(userIDs []string, group int) ([]Player, error) {
	switch {
	case !p.Active():
		return nil, ErrNotOpen
	case p.Groups <= 0 || group < 1 || group > p.Groups:
		return nil, ErrNoGroups
	}
	var moved []Player
	for _, id := range userIDs {
		if id == p.LeaderID && p.LeaderGroup != group {
			p.LeaderGroup = group
			moved = append(moved, p.Leader())
		} else if i := indexOf(p.Accepted, id); i >= 0 && p.Accepted[i].Group != group {
			p.Accepted[i].Group = group
			moved = append(moved, p.Accepted[i])
		}
	}
	return moved, nil
}

// Group lists the party members in a group, in the party's order.
func (p *Post) Group(n int) []Player {
	return slices.DeleteFunc(p.Party(), func(pl Player) bool { return pl.Group != n })
}
