# Macchina Zero guide

Macchina Zero is a link and discussion site for Italy’s hacker community.
Go serves HTML and embeds all assets, templates and Redis scripts in one binary.
Redis is the only database. Redigo is the only non-standard Go runtime dependency.

## Header artwork

The header follows the approximate daylight hours in Rome. While the tab
is visible, `web/sky.js` redraws the sky once a minute. Cloud shapes and
positions come from the time, so they continue across page loads without
cookies or server requests. The original sunset SVG stays in place if
JavaScript or canvas is unavailable.

Run `python3 scripts/art.py` to regenerate the three SVGs and the star
and skyline data in `web/landscape.js`. Add `--check` to compare all four
files byte for byte without writing them. The generator uses the Python
standard library. Go embeds the checked-in files directly.

## Try it locally

Install Redis 6.2 or newer. Use the Go version in `go.mod` (currently 1.27.5).
`make check-go` refuses other local compilers. Run `make test` with `redis-server`
on your PATH. Install Node.js to include the JavaScript tests.
From a clean checkout use `make release` to build a Linux amd64 executable and
the isolated server test binary under `dist/`. The target prints the exact
commit and application SHA256. Use `make release OUT=/absolute/path` for
a different destination. Generated binaries and private site configuration
stay outside version control.

    make demo

Open http://127.0.0.1:8080 and use the temporary operator key printed in your
terminal. The demo uses a private Unix socket and discards its Redis data on
exit. Set PORT to choose another port or REDIS_SERVER to select a Redis binary.
Create a second account in a separate browser profile to try moderation.
The operator is a site founder. Founders of individual communities have no
site-wide privileges.

## Run a persistent instance

    export REDIS_URL=redis://127.0.0.1:6379/0
    make build
    ./macchinazero -founder alice
    ./macchinazero

The founder command creates a new account once. Store its printed access key in
a password manager. There is no email recovery. The server never prints login
keys. A signed-in user can replace a key using the current key. This revokes all
previous sessions. Log in at /login and check reported comments at /review.

Sign-in persists across browser restarts. A successful signed-in HTML page
view after at least a day renews the browser cookie and Redis record for up
to 400 days. There is no fixed end date for returning readers. Background
requests, feeds and anonymous redemption never extend a session. Existing
30-day sessions upgrade on their next page view before they expire.

Renewal preserves the CSRF token for open forms and the original login order.
The browser can retry a lost response with its old cookie until that cookie's
original expiry. Once the new token is presented, the old one has at most
two minutes for concurrent requests. Both require the current session record.
Only digests of bearer tokens are stored. A ninth login evicts the oldest
of eight sessions. Account offers sign-out here or everywhere. Replacing or
recovering the access key revokes all previous sessions.

For a public instance behind a local TLS proxy, preserve Host, overwrite
X-Real-IP with the actual client address and keep the Go listener private.

    ./macchinazero -origin https://macchinazero.com -proxy -backers 9

For systemd socket activation, add `-listen systemd` and pass a single Unix
stream socket. Restrict its permissions to the reverse proxy. The proxy must
replace X-Real-IP on every request, including requests over this socket.

The www alias redirects to the canonical main site with the path and query
intact. Route wildcard DNS and TLS to the same proxy to enable community shortcuts.
For example, apple.macchinazero.com redirects to /s/apple on the canonical
origin. Only the canonical host gets a session cookie. Do not log request
bodies, cookies, pass submissions or sensitive query parameters at the proxy.

Set persistence, backups, ACLs, memory headroom and noeviction on every Redis
instance. Use a private socket, private network or rediss:// with authentication.
Never expose Redis publicly. Keep clocks synchronized. Set a connection limit,
timeouts and traffic filtering at the proxy. The in-process limiter, short
guest cache and bounded request sizes cannot absorb an upstream bandwidth flood.

### Traffic limits and diagnostics

Each process admits 96 simultaneous requests. Each Redis pool allows one
connection per request plus eight for background work. At most 12 requests can serve
discussion pages, including slow writes. Up to 24 more discussions can wait
250 ms for a slot without consuming the general pool. The guest cache keeps up to 64 pages
for five seconds, with a 4 MiB limit per entry and a 16 MiB total budget.
A shared revision invalidates cached content after removal or editing.
Ordinary avatar saves use the five-second expiry. A moderator removing an
avatar invalidates the cache immediately.

