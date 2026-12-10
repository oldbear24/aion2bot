package lfg

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestLoadPostTellsGoneFromUnreadable(t *testing.T) {
	s, _ := openTestStore(t)
	p, err := s.CreatePost(newPost(1), 2)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.LoadPost(p.ID); err != nil || got.ID != p.ID {
		t.Errorf("stored post: %+v, %v", got, err)
	}
	if _, err := s.LoadPost("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing post: %v", err)
	}
	if _, ok := s.Post("nope"); ok {
		t.Error("Post found a missing post")
	}
	s.Close()
	if _, err := s.LoadPost(p.ID); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("a closed database says %v, not that it can't read", err)
	}
	if _, ok := s.Post(p.ID); ok {
		t.Error("Post read from a closed database")
	}
}

func TestRestorePost(t *testing.T) {
	s, _ := openTestStore(t)
	card := MessageRef{GuildID: "g1", ChannelID: "c1", MessageID: "m1", PingRoleID: "r1"}
	lost := newPost(1)
	lost.ID = "lost01"
	lost.Accepted = []Player{{UserID: "a", Name: "Ann", ClassID: "cleric", RoleID: "healer", GuildID: "g1"}}

	got, ended, err := s.RestorePost(lost, card, 2)
	if err != nil || ended {
		t.Fatalf("a post that never ended: ended %v, %v", ended, err)
	}
	if got.ID != "lost01" || len(got.Accepted) != 1 || len(got.Messages) != 1 || got.Messages[0] != card {
		t.Errorf("stored post: %+v", got)
	}
	if stored, ok := s.Post("lost01"); !ok || stored.Messages[0].PingRoleID != "r1" {
		t.Errorf("post not stored: %+v", stored)
	}

	// It can't overwrite a post that exists.
	if _, _, err := s.RestorePost(lost, card, 2); !errors.Is(err, ErrStillOpen) {
		t.Errorf("post that exists: %v", err)
	}

	// The leader's open posts count, as for any new post.
	other := lost
	other.ID = "lost02"
	if _, _, err := s.RestorePost(other, MessageRef{GuildID: "g1", ChannelID: "c1", MessageID: "m2"}, 1); !errors.Is(err, ErrTooManyPosts) {
		t.Errorf("one post too many: %v", err)
	}

	// A post that ended was counted as a run, and no longer is once it's back.
	if _, err := s.UpdatePost("lost01", func(p *Post) error { return p.Close(StatusClosed, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Runs([]string{lost.GuildID}, time.Time{})); n != 1 {
		t.Fatalf("%d runs before", n)
	}
	s.DeletePost("lost01")
	if _, ended, err := s.RestorePost(lost, card, 2); err != nil || !ended {
		t.Errorf("a post that ended: ended %v, %v", ended, err)
	}
	if runs := s.Runs([]string{lost.GuildID}, time.Time{}); len(runs) != 1 || runs[0].Status != StatusOpen {
		t.Errorf("runs after: %+v", runs)
	}
}

func TestStorePostsRoundTrip(t *testing.T) {
	s, path := openTestStore(t)
	if err := s.SetGuild(GuildConfig{GuildID: "g1", GuildName: "One", ChannelID: "c1"}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	p := newPost(3)
	p.LookingFor = []string{"tank", "cleric"}
	p.ExpiresAt = now.Add(time.Hour)
	p.StartAt = time.Date(2026, 11, 1, 19, 30, 0, 0, time.UTC)
	p, err := s.CreatePost(p, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePost(newPost(1), 2); err != nil {
		t.Fatalf("second post is within the limit: %v", err)
	}
	if _, err := s.CreatePost(newPost(1), 2); !errors.Is(err, ErrTooManyPosts) {
		t.Fatalf("third post over the limit of 2: got %v", err)
	}

	// A failed update must not leave a half-applied change behind.
	_, err = s.UpdatePost(p.ID, func(p *Post) error {
		p.Missing = 99
		return ErrNotOpen
	})
	if got, _ := s.Post(p.ID); !errors.Is(err, ErrNotOpen) || got.Missing != 3 {
		t.Fatalf("rolled back update: err %v missing %d", err, got.Missing)
	}

	// Players keep their order, their state and their characters.
	p, err = s.UpdatePost(p.ID, func(p *Post) error {
		p.LeaderChar, p.LeaderClass, p.LeaderRole, p.LeaderGS = "Lea", "templar", "tank", 3100
		for _, id := range []string{"a", "b", "c"} {
			if err := p.AddApplicant(Player{UserID: id, ClassID: "cleric", RoleID: "healer", GS: 3000, GuildID: "g1", Char: "Char" + id}, nil); err != nil {
				return err
			}
		}
		_, err := p.Accept([]string{"b"}, nil)
		p.MarkPinged("b")
		p.AdjustMissing(-2, 9)
		return errors.Join(err, p.AddApplicant(Player{UserID: "d", ClassID: "ranger", RoleID: "dps"}, nil))
	})
	if err != nil {
		t.Fatal(err)
	}

	s.AddMessages(p.ID, []MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m1"}})
	// The thread under the card has the card's ID.
	s.SetThread(p.ID, "m1")
	s.AddReply(p.ID, MessageRef{GuildID: "g1", ChannelID: "m1", MessageID: "r1"})
	s.SetThread(p.ID, "r1")
	s.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, ok := reopened.Post(p.ID)
	switch {
	case !ok:
		t.Fatal("post lost after reopening")
	case len(got.Messages) != 1:
		t.Fatalf("replies must not count as copies of the card: %v", got.Messages)
	case !got.Messages[0].Thread:
		t.Fatalf("the card's thread was lost: %+v", got.Messages[0])
	case len(got.Accepted) != 1 || got.Accepted[0].UserID != "b" || got.Missing != 0:
		t.Fatalf("accepted %v missing %d", got.Accepted, got.Missing)
	case len(got.Applicants) != 2 || got.Applicants[0].UserID != "a" || got.Applicants[1].GS != 3000 || got.Applicants[1].Char != "Charc":
		t.Fatalf("applicants %v", got.Applicants)
	case len(got.Reserves) != 1 || got.Reserves[0].UserID != "d":
		t.Fatalf("reserves %v", got.Reserves)
	case got.LeaderChar != "Lea" || got.FilledAt.UnixMilli() != p.FilledAt.UnixMilli() || got.FilledAt.IsZero():
		t.Fatalf("leader character %q, filled %v", got.LeaderChar, got.FilledAt)
	case got.Leader() != (Player{UserID: p.LeaderID, Name: p.LeaderName, ClassID: "templar", RoleID: "tank", GS: 3100,
		GuildID: p.GuildID, GuildName: p.GuildName, Char: "Lea"}):
		t.Fatalf("leader %+v", got.Leader())
	case !slices.Equal(got.LookingFor, []string{"tank", "cleric"}) || !slices.Equal(got.Pinged, []string{"b"}):
		t.Fatalf("looking for %v, pinged %v", got.LookingFor, got.Pinged)
	case !got.StartAt.Equal(p.StartAt):
		t.Fatalf("start %v, want %v", got.StartAt, p.StartAt)
	case got.Revision != p.Revision:
		t.Fatalf("revision %d, want %d", got.Revision, p.Revision)
	}

	for _, m := range reopened.AllMessages(p.ID) {
		if m.Thread != (m.MessageID == "m1") {
			t.Errorf("only the card has a thread: %+v", m)
		}
	}
}

func TestThreadsRelaysAndWebhooks(t *testing.T) {
	s, _ := openTestStore(t)
	p, err := s.CreatePost(newPost(2), 5)
	if err != nil {
		t.Fatal(err)
	}
	s.AddMessages(p.ID, []MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m1"}, {GuildID: "g2", ChannelID: "c2", MessageID: "m2"}})
	s.AddReply(p.ID, MessageRef{GuildID: "g1", ChannelID: "m1", MessageID: "r1"})

	// A thread has its card's ID; replies and unknown channels aren't posts.
	if got, ok := s.PostByThread("m2"); !ok || got.ID != p.ID {
		t.Fatalf("thread m2: ok %v post %q", ok, got.ID)
	}
	if _, ok := s.PostByThread("r1"); ok {
		t.Fatal("a reply is not a card")
	}
	if _, ok := s.PostByThread("elsewhere"); ok {
		t.Fatal("unknown channel found a post")
	}

	hook := Webhook{ID: "w2", Token: "secret"}
	src := Relayed{PostID: p.ID, GuildID: "g1", ChannelID: "m1", MessageID: "src", AuthorID: "u1", Author: "Pepa"}
	s.AddRelays(src, []Relay{{GuildID: "g2", ChannelID: "m2", MessageID: "copy2", Webhook: hook, Quote: "-# ↪ quote"},
		{GuildID: "g3", ChannelID: "m3", MessageID: "copy3"}})
	got := s.Relays("src")
	slices.SortFunc(got, func(a, b Relay) int { return strings.Compare(a.MessageID, b.MessageID) })
	if len(got) != 2 || got[0].Webhook != hook || got[0].Quote != "-# ↪ quote" || got[0].GuildID != "g2" ||
		got[1].Webhook != (Webhook{}) || got[1].ChannelID != "m3" {
		t.Fatalf("relays %+v", got)
	}

	// The message and its copies are found from any of them.
	for _, id := range []string{"src", "copy2", "copy3"} {
		gotSrc, copies, ok := s.RelayGroup(id)
		if !ok || gotSrc != src || len(copies) != 2 {
			t.Fatalf("group of %s: ok %v, %+v, %d copies", id, ok, gotSrc, len(copies))
		}
	}
	if _, _, ok := s.RelayGroup("m1"); ok {
		t.Fatal("a message never relayed has a group")
	}

	// Reactions are kept per message, emoji and user, for the whole group.
	s.AddReaction(src, Reaction{MessageID: "src", Emoji: "👍", UserID: "u2"})
	s.AddReaction(src, Reaction{MessageID: "src", Emoji: "👍", UserID: "u2"})
	s.AddReaction(src, Reaction{MessageID: "copy2", Emoji: "👍", UserID: "bot"})
	s.AddReaction(src, Reaction{MessageID: "copy3", Emoji: "lfg:1", UserID: "u3"})
	if got := s.Reactions("src", "👍"); len(got) != 2 || got[0].MessageID != "copy2" || got[1].UserID != "u2" {
		t.Fatalf("reactions with 👍: %+v", got)
	}
	if got := s.Reactions("src", ""); len(got) != 3 {
		t.Fatalf("all reactions: %+v", got)
	}
	s.RemoveReaction(Reaction{MessageID: "src", Emoji: "👍", UserID: "u2"})
	s.ForgetReactions("src", "lfg:1")
	if got := s.Reactions("src", ""); len(got) != 1 || got[0].UserID != "bot" {
		t.Fatalf("reactions left: %+v", got)
	}

	s.RemoveRelays("src")
	if got := s.Relays("src"); len(got) != 0 {
		t.Fatalf("relays left after removing: %+v", got)
	}
	if got := s.Reactions("src", ""); len(got) != 0 {
		t.Fatalf("reactions left after removing: %+v", got)
	}

	// Relays go with their post.
	src.MessageID = "src2"
	s.AddRelays(src, []Relay{{ChannelID: "m2", MessageID: "copy4"}})
	s.AddReaction(src, Reaction{MessageID: "copy4", Emoji: "👍", UserID: "u2"})
	s.DeletePost(p.ID)
	if got := s.Relays("src2"); len(got) != 0 {
		t.Fatalf("relays outlived their post: %+v", got)
	}
	if got := s.Reactions("src2", ""); len(got) != 0 {
		t.Fatalf("reactions outlived their post: %+v", got)
	}

	if _, ok := s.Webhook("c1"); ok {
		t.Fatal("no webhook was set")
	}
	s.SetWebhook("c1", hook)
	if w, ok := s.Webhook("c1"); !ok || w != hook {
		t.Fatalf("webhook %+v ok %v", w, ok)
	}
	s.RemoveWebhook("c1")
	if _, ok := s.Webhook("c1"); ok {
		t.Fatal("webhook left after removing")
	}
}

func TestExpireAndDeleteEnded(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	p := newPost(3)
	p.ExpiresAt = now.Add(time.Hour)
	p, _ = s.CreatePost(p, 5)
	s.AddMessages(p.ID, []MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m1"}})
	s.AddReply(p.ID, MessageRef{GuildID: "g1", ChannelID: "c1", MessageID: "r1"})

	if ids := s.ExpireDue(now.Add(2 * time.Hour)); !slices.Equal(ids, []string{p.ID}) {
		t.Fatalf("expire: got %v", ids)
	}
	if len(s.ActivePostsByLeader("leader")) != 0 {
		t.Fatal("expired post is still active")
	}
	if ended := s.EndedBefore(now.Add(time.Hour), 10); len(ended) != 0 {
		t.Fatalf("post ended less than a day ago is due already: %v", ended)
	}

	ended := s.EndedBefore(now.Add(3*time.Hour), 10)
	if len(ended) != 1 || len(ended[0].Messages) != 2 {
		t.Fatalf("ended posts with card and reply: %+v", ended)
	}
	s.DeletePost(p.ID)
	if _, ok := s.Post(p.ID); ok {
		t.Fatal("deleted post still stored")
	}
}

func TestRemindersAreDueOnce(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	window := 15 * time.Minute
	create := func(start time.Time) Post {
		p := newPost(2)
		p.StartAt, p.ExpiresAt = start, now.Add(5*time.Hour)
		p, err := s.CreatePost(p, 10)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	soon := create(now.Add(10 * time.Minute))
	create(now.Add(time.Hour))
	create(now.Add(-time.Minute)) // already started
	create(time.Time{})           // starts when full
	closed := create(now.Add(5 * time.Minute))
	s.UpdatePost(closed.ID, func(p *Post) error { return p.Close(StatusClosed, now) })

	if ids := s.DueReminders(window, now); !slices.Equal(ids, []string{soon.ID}) {
		t.Fatalf("due: %v, want %v", ids, soon.ID)
	}
	if ids := s.DueReminders(window, now); len(ids) != 0 {
		t.Fatalf("reminded twice: %v", ids)
	}
	// Marking it doesn't count as a change, and later changes keep it.
	p, _ := s.UpdatePost(soon.ID, func(p *Post) error { return p.AdjustMissing(-1, 9) })
	if !p.Reminded || p.Revision != soon.Revision+1 {
		t.Fatalf("reminded %v revision %d", p.Reminded, p.Revision)
	}
}

// The threads under a post are due to be archived once it ends, and once per
// end: a post reopened since starts over.
func TestThreadsAreArchivedOncePerEnd(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	create := func() Post {
		p := newPost(2)
		p.ExpiresAt = now.Add(time.Hour)
		p, err := s.CreatePost(p, 10)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	ended := create()
	create() // still open
	if due := s.ArchiveDue(10); len(due) != 0 {
		t.Fatalf("due while open: %v", due)
	}
	ended, _ = s.UpdatePost(ended.ID, func(p *Post) error { return p.Close(StatusClosed, now) })

	due := s.ArchiveDue(10)
	if len(due) != 1 || due[0].ID != ended.ID {
		t.Fatalf("due: %+v, want %s", due, ended.ID)
	}
	s.MarkArchived(ended.ID, due[0].ClosedAt)
	if again := s.ArchiveDue(10); len(again) != 0 {
		t.Fatalf("archived twice: %v", again)
	}
	// Marking it doesn't count as a change, and later changes keep it.
	p, _ := s.UpdatePost(ended.ID, func(p *Post) error { p.Note = "after"; return nil })
	if !p.Archived || p.Revision != ended.Revision+1 {
		t.Fatalf("archived %v revision %d", p.Archived, p.Revision)
	}

	// Reopened, the post starts over: archiving its threads for the old end
	// doesn't count, and they're due once it ends again.
	p, err := s.ReopenPost(ended.ID, 10, time.Hour, now)
	if err != nil || p.Archived {
		t.Fatalf("reopen: err %v archived %v", err, p.Archived)
	}
	s.MarkArchived(ended.ID, due[0].ClosedAt)
	if p, _ := s.Post(ended.ID); p.Archived {
		t.Fatal("the reopened post counts as archived")
	}
	if due := s.ArchiveDue(10); len(due) != 0 {
		t.Fatalf("due while open again: %v", due)
	}
	s.UpdatePost(ended.ID, func(p *Post) error { return p.Close(StatusExpired, now.Add(2*time.Hour)) })
	s.MarkArchived(ended.ID, due[0].ClosedAt)
	if due := s.ArchiveDue(10); len(due) != 1 || due[0].ID != ended.ID {
		t.Fatalf("due after its new end: %+v", due)
	}
}

func TestRunsKeepEndedPosts(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	create := func(guildID, dungeonID string) Post {
		p := newPost(1)
		p.GuildID, p.DungeonID, p.CreatedAt, p.ExpiresAt = guildID, dungeonID, now, now.Add(time.Hour)
		p, err := s.CreatePost(p, 10)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	filled := create("g1", "krao")
	s.UpdatePost(filled.ID, func(p *Post) error {
		p.AddApplicant(Player{UserID: "a"}, nil)
		p.Accept([]string{"a"}, nil)
		return p.Close(StatusClosed, now)
	})
	expired := create("g2", "fire")
	open := create("g1", "fire")
	create("elsewhere", "krao")
	s.UpdatePost(open.ID, func(p *Post) error { return p.AddApplicant(Player{UserID: "b"}, nil) })
	s.ExpireDue(now.Add(30 * time.Minute)) // nothing yet
	s.UpdatePost(expired.ID, func(p *Post) error { p.ExpiresAt = now.Add(-time.Second); return nil })
	s.ExpireDue(now)

	// Deleting a post keeps its run.
	s.DeletePost(filled.ID)
	s.DeletePost(expired.ID)

	runs := s.Runs([]string{"g1", "g2"}, now.Add(-time.Hour))
	got := map[Status]Run{}
	for _, r := range runs {
		got[r.Status] = r
	}
	switch {
	case len(runs) != 3:
		t.Fatalf("runs %+v", runs)
	case got[StatusClosed].DungeonID != "krao" || got[StatusClosed].FilledAt.IsZero() || got[StatusClosed].Players != 1:
		t.Fatalf("closed run %+v", got[StatusClosed])
	case got[StatusExpired].GuildID != "g2" || !got[StatusExpired].FilledAt.IsZero():
		t.Fatalf("expired run %+v", got[StatusExpired])
	case got[StatusOpen].Players != 1:
		t.Fatalf("open run %+v", got[StatusOpen])
	}
	if runs := s.Runs([]string{"g1", "g2"}, now.Add(time.Hour)); len(runs) != 0 {
		t.Fatalf("runs from before the period: %+v", runs)
	}
	s.PruneRuns(now.Add(time.Hour))
	if runs := s.Runs([]string{"g1", "g2"}, now.Add(-time.Hour)); len(runs) != 1 || runs[0].Status != StatusOpen {
		t.Fatalf("after pruning: %+v", runs)
	}
}

func TestAlerts(t *testing.T) {
	s, _ := openTestStore(t)
	if _, ok := s.Alert("u1"); ok {
		t.Fatal("alert before saving")
	}
	want := Alert{UserID: "u1", GuildID: "g1", Lang: "cs", Dungeons: []string{"krao", "fire"}, Choices: []string{"cleric|healer"}}
	s.SetAlert(want)
	s.SetAlert(Alert{UserID: "u2", GuildID: "g2", Dungeons: []string{"krao"}})
	got, ok := s.Alert("u1")
	if !ok || got.GuildID != "g1" || got.Lang != "cs" || !slices.Equal(got.Dungeons, want.Dungeons) || !slices.Equal(got.Choices, want.Choices) || !got.On() {
		t.Fatalf("got %+v", got)
	}
	if u2, _ := s.Alert("u2"); u2.On() || u2.Lang != "en" || u2.Choices == nil {
		t.Fatalf("alert without choices: %+v", u2)
	}
	if in := s.AlertsIn([]string{"g1", "g3"}); len(in) != 1 || in[0].UserID != "u1" {
		t.Fatalf("alerts in g1: %+v", in)
	}
	s.RemoveAlert("u1")
	if _, ok := s.Alert("u1"); ok {
		t.Fatal("alert left after removing")
	}
}

func TestNetworksDecideWherePostsGo(t *testing.T) {
	s, _ := openTestStore(t)
	for _, g := range []string{"a", "b", "c"} {
		s.SetGuild(GuildConfig{GuildID: g, GuildName: "Server " + g, ChannelID: "ch-" + g})
	}
	targets := func(g string) []string {
		var ids []string
		for _, cfg := range s.Targets(g) {
			ids = append(ids, cfg.GuildID)
		}
		slices.Sort(ids)
		return ids
	}

	if got := targets("a"); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("unlinked server should only post to itself, got %v", got)
	}

	n, err := s.CreateNetwork("Alliance", "a", "Server a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateNetwork("Other", "a", "Server a"); !errors.Is(err, ErrInNetwork) {
		t.Fatalf("second network for the same server: %v", err)
	}
	if _, err := s.JoinNetwork("WRONG", "b", "Server b"); !errors.Is(err, ErrBadCode) {
		t.Fatalf("bad code: %v", err)
	}
	if _, err := s.JoinNetwork(n.Code, "b", "Server b"); err != nil {
		t.Fatal(err)
	}
	if got := targets("a"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("linked servers share posts, got %v", got)
	}
	if got := targets("c"); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("server outside the network got %v", got)
	}

	// Only the owner manages the network.
	if _, err := s.NewNetworkCode("b"); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("non-owner changed the code: %v", err)
	}
	renewed, err := s.NewNetworkCode("a")
	if err != nil || renewed.Code == n.Code {
		t.Fatalf("new code: %v, %q", err, renewed.Code)
	}
	if _, err := s.JoinNetwork(n.Code, "c", "Server c"); !errors.Is(err, ErrBadCode) {
		t.Fatalf("old code still works: %v", err)
	}
	if _, err := s.RemoveFromNetwork("b", "a"); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("non-owner removed a server: %v", err)
	}

	// The owner leaving hands the network to the next server.
	if _, err := s.LeaveNetwork("a"); err != nil {
		t.Fatal(err)
	}
	left, ok := s.NetworkOf("b")
	if !ok || left.OwnerGuildID != "b" || len(left.Members) != 1 {
		t.Fatalf("after owner left: %+v", left)
	}
	if _, err := s.LeaveNetwork("b"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.NetworkOf("b"); ok {
		t.Fatal("empty network should be gone")
	}
}

func TestProfiles(t *testing.T) {
	s, _ := openTestStore(t)
	if _, ok := s.Profile("u1"); ok {
		t.Fatal("profile before saving")
	}
	want := Profile{UserID: "u1", ClassID: "gladiator", RoleID: "tank", GS: 2900, TimeZone: "Europe/Prague", Char: "Lea", SkipReminders: true,
		Faction: "elyos", Server: "Siel", ByDM: true}
	if err := s.SetProfile(want); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.Profile("u1"); !ok || got != want {
		t.Fatalf("got %+v", got)
	}
}

func TestOlderPostsTakeTheLeaderFromTheProfile(t *testing.T) {
	s, path := openTestStore(t)
	s.SetProfile(Profile{UserID: "leader", ClassID: "templar", RoleID: "tank", GS: 3100})
	old, err := s.CreatePost(newPost(2), 9)
	if err != nil {
		t.Fatal(err)
	}
	picked := newPost(2)
	picked.LeaderClass, picked.LeaderRole = "cleric", "healer"
	if picked, err = s.CreatePost(picked, 9); err != nil {
		t.Fatal(err)
	}
	// Run the profile backfill again, as an upgrade from before it would.
	backfill := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "SET (leader_class") })
	if backfill < 0 {
		t.Fatal("no profile backfill among the migrations")
	}
	if _, err := s.db.Exec(migrations[backfill]); err != nil {
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, _ := reopened.Post(old.ID); got.LeaderClass != "templar" || got.LeaderRole != "tank" || got.LeaderGS != 3100 {
		t.Errorf("older post's leader: %+v", got.Leader())
	}
	if got, _ := reopened.Post(picked.ID); got.LeaderClass != "cleric" || got.LeaderRole != "healer" {
		t.Errorf("the leader's own pick was replaced: %+v", got.Leader())
	}
}

// Versions before SQLite kept everything in store.json and shared posts
// with every server.
const legacyJSON = `{
  "guilds": {
    "g1": {"guild_id": "g1", "guild_name": "One", "channel_id": "c1"},
    "g2": {"guild_id": "g2", "guild_name": "Two", "channel_id": "c2", "ping_role_id": "r2"}
  },
  "posts": {
    "abc123": {"id": "abc123", "leader_id": "L", "leader_name": "Leader", "guild_id": "g1", "dungeon_id": "krao-cave",
      "class_ids": ["any"], "missing": 2, "status": "open", "created_at": "2026-10-30T19:27:46+01:00",
      "expires_at": "2026-10-30T22:27:46+01:00", "closed_at": "0001-01-01T00:00:00Z", "revision": 3,
      "applicants": [{"user_id": "p1", "name": "Ann", "class_id": "cleric"}], "accepted": null,
      "messages": [{"guild_id": "g1", "channel_id": "c1", "message_id": "m1"}, {"guild_id": "g2", "channel_id": "c2", "message_id": "m2"}]}
  }
}`

func TestImportJSON(t *testing.T) {
	s, path := openTestStore(t)
	legacy := filepath.Join(filepath.Dir(path), "store.json")
	if err := os.WriteFile(legacy, []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if imported, err := s.ImportJSON(legacy); err != nil || !imported {
		t.Fatalf("import: %v %v", imported, err)
	}
	if _, err := os.Stat(legacy + ".imported"); err != nil {
		t.Fatal("legacy file should be renamed after import")
	}
	if imported, _ := s.ImportJSON(legacy); imported {
		t.Fatal("imported twice")
	}

	p, ok := s.Post("abc123")
	if !ok || len(p.Messages) != 2 || len(p.Applicants) != 1 || !slices.Equal(p.LookingFor, []string{"any"}) || !p.ClosedAt.IsZero() {
		t.Fatalf("imported post: %+v", p)
	}
	if n, ok := s.NetworkOf("g2"); !ok || len(n.Members) != 2 {
		t.Fatalf("imported servers should stay linked: %+v", n)
	}
}

func TestReopenPost(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	create := func() Post {
		p := newPost(1)
		p.GuildID, p.CreatedAt, p.ExpiresAt = "g1", now, now.Add(time.Hour)
		p, err := s.CreatePost(p, 2)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	closed := create()
	s.UpdatePost(closed.ID, func(p *Post) error { return p.Close(StatusClosed, now) })
	if runs := s.Runs([]string{"g1"}, now.Add(-time.Hour)); len(runs) != 1 || runs[0].Status != StatusClosed {
		t.Fatalf("closed run %+v", runs)
	}

	// Two open posts are the most here, so the closed one can't come back.
	other := create()
	create()
	if _, err := s.ReopenPost(closed.ID, 2, time.Hour, now); !errors.Is(err, ErrTooManyPosts) {
		t.Fatalf("reopen past the limit: %v", err)
	}
	s.UpdatePost(other.ID, func(p *Post) error { return p.Close(StatusClosed, now) })
	p, err := s.ReopenPost(closed.ID, 2, time.Hour, now)
	if err != nil || p.Status != StatusOpen {
		t.Fatalf("reopen: err %v status %s", err, p.Status)
	}
	// It counts once, as open, not also as ended.
	statuses := map[Status]int{}
	for _, r := range s.Runs([]string{"g1"}, now.Add(-time.Hour)) {
		statuses[r.Status]++
	}
	if statuses[StatusOpen] != 2 || statuses[StatusClosed] != 1 {
		t.Fatalf("runs after reopening: %v", statuses)
	}
	if _, err := s.ReopenPost(closed.ID, 5, time.Hour, now); !errors.Is(err, ErrStillOpen) {
		t.Fatalf("reopen twice: %v", err)
	}
}

func TestShownPostsIncludeEndedOnes(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	var ids []string
	for range 3 {
		p := newPost(1)
		p.CreatedAt, p.ExpiresAt = now, now.Add(time.Hour)
		p, err := s.CreatePost(p, 10)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	s.UpdatePost(ids[1], func(p *Post) error { return p.Close(StatusClosed, now) })
	s.DeletePost(ids[2])

	var shown []string
	for _, p := range s.ShownPosts() {
		shown = append(shown, p.ID)
	}
	if len(shown) != 2 || !slices.Contains(shown, ids[0]) || !slices.Contains(shown, ids[1]) {
		t.Fatalf("shown %v, want the open and the closed post of %v", shown, ids)
	}
}

func TestRalliesRoundTrip(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	create := func(size int) Post {
		p, err := s.CreatePost(Post{LeaderID: "L", GuildID: "g1", DungeonID: "artifact-siege", Rally: true, Size: size,
			Status: StatusOpen, LookingFor: []string{"any"}, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, 10)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	capped, unlimited := create(5), create(0)
	p, err := s.UpdatePost(capped.ID, func(p *Post) error { return p.AddApplicant(Player{UserID: "a"}, nil) })
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Post(p.ID); !got.Rally || got.Size != 5 || len(got.Accepted) != 1 || len(got.Applicants) != 0 {
		t.Fatalf("stored rally %+v", got)
	}
	for _, p := range []Post{capped, unlimited} {
		s.UpdatePost(p.ID, func(p *Post) error { return p.Close(StatusClosed, now) })
	}
	runs := s.Runs([]string{"g1"}, now.Add(-time.Hour))
	unlimitedRuns := 0
	for _, r := range runs {
		if r.Unlimited {
			unlimitedRuns++
		}
	}
	if len(runs) != 2 || unlimitedRuns != 1 {
		t.Fatalf("runs %+v", runs)
	}
}

func TestHandOverPostAndPostsOf(t *testing.T) {
	s, _ := openTestStore(t)
	now := time.Now()
	create := func(leader string, players ...string) Post {
		p, err := s.CreatePost(Post{LeaderID: leader, GuildID: "g1", DungeonID: "krao-cave", Missing: 4, Status: StatusOpen,
			LookingFor: []string{"any"}, CreatedAt: now, ExpiresAt: now.Add(time.Hour), Faction: "elyos", Server: "Siel"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(players) > 0 {
			p, err = s.UpdatePost(p.ID, func(p *Post) error {
				for _, id := range players {
					p.AddApplicant(Player{UserID: id, GuildID: "g2"}, nil)
				}
				_, err := p.Accept(players, nil)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	p := create("L", "a", "b")
	if got, _ := s.Post(p.ID); got.Faction != "elyos" || got.Server != "Siel" {
		t.Fatalf("stored faction and server: %q %q", got.Faction, got.Server)
	}
	create("a")
	ended := create("a")
	s.UpdatePost(ended.ID, func(p *Post) error { return p.Close(StatusClosed, now) })

	// "a" leads one open run already; with room for one, they can't take
	// over another.
	_, err := s.HandOverPost(p.ID, "a", 1, func(p *Post) error {
		_, err := p.HandOver("a", true)
		return err
	})
	if !errors.Is(err, ErrTooManyPosts) {
		t.Fatalf("hand over to a busy leader: %v", err)
	}
	got, err := s.HandOverPost(p.ID, "a", 2, func(p *Post) error {
		_, err := p.HandOver("a", false)
		return err
	})
	if err != nil || got.LeaderID != "a" || got.GuildID != "g2" || got.Has("L") {
		t.Fatalf("handed over: %v, %+v", err, got)
	}
	if stored, _ := s.Post(p.ID); stored.LeaderID != "a" || stored.Revision != got.Revision {
		t.Fatalf("stored after handing over: %+v", stored)
	}

	ids := func(posts []Post) []string {
		var out []string
		for _, p := range posts {
			out = append(out, p.ID)
		}
		slices.Sort(out)
		return out
	}
	want := []string{p.ID, ended.ID}
	for _, q := range s.ActivePostsByLeader("a") {
		want = append(want, q.ID)
	}
	slices.Sort(want)
	if got := ids(s.PostsOf("a")); !slices.Equal(got, slices.Compact(want)) {
		t.Fatalf("posts of a: %v, want %v", got, want)
	}
	if got := ids(s.PostsOf("b")); !slices.Equal(got, []string{p.ID}) {
		t.Fatalf("posts of b: %v", got)
	}
	if got := s.PostsOf("L"); len(got) != 0 {
		t.Fatalf("the old leader left, but still has %v", ids(got))
	}

	// Hiding a post on a server forgets its messages there and is stored.
	s.AddMessages(p.ID, []MessageRef{{GuildID: "g1", ChannelID: "c1", MessageID: "m1"}, {GuildID: "g2", ChannelID: "c2", MessageID: "m2"}})
	s.AddReply(p.ID, MessageRef{GuildID: "g2", ChannelID: "m2", MessageID: "r2"})
	s.UpdatePost(p.ID, func(p *Post) error {
		p.Hide("g2")
		return nil
	})
	s.RemoveMessagesIn(p.ID, "g2")
	if got, _ := s.Post(p.ID); !got.HiddenIn("g2") || got.InGuild("g2") || !got.InGuild("g1") || len(s.AllMessages(p.ID)) != 1 {
		t.Fatalf("after hiding on g2: hidden %v, messages %v", got.Hidden, s.AllMessages(p.ID))
	}
}

func TestBlocks(t *testing.T) {
	s, _ := openTestStore(t)
	n, err := s.CreateNetwork("Alliance", "a", "Server a")
	if err != nil {
		t.Fatal(err)
	}
	s.JoinNetwork(n.Code, "b", "Server b")

	if s.Blocked("u", "a") {
		t.Fatal("blocked before any block")
	}
	if err := s.Block(Block{Scope: "a", UserID: "u", Name: "Troll", By: "mod"}); err != nil {
		t.Fatal(err)
	}
	if !s.Blocked("u", "a") || s.Blocked("u", "b") || s.Blocked("v", "a") || s.Blocked("u", "") {
		t.Fatal("a server block covers that server only")
	}
	if err := s.Block(Block{Scope: NetworkScope(n.ID), UserID: "v", Name: "Spammer", By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if !s.Blocked("v", "a") || !s.Blocked("v", "b") || s.Blocked("v", "c") {
		t.Fatal("a network block covers the network's servers only")
	}
	// Blocking again updates the block, without a second one.
	s.Block(Block{Scope: "a", UserID: "u", Name: "Troll2", By: "mod2"})
	blocks := s.Blocks("a", NetworkScope(n.ID))
	if len(blocks) != 2 {
		t.Fatalf("blocks %+v", blocks)
	}
	for _, b := range blocks {
		if b.UserID == "u" && (b.Name != "Troll2" || b.Network()) || b.UserID == "v" && !b.Network() || b.At.IsZero() {
			t.Fatalf("block %+v", b)
		}
	}
	if len(s.Blocks()) != 0 || len(s.Blocks("b")) != 0 {
		t.Fatal("blocks of no or another scope")
	}
	if !s.Unblock("a", "u") || s.Unblock("a", "u") || s.Blocked("u", "a") {
		t.Fatal("unblock")
	}
	// Leaving the network ends its blocks for the server that left.
	s.LeaveNetwork("b")
	if s.Blocked("v", "b") || !s.Blocked("v", "a") {
		t.Fatal("a network block outlived the server's membership")
	}
}

// A change that panics is caught by the handler that asked for it; the
// store has one connection, which the open transaction must give back.
func TestPanicInAChangeLeavesTheStoreUsable(t *testing.T) {
	s, _ := openTestStore(t)
	p, err := s.CreatePost(newPost(1), 2)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() { recover() }()
		s.UpdatePost(p.ID, func(p *Post) error {
			p.Note = "half done"
			panic("boom")
		})
	}()

	read := make(chan Post, 1)
	go func() {
		got, _ := s.Post(p.ID)
		read <- got
	}()
	select {
	case got := <-read:
		if got.ID != p.ID || got.Note != p.Note {
			t.Errorf("post after the panic: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the store is stuck behind the transaction that panicked")
	}
}

// Deleting a post deletes what was relayed under it; without an index on the
// post, every delete would read those tables from end to end.
func TestRelayTablesAreIndexedByPost(t *testing.T) {
	s, _ := openTestStore(t)
	for _, table := range []string{"relays", "relayed", "reactions"} {
		var plan string
		rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT 1 FROM ` + table + ` WHERE post_id = 'p'`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail
		}
		rows.Close()
		if !strings.Contains(plan, "USING") || !strings.Contains(plan, "INDEX "+table+"_by_post") {
			t.Errorf("%s by post: %s", table, plan)
		}
	}
}

// Who was sent an invitation is kept with the post, also once the invitation
// is withdrawn.
func TestInvitedPlayersAreRemembered(t *testing.T) {
	s, _ := openTestStore(t)
	p, err := s.CreatePost(newPost(1), 2)
	if err != nil {
		t.Fatal(err)
	}
	first, again := false, true
	if _, err := s.UpdatePost(p.ID, func(p *Post) error {
		if err := p.Invite(Invite{UserID: "u1", Name: "Una", GuildID: "g1"}); err != nil {
			return err
		}
		first = p.MarkInvited("u1")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.UpdatePost(p.ID, func(p *Post) error {
		p.Uninvite("u1")
		if err := p.Invite(Invite{UserID: "u1", Name: "Una", GuildID: "g1"}); err != nil {
			return err
		}
		again = p.MarkInvited("u1")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !first || again || !slices.Equal(got.Invited, []string{"u1"}) || !got.IsInvited("u1") {
		t.Errorf("first %v, again %v, post %+v", first, again, got)
	}
	if c := got.Copy(CopyEveryone, time.Now().Add(time.Hour), "", time.Hour, time.Now(), nil); len(c.Invited) != 0 {
		t.Errorf("a copy remembers the invitations of the post it was made from: %v", c.Invited)
	}
}

func TestRoleLimitsRoundTrip(t *testing.T) {
	s, _ := openTestStore(t)
	p := newPost(3)
	p.RoleLimits = map[string]int{"tank": 1, "healer": 2, "dps": 0}
	p, err := s.CreatePost(p, 2)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Post(p.ID)
	if len(got.RoleLimits) != 2 || got.RoleLimits["tank"] != 1 || got.RoleLimits["healer"] != 2 {
		t.Errorf("stored limits %v", got.RoleLimits)
	}
	got, _ = s.UpdatePost(p.ID, func(p *Post) error { return p.SetRoleLimits(nil) })
	if got, _ = s.Post(got.ID); got.RoleLimits != nil {
		t.Errorf("limits after clearing them: %v", got.RoleLimits)
	}
	// A post without limits reads back without any.
	plain, _ := s.CreatePost(newPost(1), 2)
	if plain, _ = s.Post(plain.ID); plain.RoleLimits != nil {
		t.Errorf("a post without limits reads back %v", plain.RoleLimits)
	}
}
