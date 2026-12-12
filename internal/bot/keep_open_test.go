package bot

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"aion2bot/internal/lfg"
)

// threadEdits lists the edits the bot made to threads, as "ID body".
func threadEdits(f *fakeDiscord) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for n, c := range f.calls {
		if threadID, ok := strings.CutPrefix(c, "PATCH /channels/"); ok && !strings.Contains(threadID, "/") {
			out = append(out, threadID+" "+f.bodies[n])
		}
	}
	return out
}

// threadUpdate is the event Discord sends when a thread changes.
func threadUpdate(threadID string, archived, locked bool) *discordgo.ThreadUpdate {
	return &discordgo.ThreadUpdate{Channel: &discordgo.Channel{ID: threadID, Type: discordgo.ChannelTypeGuildPublicThread,
		ThreadMetadata: &discordgo.ThreadMetadata{Archived: archived, Locked: locked, AutoArchiveDuration: threadArchiveMinutes}}}
}

const reopenForAWeek = `{"archived":false,"auto_archive_duration":10080}`

// Discord archives a thread after a week without messages. One under an open
// post is reopened right away, to wait a week again; one a moderator locked
// stays as it is, and so do those under ended posts, which the bot archived
// itself.
func TestThreadsUnderOpenPostsStayOpen(t *testing.T) {
	t.Parallel()
	f := &fakeDiscord{}
	b := goneBot(t, f)
	p := withThreads(t, b)

	b.onThreadUpdate(nil, threadUpdate("m1", true, false))
	b.onThreadUpdate(nil, threadUpdate("m2", false, false))
	b.onThreadUpdate(nil, threadUpdate("m2", true, true))
	b.onThreadUpdate(nil, threadUpdate("other", true, false))
	if got := threadEdits(f); !slices.Equal(got, []string{"m1 " + reopenForAWeek}) {
		t.Fatalf("thread edits: %q", got)
	}

	if _, err := b.store.UpdatePost(p.ID, func(p *lfg.Post) error { p.Status = lfg.StatusClosed; return nil }); err != nil {
		t.Fatal(err)
	}
	b.onThreadUpdate(nil, threadUpdate("m1", true, false))
	if got := threadEdits(f); len(got) != 1 {
		t.Errorf("reopened a thread under an ended post: %q", got)
	}
}

// Only whoever started a thread, or Manage Threads, may change how long it
// waits. A thread a player started is reopened all the same.
func TestThreadAPlayerStartedIsReopened(t *testing.T) {
	t.Parallel()
	f := &fakeDiscord{answerSent: func(call, sent string) (int, string) {
		if call == "PATCH /channels/m1" && strings.Contains(sent, "auto_archive_duration") {
			return http.StatusForbidden, missingPerms
		}
		return http.StatusOK, "{}"
	}}
	b := goneBot(t, f)
	withThreads(t, b)

	b.onThreadUpdate(nil, threadUpdate("m1", true, false))
	if got := threadEdits(f); !slices.Equal(got, []string{"m1 " + reopenForAWeek, `m1 {"archived":false}`}) {
		t.Errorf("thread edits: %q", got)
	}
}

// On its start, the bot reopens the threads under open posts that Discord
// archived while it was offline, and has those an older version started,
// which wait a day, wait a week. The others it leaves alone.
func TestThreadsAreCaughtUpOnAtTheStart(t *testing.T) {
	t.Parallel()
	var name string
	f := &fakeDiscord{answer: func(call string) (int, string) {
		switch call {
		case "GET /channels/m1":
			return http.StatusOK, `{"id":"m1","type":11,"name":"` + name + `","thread_metadata":{"archived":true,"auto_archive_duration":1440}}`
		case "GET /channels/m2":
			return http.StatusOK, `{"id":"m2","type":11,"name":"` + name + `","thread_metadata":{"archived":false,"auto_archive_duration":1440}}`
		case "GET /channels/n1":
			return http.StatusOK, `{"id":"n1","type":11,"name":"` + name + `","thread_metadata":{"archived":false,"auto_archive_duration":10080}}`
		case "GET /channels/n2":
			return http.StatusOK, `{"id":"n2","type":11,"name":"` + name + `","thread_metadata":{"archived":true,"locked":true,"auto_archive_duration":1440}}`
		}
		return http.StatusOK, "{}"
	}}
	b := goneBot(t, f)
	b.stop = make(chan struct{})
	p := withThreads(t, b)
	name = b.threadName(p)
	b.store.AddMessages(p.ID, []lfg.MessageRef{{GuildID: "g4", ChannelID: "c4", MessageID: "n1"}, {GuildID: "g5", ChannelID: "c5", MessageID: "n2"}})
	b.store.SetThread(p.ID, "n1")
	b.store.SetThread(p.ID, "n2")

	b.loops.Add(1)
	b.catchUpThreads()
	got := threadEdits(f)
	slices.Sort(got)
	if want := []string{"m1 " + reopenForAWeek, "m2 " + reopenForAWeek}; !slices.Equal(got, want) {
		t.Errorf("thread edits: %q, want %q", got, want)
	}
}