Each IPv4 address (or IPv6 /48) gets 300 ordinary requests per minute, including up
to 45 POSTs and four signup proofs. Background reading, mining and inbox
updates use a separate budget of 600 per address and 60 per signed-in
reader. Live previews have their own limits of 600 per address and 180
per editor per minute. Each process tracks up to 16,384 exact sources and as many readers
per minute. Further sources share an anonymous overflow budget that never
produces a source alert. Further readers wait for the next minute.

The server emits a threshold warning for rate limits, 12 login attempts
or 30 votes in a minute. It records a category and a keyed daily source
identifier. No request URL, address, account, cookie or content is logged.
To block dynamic requests from a source for up to 15 minutes, an operator
can run the following command on the private primary using the identifier
from a warning. Use the configured prefix. A shared network can include
innocent readers. The identifier changes at midnight UTC.

    SET mz:blocked:<source> 1 EX 900

## Registration

After the browser solves the signup puzzle, the site displays the access key
on its own page. The reader has 15 minutes to save it and confirm. Only then
does Redis claim the name, consume the proof and issue any welcome gift.
Closing the page before confirmation leaves the name available. The signed
confirmation binds the guest browser, username, key digest and proof digest.
The form sends no plaintext key back to the server. Reposting the same
valid proof in the same browser for the same name reproduces the displayed
key, so a page reload cannot invalidate a saved copy.

Key replacement and recovery use the same save-before-confirm flow. Redis
checks the current key or unspent Telegram code at confirmation. Until then
the old key still works. If login fails after confirmation, sign in with
the saved replacement.

## Telegram recovery

Set MZ_TELEGRAM_TOKEN_FILE to a private file containing the BotFather token.
For example, use systemd LoadCredential and set MZ_TELEGRAM_TOKEN_FILE to
`%d/telegram-token`. Alternatively, set MZ_TELEGRAM_TOKEN directly. Use only
one source. Keep the token out of the command line and version control. The app
uses getMe to discover the bot name and getUpdates for long polling. Use
a dedicated bot without a webhook, with one polling process per token.
The disposable demo never connects to Telegram. No token means the feature
stays off. Normal access keys work during Telegram outages.

1. In Account, choose Set up Telegram recovery. Follow the ten-minute link
   and press Start in a private chat. If Telegram sends just /start, use
   Copy command on the setup page and send the full private command in
   that chat. Only the latest link or command works, once.
2. Enter the eight-digit code and current access key in the original browser
   session. Each private chat can be linked to one account.
3. For a lost key, send /recover to that bot, then open /recover on the site.
   Enter your site username and the code. Save and confirm the new key. All
   earlier sessions and the old key stop working.
4. To change chats, disconnect the current chat in Account using the current
   access key. Then link the new one.

Codes expire in five minutes and are consumed atomically with the change.
Pairing allows five guesses in the original session with the current key.
Recovery uses a random 22-character code with 132 bits of entropy. Failed
guesses cannot invalidate it. Only the linked chat can request a replacement,
at most once a minute. An unlinked chat cannot request a code with
/recover. A bare /start returns instructions without claiming a link.
Help replies are limited to one per chat and twelve overall per rolling
minute. These short-lived counters stay in memory and never gate codes.
Both code messages have a Copy code button and remain protected.
Each poll batch can deliver four replies concurrently with five-second timeouts.
The web form cannot trigger a message. The bot never asks for an access key.
Anyone with control of the linked Telegram account can reset the site key.
Enable two-step verification on Telegram. Redis stores a keyed digest of the
private numeric chat ID, not a username or phone number. The signing secret
also lives in Redis, so protect backups as sensitive data.

An optional external backup monitor can send alerts to one operator.
Set MZ_BACKUP_OPERATOR to the lowercase name of a moderator. Only that
moderator's linked private chat can opt in with `/backupalerts`. This
explicitly stores the numeric chat ID for delivery, separately from
recovery. The linked operator can still remove the destination after
demotion with `/backupalerts off` or by unlinking.

## Public profile and privacy

Account lets a member publish a 160-character plain-text bio and one HTTPS
link. Website labels show the destination host. The server never contacts
that host. Owners can remove either field. A moderator can clear and lock
the profile, or unlock the empty profile. Updates compare the saved version.

