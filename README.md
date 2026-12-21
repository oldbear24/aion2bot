# AION 2 Raid LFG Bot

A Discord bot (Go, [discordgo](https://github.com/bwmarrin/discordgo)) for AION 2 (global) players who are short on party members.
A leader fills in a short panel, and the post appears in the LFG channel of **every server linked with theirs**.
Players join from whichever server they're on, and all copies of the post stay in sync.
For Abyss events and invasions, `/lfg-abyss` posts an open rally that players join straight away.

It uses Discord's new components:

- **Components V2 messages** (Container, Section, Text Display, Separator): the `/lfg` panel, the post card, the manage panel.
- **Modals with select menus** (Label component): the join form, `/profile`, the Combat Power, time & note form, and the form that copies a run to a new date.
- **User select**: the member picker the leader invites players with, in **Manage**.

## How it works

1. **Set up each server.** An admin runs `/lfg-setup channel:#raid-lfg ping_role:@Raiders` (the ping role is optional).
   The bot checks its own permissions in that channel and the ping role, and shows a ✅/⚠️/❌ checklist. `/lfg-check` shows the same checklist at any time.
2. **Link servers.** Posts are only shared between linked servers. One admin runs `/lfg-network create name:My Legion` and gets a join code;
   admins of the other servers run `/lfg-network join code:K7M2QX9P`. A server that isn't linked only sees its own posts.
3. **Post a run.** A leader runs `/lfg` and gets a private panel:
   - **Dungeon or raid**, then **Difficulty**: only that dungeon's own modes, e.g. Exploration / Conquest / Conquest [Hard].
   - **Looking for**: roles (🟦 Tank, 🟥 DPS, 🟩 Healer), specific classes, *Any class*, or a mix.
   - **Missing players**: limited by the mode's party size.
   - **You play**: the leader's role and class, filled in from `/profile`. The leader is listed in the party on the post,
     with their profile's character name and CP. The party is sorted by role: tanks, then DPS, then healers (the order of `roles` in `game.json`).
   - **Faction** (optional): *Any faction*, the default, or Elyos or Asmodian. With a faction, only its players
     can join, and the card shows it next to the difficulty; with *Any faction*, players of both can.
   - **Roles needed** (👥, optional): how many tanks, healers and DPS the party needs at least, the leader included, each up to the party's size or *No minimum*.
     They can't take more players than are missing. The card shows how they stand, like `Needed: 🟦 Tank 1/1 · 🟩 Healer 1/2`.
     Each player counts as the role they show as, so a Chanter healing beside a Cleric counts as DPS. Rallies have none.
   - **Combat Power, time & note** (all optional). The game's Combat Power (CP) requirement for the mode is shown as a hint.
     The start is typed like `21.09.2026 10:15`, `21.9. 10:15` or just `10:15` (the next 10:15), in the leader's time zone.
     On the post it becomes a Discord timestamp, so every player sees it in their own local time with a countdown.
     A run planned for later expires `post_ttl_hours` after its start, not after it was posted.
   - **Post** sends it to every linked server. New posts ping each server's ping role.
   A player can have up to `max_runs_per_leader` open runs at once.
   **Abyss events and invasions.** `/lfg-abyss` opens the same panel for a **rally**: the Abyss event (Artifact Siege, Abyss Boss, Dimensional Invasion,
   Rift Invasion, Abyss Farm) and its zone, who you need (*Any class* until you pick otherwise), the **group size** counting you
   (5 to 100 players, or *No limit*), what you play, your faction (a rally always needs one), and the Combat Power, time & note. Without a start time, the rally gathers right away.
   - The same form takes the rally's **game server** (from `/profile`, optional). The Abyss pairs each server with one of the other faction,
     so a rally with a server only takes players from it. Names are compared ignoring case and spaces, as players type them.
   - Players **join straight in**, with no one to accept them: the card counts who's going (`👥 12 going (12/20)`) and lists them by role.
     The leader is pinged once, for the first player, like on any run.
   - Once a rally with a size is full, new players join as reserves and move up in the order they came, whatever their role,
     when a spot opens or the leader raises the size.
   - **Manage** removes players (the latest 25 to join, in a bigger rally), changes the group size, the faction, the Combat Power, start and note,
     or the event (🗺️, among the Abyss events only), and closes, deletes or reopens the post.
   - The reminder before a planned start mentions everyone in the rally by name, 50 to a message, as the roster on a big rally can't list them all.
   - Rallies count towards `max_runs_per_leader`, show up in `/lfg-find`, `/lfg-notify` and `/lfg-stats`, and get a thread like any run.
4. **Find.** Players watch the LFG channel, or run `/lfg-find`: it lists the open runs on the linked servers that their class, Combat Power,
   faction and game server from `/profile` fit, soonest start first, with a menu to join one. `/lfg-notify` sends them a DM with a link when a new post fits:
   they pick the dungeons and what they play (one or more role and class pairs), and runs their profile's CP, faction or server don't fit are skipped.
   Alerts count posts that reach the server they were set up on.
   `/lfg-mine` lists a player's own runs: those they lead (with **Manage**), those they're invited to (with **Join**), those they're on, waiting for the leader or a reserve on (with **Leave**),
   and those they led that ended in the last 24 hours, which they can still reopen or copy.
5. **Join.** Players click **Join**, pick their role and class (only combinations the post asks for) and enter their Combat Power and in-game character name.
   The form also asks for their faction, and for a rally's game server, when their profile doesn't already fit: on an alt, or before they saved them.
   A player of another faction, or from another server for a rally, can't join.
   `/profile` is a private panel: menus for the main role and class, the faction, the time zone, reminders and where the player is pinged (in the thread or by DM), saved as soon as they're picked,
   and a form for the character name, game server and CP. It fills in the join form; the CP, character, faction and server also follow every join.
   A character name or CP saved there also shows on the open runs the player leads or is on with that character (or with none named):
   a new name counts as the character renamed, unless they're already on a run as that name, which means they switched to it, so their alt's entries stay.
   The time zone is for typed start times. Until the player picks one, it's guessed from their Discord language (Czech → Prague time).
   The character name shows on the post and in Manage, so the leader knows whom to invite; accepted players see the leader's.
   - **Reserves.** Once the party is full, **Join as reserve** puts players on a reserve list. When a party member leaves or is removed,
     the first reserve with the same role takes the slot and is pinged; without one, the slot opens again and the leader can accept any reserve.
   - While a dungeon party still has room, **🪑 As reserve** next to **Join** (on the card and in its thread) signs a player up as a reserve straight away,
     as a backup: they move up the same way, or the leader accepts them sooner.
   - With **roles needed**, the party holds as many of its missing places as those roles still need. A player who would take a held place,
     like a DPS when the last place is held for a healer, plays a role still needed instead if their class fills it and the post looks for it
     (a Cleric or Chanter who picked DPS heals, a Templar or Gladiator tanks), and hears so. Anyone else joins as a reserve, invited or not,
     and hears why. The join form marks those choices (*You'd join as Healer, which the party needs*, or *Places left are for Healer — you'd be a reserve*),
     and `/lfg-find` says the same. A reserve keeps the role they picked. While places are free, everyone joins as they picked.
6. **Manage.** The leader clicks **Manage** on any copy of the post to accept or decline players and reserves, change the Combat Power, start time and note (✏️),
   adjust the missing count when someone joins outside the bot, **Close** the post, or **Delete** it from every server right away.
   A changed start moves the expiry with it, and the threads get a note of what changed.
   - **Looking for** changes the roles and classes the post asks for, without reposting. Players already on it stay; the threads get a note.
   - **Roles needed** (👥) changes them in the same way. Players already on the party stay. A player the leader accepts into a held place
     switches to a role still needed as above, and the panel says so; one who can't isn't accepted: the panel names them, and needing fewer lets them in.
   - **Faction** changes whom the post is for, in the same way: *Any faction*, Elyos or Asmodian, and for a rally one of the two.
     Players already on it stay; the threads get a note. A rally that changes sides drops its game server, as each server holds one faction,
     and the panel says so; ✏️ takes the new one.
   - **Hand over** makes an accepted party member the leader: the old leader stays in the party in their place, or leaves it,
     freeing the slot for a reserve as when anyone leaves. The new leader gets **Manage**, is pinged in the thread, and the thread names follow.
     The post now belongs to the server the new leader joined from. They need room under `max_runs_per_leader`.
     The leader's **Leave** button points them here.
   - **Groups** (🔀), on a dungeon whose party splits into groups in the game (`groups` in `game.json`, like Ludra's two parties of five),
     moves the party members between them. The card and **Manage** list the party by group, `Group 1 · 4/5`, each by role.
     Players get a group as they get into the party: one with room that has the fewest players of their role, then the fewest players,
     so each group gets its tanks and healers. A reserve who moves up takes the group of the player who left, and a handover keeps everyone in theirs.
     The **Groups** panel has a menu for each group, offering the players in the others: picking them moves them there, the leader too.
     A swap is two moves; in between a group can hold more than a party in the game takes, and it's marked ⚠️ until someone moves out.
     **Split by role** splits the party afresh, the rarest roles first, so the tanks and healers are spread evenly.
     On start, the bot splits the open posts into the groups `game.json` has for their dungeon now.
   - **Change dungeon** (🗺️) takes the post to another dungeon or difficulty with everyone on it: the party, the players waiting and the reserves.
     The players found outside the bot stay too, so the party fills as many slots as before; a party that doesn't fit the new size can't move there.
     The cards and the thread names follow, and the threads get a note.
   - **Reopen** puts a closed or expired post back up, with everyone who was on it, until it's deleted 24 hours after it ended.
     **Manage** stays on the card of an ended post for this. A reopened post counts towards `max_runs_per_leader` again, and gets `post_ttl_hours` more if it had expired.
   - **Copy to a new date** (📋) posts the run again for another start, open or ended, typically the same time next week: the form offers the start a week later,
     at the same time of day in the leader's time zone (or empty for a run without a start), and the note. Its menu picks who comes along:
     **everyone on it** (the party, the players waiting and the reserves, each in their place), **only the party**, or **nobody**, which opens the party's slots again.
     The copy is a new post on every linked server, with the same dungeon, difficulty, Combat Power, faction, game server, size and whom it's looking for;
     the old post stays as it is. Everyone who comes along is pinged in the thread under the copy, on the server they joined from (50 to a message),
     or gets a DM where that thread can't be reached, with a **Leave** button for those who can't make it. The party counts as pinged for the copy;
     the players waiting and the reserves are pinged again once they get into the party. Players blocked on the server they joined from, or on the post's,
     stay behind, and their slots open as when anyone leaves. A copy that's full already doesn't ping the servers' roles or send `/lfg-notify` alerts.
     It counts towards `max_runs_per_leader` like any run.
   - **Invite players** (📨) with the member picker, up to 10 at once and 25 open invitations: each gets a DM with a **Join** button, whatever they picked
     in `/profile`, is pinged in the thread under the post on the server they were invited on, and is added to the threads on every linked server they're a member of. Once they join, from there, the card, `/lfg-find` or `/lfg-mine`, they're in the party
     straight away while it has room, with any role and class and whatever the post asks for Combat Power; once it's full, they join as reserves.
     Their faction, a rally's game server and blocks still count. The leader is pinged for the first player as usual, and sees the open invitations
     in **Manage**, where they can withdraw them. The picker offers the members of the server **Manage** was opened on; players elsewhere can still join from the card.
7. **Threads.** Each copy of a post gets a thread on its server as soon as it goes up, so anyone can ask the leader about the run, and the bot keeps them alike:
   - A thread is named after the start, the dungeon, its mode and the leader, the start first so the thread list reads as a schedule: `17.12. 20:00 CET · Krao Cave · Conquest · Lea`.
     A thread name is plain text, so the start is in the leader's time zone from `/profile` (until they pick one, a guess from the language of the server they posted on), with the zone named.
     The names follow a new start, and on the first start of a version that names threads differently, the threads under the open posts are renamed.
   - A thread stays in the thread list until its post ends. Discord archives a thread after a week without messages, the longest it allows,
     and the bot reopens one under an open post right away (on its start, those archived while it was offline). A moderator who wants one closed locks it.
   - A thread opens with the post's **Join**, **Leave** and ⚙️ **Manage** buttons, pinging nobody: Discord shows the card again at the top of the thread, but its buttons can't be pressed there.
   - Its notes go to every thread, in each server's language, as small cards like the post: a heading, who it's for, then the details
     (the player who joined with a ⚙️ **Manage** button, the role and start for an accepted player, the party by role in the reminder). Everyone is pinged **once** per run, on the server they posted or joined from:
     the leader when the first player joins, each player when they're accepted (or move up from the reserves). After that, changes only edit the card, which never notifies anyone.
     A player who clicks **Leave** gets a note too, without a ping: who left the party, the reserves or the waiting list, and how the party stands now.
   - The one exception is the **reminder** `reminder_minutes` before a planned start: the leader and the players accepted by then are pinged once more.
     Players accepted later were told the start already, and anyone can turn reminders off in `/profile`.
   - **Pings by DM.** A player who'd rather get these pings privately picks DMs in `/profile`: the leader's first player, being accepted or moving up,
     the reminder, a run handed over to them and a copy they came along to then come by DM (invitations always do, and ping in the thread as well), with the same buttons (⚙️ **Manage**, **Join**, **Leave**).
     The notes still go to every thread, mentioning them without a ping. Picking DMs sends a first one, and only a DM that goes through turns them on:
     Discord refuses DMs to players who don't take them from server members, and the panel says what to change. A DM that fails later falls back to the ping in the thread.
   - What players write in one thread is relayed to the threads on the other servers, under the player's name and avatar (through a webhook in the LFG channel).
     Without *Manage Webhooks* the bot posts them itself, led by the player's name. Edits and deletes follow, so moderating one server's thread covers all of them.
     Attachments and stickers come along as pictures (animated stickers, which Discord has no picture of, by name), and a forwarded message as a quote.
     Emojis stay as they are; another server's own emojis show where the channel lets the webhook (through @everyone) or the bot use external emojis, and as `:name:` elsewhere.
   - **Replies** stay replies: the copy starts with a small line like Discord's own, `↪ Ann: Need a healer?`, the name linked to the copy of Ann's message on that server.
     Webhooks can't reply, so where the bot posts the copies itself, it replies to that copy for real. Relayed replies ping nobody, like everything relayed.
     A reply to a message that wasn't relayed to a server, as its author is blocked there, has no line there, and neither has a reply to the bot's notes, which each server has its own of.
   - **Reactions** follow too: when someone reacts on one server, the bot adds the same reaction on the copies on the other servers (and on the message itself, for a reaction on a copy).
     The bot counts once however many reacted elsewhere, so each server sees its own players' reactions plus the bot's for everyone else,
     and the bot takes its reaction back once nobody elsewhere has that one left. A moderator who clears a message's reactions also clears what the bot added on the other servers.
     Emojis from a server the bot isn't on can't be added elsewhere.
   - The leader, everyone who joined and the players the leader invited are added to the thread on every linked server they're a member of.
   - The leader and the players are linked with @mentions on every server they're a member of; elsewhere they show by name, since Discord can't resolve the mention there.

   The channel itself only holds the posts. If a server has no copy of the post, or the bot can't use threads there, pings go by DM instead.
8. **Moderation.** Posts travel to every linked server, so each server's moderators (*Manage Messages*) keep their own channel in order.
   **Manage** on someone else's post opens a moderation panel instead of the leader's:
   - On any server, **Remove from this server** deletes the post's copy and its thread there for good; it stays up elsewhere.
   - **Block on this server**: the player's runs no longer arrive there (open ones are removed), they can't post runs from there,
     can't join runs from there or runs posted there, and what they write in threads isn't relayed there.
   - Moderators of the server a post was made on, and of the network's owner server, are in charge of it: they can also **Close** or **Delete** it,
     and **hand it over** to a party member when its leader is gone. The leader gets a DM.
   - Moderators of the owner server can **block in the whole network**: the player's open runs in it are deleted, they're taken off the runs they joined there,
     and the block applies on every linked server.
   - `/lfg-blocks` lists the server's blocks (and the network's, on the owner server) and lifts them.
9. **Cleanup.** Posts expire after `post_ttl_hours`. When a post is closed or expires, the bot archives the threads it started under it, so they drop out of the channel's thread list.
   They stay under the card: a message in one brings it back, along with the threads on the other servers it's relayed to, and reopening the post brings them all back.
   A closed or expired post is deleted from every server, with the thread under it, 24 hours after it ended.
   - **A lost post comes back from its card.** A card can outlive its post when the bot was kept out of its channel, or its database was replaced. The first click on it turns it grey for everyone,
     with **Reopen** in place of **Manage**. Its leader, or a moderator of the server the post came from, can then put the post back under its old ID, with what the card shows.
     The card's roles needed come back too. Players the card links are back right away. Those it only names are looked for by exactly that name on the server it shows them from; whoever can't be found has to join again, is named in the thread, and leaves their place open.
     A post that had ended goes up on the linked servers again. After a replaced database, the other servers' cards are still there, and follow it again once someone clicks them.
     Clicking a forgotten card of a post the bot still has also makes the card follow its post again.
   The bot can delete threads it started; if Discord ever refuses, it deletes its pings and archives the thread instead.
10. **Stats.** `/lfg-stats` shows the last 24 hours, 7 or 30 days of the server and its network: runs posted and open, how many filled and how fast,
   the players on them, the most popular dungeons and the busiest servers. Ended runs are kept for this for 90 days.
   Rallies without a size never fill, so they don't count towards how many runs did.

## Languages

The bot speaks **English** and **Czech** (čeština):

- Private messages (the `/lfg` panel, Manage, forms, `/help`, errors) follow each user's Discord language, so players with Czech Discord see Czech automatically.
- Public posts, and the pings in the threads under them, follow the server's language, set with `/lfg-setup language:`. If you don't pick one, it comes from the server's locale, or else the admin's language. One run can show in Czech on one server and in English on another.
- Slash command descriptions are in both languages.
- Game names stay as in the global client: dungeons, modes (Conquest [Hard]), classes and roles (Tank, Healer, DPS).

All texts live in `internal/i18n` (`en.go`, `cs.go`); a test checks both catalogs have the same messages and placeholders.

## Setup

1. In the [Discord Developer Portal](https://discord.com/developers/applications), create an application, open **Bot** and copy the token.
   On the same page, turn on **Message Content Intent**, so the bot can relay what players write in the threads under posts.
   Without it the bot still runs (it says so in the log), but threads aren't relayed. Bots in fewer than 100 servers can turn it on freely.
2. Invite the bot to each server (replace `APP_ID`):

   ```
   https://discord.com/oauth2/authorize?client_id=APP_ID&scope=bot+applications.commands&permissions=309774847040
   ```

   `309774847040` is all the bot needs: View Channel and Send Messages to post, Create Public Threads and Send Messages in Threads for the thread under each post,
   Manage Webhooks to show relayed messages under each player's name and avatar, Add Reactions and Read Message History to carry reactions over,
   and Use External Emojis for the other servers' emojis in what it relays.
   Use `309774978112` to also add *Mention @everyone, @here and All Roles*, which lets the bot ping a ping role that isn't set as mentionable.
   Nothing else is needed: the bot only edits and deletes its own messages, threads and reactions, and buttons, forms and commands work through interactions.
   Most servers give the thread, reaction and emoji permissions to @everyone, so older invites keep working; `/lfg-check` shows if one is missing.
   Servers invited before relaying existed can give the bot's role *Manage Webhooks* in the LFG channel; until then, relayed messages come from the bot itself.
3. Run the released Docker image on a server: see **[DEPLOY.md](DEPLOY.md)**. In short:

   ```sh
   echo DISCORD_TOKEN=your-bot-token > .env
   docker compose up -d        # with compose.yaml from this repository
   ```

   Or build and run it locally while developing:

   ```powershell
   copy .env.example .env      # then put your token in DISCORD_TOKEN
   go build -o aion2bot.exe . ; .\aion2bot.exe
   ```

   While testing, set `DEV_GUILD_ID` to your test server's ID so command changes show up immediately. Leave it empty in production.

## Releases

Pushing a tag like `v1.1.0` runs the tests, publishes `ghcr.io/oldbear24/aion2bot:1.1.0` (also `1.1`, `1` and `latest`, for amd64 and arm64)
and creates a GitHub release. CI tests every push and pull request. Details are in [DEPLOY.md](DEPLOY.md#7-releasing-a-new-version).

## Commands

| Command | Who | What it does |
|---|---|---|
| `/lfg` | everyone | Opens the panel to post a run to all linked servers |
| `/lfg-abyss` | everyone | Opens the panel to gather players for an Abyss event or invasion: an open rally, with or without a size limit |
| `/lfg-find [dungeon]` | everyone | Lists the open runs (dungeons and Abyss rallies) you can join with your class and Combat Power, with a menu to join one |
| `/lfg-notify` | everyone | Sets up a DM for new runs: the dungeons you want and what you play |
| `/lfg-mine` | everyone | Lists the runs you lead or joined, with **Manage** and **Leave**, the runs you're invited to, with **Join**, and your ended runs you can still reopen or copy, only to you |
| `/lfg-stats [days]` | everyone | Shows runs posted and filled, the most popular dungeons and the busiest servers of the network |
| `/profile` | everyone | Shows and changes your main role, class, faction, character name, game server, Combat Power, time zone, whether you want reminders, and whether you're pinged in the thread or by DM |
| `/help` | everyone | Shows how to use the bot, only to you (members with Manage Server also see the admin commands) |
| `/legend` | everyone | Explains the icons on posts: roles, every class and the roles it fills, the leader's crown and the party lists, only to you |
| `/help-public` | Manage Messages | Posts the player guide (without the admin commands) in the channel for everyone (permission adjustable in Server Settings → Integrations) |
| `/lfg-setup channel [ping_role] [language]` | Manage Server | Sets this server's LFG channel, ping role and post language, with a permission checklist. A new channel gets the open posts, and those in the old one are taken down |
| `/lfg-check [channel]` | Manage Server | Checks the bot's permissions, the ping role and the network |
| `/lfg-network create name` | Manage Server | Starts a network and shows its join code |
| `/lfg-network join code` | Manage Server | Links this server to a network |
| `/lfg-network info` | Manage Server | Shows the network, its code and its servers |
| `/lfg-network leave` | Manage Server | Stops sharing posts with the network, and takes the posts shared so far down on both sides |
| `/lfg-network remove server` | Network owner | Removes a server from the network, and takes the posts shared with it down on both sides |
| `/lfg-network new-code` | Network owner | Replaces the join code |
| `/lfg-disable` | Manage Server | Stops new posts from arriving on this server, and takes those in its channel down |
| `/lfg-blocks` | Manage Messages | Lists the players blocked on this server (and in the network, on its owner server) and lifts blocks. Players are blocked from **Manage** on one of their posts |

## Game data (`game.json`)

```jsonc
{
  "post_ttl_hours": 3,        // open posts expire after this many hours
  "max_missing": 9,           // highest "missing players" option (up to 25)
  "max_runs_per_leader": 5,   // open runs one player can have at once
  "reminder_minutes": 15,     // how long before a planned start the party is reminded
  "dungeons": [               // 1–25 entries
    { "id": "krao-cave", "name": "Krao Cave", "emoji": "🗺️",
      "party_size": 5,                          // caps "missing players" at 4
      "image": "https://…/krao.png",            // optional thumbnail on the post
      "description": "Expedition",  // shown in the menu; party size and CP range are added in the reader's language
      "modes": [                                // difficulties, easiest first
        { "id": "conquest", "name": "Conquest", "cp": 40000 },   // the Combat Power the game asks for, optional
        { "id": "conquest-hard", "name": "Conquest [Hard]", "cp": 120000 }
        // a mode can set its own "party_size" if it differs from the dungeon's
      ] },
    { "id": "abyssal-forge-ludra", "name": "Abyssal Forge: Ludra", "party_size": 10,
      "groups": 2,                              // the party splits into 2 groups of 5 in the game, optional (2–5)
      "modes": [ { "id": "conquest", "name": "Normal" } ] }
  ],
  "abyss": [                  // Abyss events and invasions for /lfg-abyss, optional
    { "id": "artifact-siege", "name": "Artifact Siege", "emoji": "🏰", "description": "Abyss siege",
      "modes": [                                // zones, optional
        { "id": "lower-reshanta", "name": "Lower Reshanta" }
      ] }                                       // no party_size: the leader picks the group size
  ],
  "factions": [               // optional; a rally is for one of them (a dungeon run may be), and only its players can join
    { "id": "elyos", "name": "Elyos", "emoji": "☀️" },
    { "id": "asmodian", "name": "Asmodian", "emoji": "🌙" }
  ],
  "roles": [                  // roles leaders can look for; the emoji marks players on the post,
    { "id": "tank", "name": "Tank", "emoji": "🟦" }    // whose party is sorted in this order
  ],
  "classes": [                // "Any class" is added automatically
    { "id": "gladiator", "name": "Gladiator", "emoji": "⚔️", "roles": ["tank", "dps"] },
    { "id": "chanter", "name": "Chanter", "emoji": "🎶", "roles": ["healer", "dps"],
      "backup_roles": ["healer"] }    // heals only while no other class heals in the party
  ]
}
```

The list covers Season 2 of the **global** version, as of 16 December 2026. Since then the game checks **Combat Power** (CP) instead of item level
before it lets a party in, and `cp` is what it asks for each mode, shown as a hint. A mode without `cp` asks for none, or for one that isn't confirmed yet. The numbers come from the official patch notes and Season 2 preview.
- **Expedition (5 players):** Cradle of Nihility and, from 23 December, Dying Dramata's Nest: Conquest (CP 180,000) / Conquest [Hard] (CP 220,000).
  Krao Cave, Draupnir, Urugugu Canyon, Fire Temple, Vakron Sky Island, Ferocious Horn Den: Exploration / Conquest (up to CP 80,000) / Conquest [Hard] (CP 120,000).
- **Transcendence (5 players):** Submerged Life Temple, Stages 1–3 (CP 180,000 / 210,000 / 240,000; the preview has Stage 3 opening later than the rest). Deus Research Base, Shattered Arkanis, Stages 1–2 (CP 60,000 / 100,000).
- **Subjugation (4 players):** Dredgion Depot. Easy / Normal / Hard. Its CP isn't in the official notes, so it's left out.
- **Sanctuary raid (10 players):** Abyssal Forge: Ludra. Normal / Hard / Easy, in two groups of five. It checks CP too, but how much isn't in the official notes either.

Content that isn't open yet and whose CP may still change is left out; add it when it opens on global. The Season 2 preview plans Hall of Illusion for 13 January, Azure Breath Island for 20 January,
the Chalice of Muspel raid (10 players) for 27 January and Mirror of Scarlet Desire for 3 February 2027. The Corroded Decontamination Facility event raid ended on 16 December.

The Abyss events are Artifact Siege and Abyss Farm, each in Lower or Middle Reshanta, the Abyss Boss, Dimensional Invasion (enemies invading your territory)
and Rift Invasion (going through a rift into the enemy's). Middle Reshanta, the Middle Abyss, opens on 30 December. Rename them or add others to match the global client.
Dungeons and Abyss events share their `id`s, as a post names either by its `id` alone, and are at most 25 together: `/lfg-notify` and `/lfg-find` offer them in one menu.
Without an `abyss` list, `/lfg-abyss` isn't registered.
With `factions`, every rally says which faction it's for, and a dungeon run may (or be open to *Any faction*); players of the other faction
can't join a post that says, or see it in `/lfg-find` and `/lfg-notify`. Without them, posts don't say and anyone can join. Game servers aren't listed: there are dozens, so players type theirs,
and a rally with a server takes players whose server matches, ignoring case and spaces.
Class roles: Templar and Gladiator tank or DPS, Cleric and Chanter heal (the Chanter as support) or DPS, the other five are DPS.
A Chanter who joins as a healer shows as DPS once a Cleric is accepted into the party, since the Cleric does the healing then; it shows as a healer again if the Cleric leaves.
A Cleric who has only applied, or plays DPS, doesn't count. Generally, a class's `backup_roles` show as its first other role while an accepted player of another class fills them.
Emojis can be Unicode or custom (`"<:krao:123456789012345678>"`). Keep `id`s stable: open posts refer to them.

Roles, classes and factions show as icons: `internal/emoji/images/<id>.png` (128×128) is built into the bot, uploaded as an application emoji at startup
and used instead of the `emoji` in `game.json`, which stays as the fallback (for an id without an icon, or if the upload fails).
`leader.png` is the party leader's crown, with 👑 as its fallback. A test checks that every role, class and faction has an icon.
A changed image is uploaded again on the next start and the old emoji deleted.

The emojis in the bot's messages (✋ Join, ⚙️ Manage, 🕒 start, ✅ ⏳ 🪑 in the party list, the dungeon types, ⛔ blocks, and the rest) get icons in the same style:
`internal/emoji/images/ui/<name>.png`, drawn by `python tools/icons/draw_ui_icons.py` (needs Pillow; `--sheet out.png` writes a preview next to the role and class icons).
The same script draws the faction icons (`elyos.png`, `asmodian.png`: a sun and a crescent moon, in circles like the classes) and the Brawler's (`brawler.png`, a fist).
`internal/bot/icons.go` maps each emoji to its icon. Messages are written with the emojis, and the icons replace them as they're sent,
in text and on buttons and menu options; placeholders, labels and forms keep the emojis, since Discord can't show custom ones there.

## Data

Everything is stored in SQLite at `data/aion2bot.db` (change it with `DB_FILE`; `/data/aion2bot.db` in the Docker image). The driver is pure Go, so no C compiler is needed.
Newer versions upgrade an older database on start. Posts, profiles, alerts and blocks are kept; ended runs stay in the stats for 90 days.
Gear scores saved before Season 2 are the exception: they say nothing about Combat Power, so the upgrade clears them, and players enter their Combat Power the next time they join or in `/profile`.
Every card still shown, open or ended, is redrawn on start, so it picks up a new version's layout and icons.
On first start, a `data/store.json` from older versions is imported and renamed to `store.json.imported`; servers from it are linked into one network, because older versions shared posts with every server.

## Project layout

```
main.go             startup, .env, database, shutdown
game.json           dungeons, modes, roles and classes
Dockerfile          the release image; compose.yaml runs it
.github/workflows   CI (tests, image build) and releases
internal/config     game.json and .env loading, role/class matching
internal/emoji      role, class, faction, leader and interface icons, uploaded as application emojis
tools/icons         draws the interface icons
internal/lfg        post rules, reserves and rallies, SQLite storage, networks, profiles, alerts, blocks, run history
internal/bot        commands, panels, forms, cross-server sync, shared threads, reminders, alerts, search, your runs, moderation, stats, cleanup
```

Run the tests with `go test ./...`.

> **Note:** `go.mod` pins discordgo to a commit on `master`, because the Label component used for selects inside modals isn't in a tagged release yet (v0.29.0).