The Privacy link opens `/privacy`. Set MZ_PRIVACY_OPERATOR to the lowercase
username of the moderator responsible for private requests. The contact
form works without a login. Only this operator can open `/privacy/requests`
from Account. Review the inbox regularly. Verify identity independently
before responding. Never ask for an access key or a recovery code. Close
completed requests to erase them. Messages expire after 30 days. Change
the designated operator before retiring or demoting that account.

Each operator must review the notice, retention, providers and legal bases
for the actual installation. Set MZ_PRIVACY_CONTROLLER to the public
controller name. MZ_PRIVACY_CONFIRMED=1 includes the reviewed legal bases.
The notice describes the production logging configuration. Adapt it when
hosting elsewhere.

### Export and permanent deletion

The JSON export uses a dedicated POST and requires the current key. It
contains profile and settings, account and reading counters, the last 100
streetcred entries, subscriptions, bookmark and unread IDs and the member's
published contributions. It excludes credentials and recovery identifiers.

Before upgrading an existing deployment, index all legacy account keys with
`macchinazero -index-members`. Supply one Redis key per line from a privileged
SCAN of `mz:u:*` on stdin. The operation is safe to repeat. Stop older
writers or repeat after the upgrade. The app itself needs no SCAN privilege.
New accounts receive a sequence number at registration.

Deletion requires the current key and a ten-minute confirmation bound to
the member, key generation and session. A Redis script immediately retires
the name, revokes access, closes pending proposals and queues cleanup.
The worker uses bounded batches and a durable cursor. It redacts ledger
counterparties, founders, vote and moderation associations, unlists
contributions and deletes original bodies on their own shards. Other
members keep their replies in a read-only discussion. A random receipt
opens `/account/deleted` for 30 days without identifying the former member.

For deployments with backups, mirror the ordered `retired` sorted set
independently of snapshots and authenticate it. Its entries are permanent
HMACs for name reservation. Do not copy the signing secret to receivers.
MZ_ERASURE_MIRROR=1 makes confirmation wait for the highest contiguous
sequence acknowledged by both receivers, stored in `retired-synced`.
Without a mirror the local development setup only checks cleanup.

For recovery, first verify the signed current journal and the backup.
Load the snapshot into an isolated Redis with a private Unix socket, no
TCP listener, no web traffic and no bot. Set REDIS_URL to that socket and
pipe the verified payload to a trusted current build with
`-replay-retirements`. The first line is the site HMAC, followed by one
reservation HMAC per line in sequence order. Only the offline process
needs SCAN. It rejects stale or divergent history, reserves names newer
than the backup and finishes interrupted erasures. Require a successful
exit and SAVE before rebuilding persistence. Test recovery from an older
snapshot before enabling deletion in production.

## Data layout

The primary holds account hashes, hashed session tokens, metadata, counters,
moderation queues, sorted indexes and all streetcred mutations. Lua scripts
validate before debiting. A vote charges immediately. For 60 seconds only
the voter sees the provisional score. Undo removes the pending vote and
refunds it. Afterward, any process can settle a due vote. The same script
updates the public score, ranking and any author payment, then removes the
queue entry. Redis scripts are atomic with respect to other clients.
Redis does not roll back a script that fails partway through.

Bodies are immutable JSON records in 4,096-slot buckets. The store selects
Redis Arrays if ARSET is available on first use and otherwise uses hashes. It
pins that choice per namespace and instance. COMMAND INFO must be permitted for
Array detection. Search indexes up to 16 title words and keeps 500 recent
matches per word. The search form accepts one keyword.

By default everything lives in the primary. To preassign future ranges, set
MZ_RANGES to increasing first story IDs and Redis endpoints. For example,

    export MZ_RANGES='1000001=redis://127.0.0.1:6380;2000001=redis://127.0.0.1:6381'

All replies route by root story ID. Leave existing mappings unchanged. Stop
writers before moving any range, verify and back up the data, and update
every app process together. A range change does not migrate existing bodies.
Body storage precedes publication. An ambiguous timeout can leave an orphan.
Never retry an uncertain payment blindly. Use separate standalone Redis
instances, since the multi-key scripts are not Redis Cluster scripts.

### Private streetcred history

The account page shows the three most recent changes. Open
`/account/streetcred` for the latest 100. The balance column tracks available
streetcred after each change. A proposal hold reduces it immediately.
Opening the community consumes that hold with zero further debit. Cancelling,
withdrawing or expiring a proposal returns the held amount.

The Lua script changing a balance appends the actual signed amount, resulting
balance, time, reason and a short reference to a per-account sorted set.
A sequence orders changes within one second. Upvote rewards omit the voter.
The purchase of an anonymous pass has no reference to its redemption.
History starts at rollout. Direct administrative edits outside the app
bypass this log. Keep it private when handling backups or retiring accounts.

## Reading and syndication

Under `/account#story-links`, choose whether a title opens the article or the
discussion and whether to open a new tab. Link stories default to the article
in the current tab. Text stories always lead to the discussion. The source
address and Open button on a discussion always lead to the article.

Just posted gives the two newest submissions up to ten minutes of extra
visibility on Top. It skips negative scores and stories already in the first
six positions. Its links always open the discussion, honoring the tab
preference. Click × to dismiss the strip in this browser until a newer
submission qualifies. A shortcut never changes the ranking or qualifies for Top RSS.

Public RSS 2.0 feeds each hold up to 50 entries. They ignore sessions, use
stable IDs and support conditional GET with ETags. The site advertises them
via HTML alternate links. A reader may retain its own copy after removal.

| Feed | URL |
| --- | --- |
| New Home stories | `/rss` |
| First appearances on Home Top | `/top/rss` |
| Recent comments | `/comments/rss` |
| Community New and Top | `/s/NAME/rss` and `/s/NAME/top/rss` |
| Replies to one story | `/item/ID/rss` |

The first run seeds each Top feed from its current ranked page and keeps
original publication dates. Later entries use the time they first reach
the top 25, including pins. A per-story timestamp prevents repeats even
after the entry leaves the feed. A comment keeps its ID through a merge.
The original discussion feed redirects to the destination.

Following offers an authenticated OPML download at `/following.opml`.
It lists only the public New feeds of subscribed communities. Anyone with
the file can see which communities the member follows.

### How Top ages stories

Each community ranks its stories independently, with one optional pin
above the ranked list. For age in hours and settled net score `s`, Top
orders by decreasing `weight / (age + padding)^3`. The weight starts at 1.
It is `1 + 4s` for nonnegative scores and `1 / (1 + 4|s|)` for negative
scores. Padding starts at 29 hours. Each of the first eight net points
reduces it by three hours, down to a minimum of five. This lets a few
votes give a new story visibility while limiting its advantage over
established discussions. Small communities can still show unvoted stories.

Redis stores the equivalent timestamp `now + 29h - (age + padding) / cbrt(weight)`
in seconds. At score zero this is exactly the publication time, so these
stories need no refresh writes. Settling a vote updates its story immediately.

Top, New, their RSS feeds and changes to Top refresh the community at most
once per 30 seconds. Each pass considers the first 100 by rank, the latest
100 and another 100 older stories in publication order. The cursor advances
by sequence number and wraps at the end. Deep pages can lag a full sweep.
Redis applies the changes before selecting the page and recording any new
front-page appearances. Idle communities require no scheduled work.

## Pixel avatars

Open `/account#avatar` to edit the current drawing. The editor uses pointer
events for mouse, touch and pen. With the canvas focused, use arrow keys to
move and Space to paint. P, F and I select pen, flood fill and eyedropper.
M toggles mirrored strokes. Ctrl or Command Z undoes a change, Shift redoes
it. Drag the photo or use arrow keys to pan. Shift makes finer adjustments.

The browser checks PNG and JPEG headers before decoding, with limits of 12
MiB, 25 megapixels and 16,384 pixels per side. It resamples the selected crop
to 128 × 128, then reduces each 8 × 8 block in linear light with weights
adapted from [Weber et al.](https://doi.org/10.1145/2980179.2980239).
A bounded lightness adjustment preserves outlines. Palette matching uses
[Oklab](https://bottosson.github.io/posts/oklab/) and optional lightness-only
error diffusion. The two fixed palettes are [Colodore for the C64](https://lospec.com/palette-list/colodore)
and [ZX Spectrum](https://magicpixel.art/palettes/zx-spectrum) with a single
black. They constrain the available colors, without hardware attribute limits.

Only a palette identifier and 256 hex digits describe an avatar. The server
validates that format and constructs inline SVG from constant colors and
integer coordinates. It never accepts a photo, SVG file or custom color.
The default remains username-derived. Restoring it deletes the user hash's
`avatar` field. Anonymous stories keep their separate generated aliases.

A moderator can use **Moderate avatar** on a profile to remove the drawing
and lock editing, or later unlock it. Redis checks roles, locks and the
previous drawing together and invalidates the guest cache on change.
The size limit reduces detail but cannot prevent abusive pixel art.

## Author controls

For 24 hours after publication, authors can edit the title and text of
a story, or the text of a comment. A story keeps its URL and community.
A link may have an empty body. Text-only stories require some text. Each author can make five changes in ten minutes and 20 in
24 hours across all items. Unchanged text consumes no quota and leaves the
guest cache intact. Story deletion has the same deadline and requires an empty
thread, including hidden or deleted comments. Comment deletion has no deadline.
Deleted comments disappear from the thread unless a reply needs the
`[deleted by user]` placeholder. An old permalink to a removed branch
explains the deletion above the comments. Anonymous stories
have no account owner and therefore no author controls.

The comment editor previews changes beside the source, or below it on
a narrow screen. With JavaScript enabled, the browser sends drafts to
`POST /edit/preview` and warns before leaving an unsaved edit. The server
checks the author, version and edit window, renders the draft and discards
it. Previews never consume an edit. Without JavaScript the editor shows
the saved comment. Save publishes changes and returns to the editor.

The primary stores the latest title or comment in `replacement` and an
edited story body in `story_text`, with one version for the whole edit.
An absent body field preserves the original. An empty field clears it. The immutable original stays on its shard. Redis
checks the author, publication time and version in the same script that
changes search results and invalidates caches. Deletion drops the replacement
and queues removal of the original body. The site removes the public byline
and profile entry. Private author metadata remains for inbox cleanup and
pending votes. A deployment that reads originals without applying replacements
would display obsolete content. Keep readers and writers on compatible builds.

## Moderation

Open **Account → Moderators** to manage Home or choose a community.
Home has no founding group, so site founders appoint its moderators
directly. A site founder can revoke a local role in any community.
Both actions have a separate confirmation showing the member and scope.

In a community, open **Moderators** beside Top and New. The original
creator, founding backers and current moderators can nominate a member.
The creator and backers have one vote each. Two distinct founding votes
appoint the nominee immediately. A founder’s nomination counts as a vote.
Self-nominations and self-votes are excluded. Pending votes can be withdrawn
and nominations expire after seven days. Each community can have up to 16
pending nominations and 64 appointed moderators. If fewer than two founders
are available, appointments pause. Site founders can still moderate.

Bylines show MOD only where the author can moderate. Profiles list the
communities a member moderates. **To check** and individual report details
are restricted to the same scope. Even moderators of two communities
cannot move discussions between them. Site founders retain oversight of
all queues, cross-community merges, profiles and avatars. Only the named
operators can use the separate privacy and backup features.

Home and each community have a public **Moderation log**. From the
introduction of the log, the latest 500 decisions per community include
the actor, time, action and affected item or moderator. Cross-community
merges appear in both logs. Reports, nominations and removed text stay
private. Names are resolved by member ID and disappear on account deletion.

The user hash stores one local grant per community. The empty suffix in
`mod:` means Home. The original `mod` field works only with `founder=1`.
Use the forms so roster indexes, permissions and guest caches stay in sync.
The first startup indexes existing reports in batches of 128. Stop older
writers before upgrading. No member receives new privileges during upgrade.

All submissions publish immediately, including anonymous stories. A named
story costs 4 streetcred and a comment costs 1. Posting limits, cooldowns,
duplicate checks and the 14-day window for unpinned discussions still apply. The always-open
comment box and nested replies lock at a zero balance.

Members can react to other people's comments even at zero streetcred.
Choose Love, Fun, Insightful, WTF or Sad. Repeat the same choice to clear it.
Everyone can see the icon and count for each reaction a comment received.
An underline marks your own choice. Open React to change it.
Redis updates the reader's choice and totals together. Reactions have no
effect on balances, votes, ranking or moderation.

Upvotes and comment downvotes cost 2 streetcred. A story downvote costs 3.
The downvote confirmation shows the fee before submitting. Redis checks it
against the item type and records the amount paid for the 60-second refund.
Older votes without a recorded price are refunded at their original cost of 2.

The orange envelope opens unread replies to your comments first. Once
caught up, it opens **To my comments**, including previously read replies.
Only **All replies** includes responses to your stories. Each view shows the story title and
the direct parent comment above each reply. A hidden or deleted parent
shows only a placeholder. Opening the inbox in a visible tab
acknowledges just the IDs on that page. Other views acknowledge individual
replies after scrolling settles. With JavaScript disabled, use the button
to mark that page as read. The browser refreshes the count on returning to
a tab and once a minute while visible.

Redis orders unread replies by publication sequence. The next page starts
before the last sequence shown, so reading a page cannot skip older replies.
On first startup the app builds the direct reply history, upgrades old unread
sets and removes obsolete entries in batches of 128 comments. Stop older writers before upgrading.
Keep all processes on the same inbox format.

Report opens a reason picker. Only an explicit confirmation for the displayed
comment version counts. Cancel sends nothing. Moderators see reason totals
without reporter names. Each accepted report costs 1 streetcred. Three distinct members
reporting a comment put it in **To check** at /review. Set `-reports N` to
choose a different threshold. Authors cannot report their own comments. A
member can file 10 distinct reports per UTC day. Keeping a comment clears its
count. The same reporters can report a new version after an edit. Editing
never clears a pending report or lets one person count twice.

Moderators can also act directly from any discussion. Hiding a comment
preserves the branch and hides its text, including parent previews. Removing
a story unlists the thread and permanently deletes its story body from live
storage. Hidden comments, administrative metadata and historical backups
remain private. A merge moves comments to the destination with their original
IDs, order, nesting and votes. The destination keeps its story and score.
Source permalinks redirect. Body deletion and merges resume after interruption.
The Redis revision invalidates guest caches across workers.

### Pinning a story

Choose **Moderate** on a story, then **Pin to Top** for a Home story or
**Pin to #name** for a community story. Each feed has one independent
slot. A story can only be pinned in the community where it was posted.
The form identifies any story being replaced. Use **Unpin** in the same
place to restore the usual ranking. Pinning is free and leaves votes,
scores, New, Following and search unchanged.

The Redis `pins` hash maps Top feed names to story IDs. A single script
reads the pin and rank, moving the story to the first position across
pages without rewriting the sorted set. The moderation script checks the
current role, story version and previous pin before committing. Editing
the title or text, removing, deleting or merging away a story clears its pin.
A discussion stays open while pinned. Removing the pin
restores the original deadline, 14 days after publication. Voting on
each story or comment still closes 14 days after that item was posted.

### Optional moderation model

To label reported comments, set MZ_MOD_URL to the full chat-completions
endpoint, MZ_MOD_MODEL to the model name and optionally MZ_MOD_KEY to a
bearer token. Use HTTPS or loopback. The endpoint receives reported comment
text. Check the provider’s retention policy before enabling it. Model labels
are advisory. Only a moderator can hide content or dismiss a report.

### Anonymous passes

An anonymous pass costs 12 streetcred. Issuance and redemption are separate,
and redemption does not look up the session. A random alias replaces the
author. No account link is saved on the story. Network records, operator
access, timing and the writing itself can still identify a person. A pass is a
bearer secret and can be used once within 30 calendar days (UTC).

## Product defaults

The launch pool contains 1,000 welcome gifts of 42 streetcred. A network
can claim up to three in a rolling 24-hour window. The signup script claims
a gift atomically after registration checks pass. Other registrations start
at zero and can earn immediately through reading. Posting,
voting, anonymous passes and founding a community have no account-age or
posting-history requirements. Costs and rate limits still apply.

A signed-in reader can mine 5 streetcred after ten minutes of active
reading and a proof of work bound to their account. Redis caps the award
so the balance plus any community holds stays at or below 100. The browser
shows the amount confirmed by Redis, even if another tab spent streetcred
while the proof was running. A vote counts toward mining activity only
when it settles. Pending, undone and refunded votes do not count.

An operator can grant a balance above the regular earning limit of 255
without changing roles. Such a balance is spendable and vote refunds still
work. Earning resumes once the balance falls below the limit.

The site explains prices and limits at /about. Home is a community of its
own. Only stories submitted to Home appear in its Top, New, Just posted
and story RSS feeds. On upgrade, the server removes legacy duplicates from
those indexes before serving requests. Each community keeps its own stories,
pins and rankings. Following combines the latest stories from up to 32
subscriptions. Search and recent comments span all communities.

A valid /s/name shows the community, its pending proposal or an invitation.
The public directory lists communities for 30 days after opening or their
latest story. Replies and edits do not restart the clock. Unlisted communities
keep their URLs, subscriptions and submission forms. A new story relists them.

Opening a community takes ten votes by default. The creator casts the first
vote and needs nine other members (`-backers 9`). Upgrading with the new
default raises outstanding three-person proposals to ten without changing
votes, holds or start times. Other targets stay as proposed.

Each member can have three open proposals and start five per UTC day,
including cancellations. The creator and each backer reserve 8 streetcred.
The creator can cancel and refund everyone. Backers can withdraw their own
vote. If the threshold is reached within seven days, the community opens,
the payments become final and the ordered list of founders stays public.

Pending funds count toward earning and transfer limits. The seven days run
from the original proposal time, including for pending proposals at upgrade.
Withdrawing a vote does not reset the clock. Redis stores the membership
without a TTL so a restart cannot lose a refund. The maintenance loop refunds
expired proposals in batches. The same deadline check also runs on writes.
At startup, older proposals retain their original times and past payments
become holds once. Older binaries cannot settle holds or safely process
cancellations. Keep all writers on this version or newer.

Thread ranks top-level comments and each group of replies independently.
Go computes `(score + 1) / (age in hours + 24)^1.2` when rendering the page,
using settled votes. Negative scores sort last by net score. Exact ties
preserve publication order. Reactions and votes on descendants have no
effect on a parent's rank. Redis keeps the original publication sequence.

Outside the discussion, each comment has a **context** link that opens
the full thread at that comment. Timestamps link there in every view.
Newest lists replies in reverse publication order.
Since last visit uses a browser-local publication sequence, without a server
read-history table. Story and comment permalinks show the entire discussion
in one page. Redis reads use batches of 100 comments. Large responses
stream once they exceed the 4 MiB guest cache limit.

### Text formatting

Story text, comments and their previews share a small Go renderer. HTML
is escaped. The first 16 link candidates per body share a validation
budget. Further links stay visible as plain text.

* Use `[label](https://example.com)` for a named link. Labels are plain
  text. Bare HTTP and HTTPS URLs also become links. Links inside code
  stay literal.
* Use `**bold**` and `*italic*` on one line. Unmatched stars, multiplication
  and stars inside words stay literal. Escape punctuation with a backslash
  before a star, greater-than sign, backtick or another backslash.
* Start a line with `>` for a quotation. Use single backticks for inline
  code. Indent a line by four spaces or surround a block with lines of
  three backticks. A missing closing fence keeps the rest of the text
  inside the block. Code preserves stars, backslashes and URLs literally.
* Add `C` or `c` to an opening fence for basic C highlighting. Strings,
  comments, keywords, directives and numbers get color. Highlighting stops
  after 128 spans per body. Other languages use plain code blocks.

### Proof of work

A worker solves chained 16-bit SHA-256 generalized birthday puzzles. Signup
uses 96 rounds, rising to 192 after three registrations from the same
network in a UTC hour. Redis enforces the minimum when the key is confirmed.
Prefetching cheap tickets cannot bypass the increase, and other networks
keep their own difficulty. Reading uses six rounds.
Increasing the round count keeps the solver's peak table size constant.
Each proof tree has eight leaves. The server authenticates the difficulty,
purpose, owner and issue time, then verifies each tree and the chain.
The work raises the cost of automation. A sufficiently resourced attacker
can still solve puzzles and rotate networks.

There is no global signup cutoff. Redis caps registrations at eight per
IPv4 /24 or IPv6 /48 per UTC hour. Hourly counters use rotating keyed
digests. The separate welcome limit stores only the latest three grant
timestamps and serial numbers under a keyed network digest for 24 hours.

## Tests

    make test
    REDIS_SERVER=/path/to/another/redis-server make test

Tests launch isolated Redis processes and never use REDIS_URL. Node.js enables
the avatar tests in JavaScript and the tests that run the browser worker
against the Go verifier. Production does not require Node.js. No frontend
installation or bundle step is needed.
