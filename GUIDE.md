# Macchina Zero guide

Macchina Zero is a link and discussion site for Italy’s hacker community.
Go serves HTML and embeds all assets, templates and Redis scripts in one binary.
Redis is the only database. Redigo is the only non-standard Go runtime dependency.

## Appearance

The sun or moon in the navigation bar and Theme in the footer open the
same three choices. System follows the device as it changes between light
and dark. Light and Dark override it for this browser. Returning to System
removes the override. Changes apply to open tabs without reloading them.

The site and offline page follow the device color scheme even without
JavaScript. When scripts are enabled, `web/theme.js` applies any saved
override to the page and browser theme color before the stylesheet loads.
Miniere always uses its own dark theme. The skyline follows the site clock.

## Header artwork

The header centers its seasonal daylight cycle on local noon. Two cached
scripts load in order in the page head so the sky is drawn before the
first paint, even on a long thread. While the tab is visible,
`web/sky.js` normally redraws the sky once a minute. Cloud shapes and
positions come from the time, so they continue across page loads without
cookies or server requests. The original sunset SVG stays in place if
JavaScript or canvas is unavailable.

From December 8 through January 6 (site time), the same clock adds snow,
a decorated tree and a strand of lights between street lamps. Adjust
`decemberStart` and `januaryEnd` in `web/sky.js` to change the dates.
On the first visit of the season a comet reveals the snowy skyline.
The browser stores the season's starting year in `mz:christmas` and removes
it on the first ordinary header after the holidays. The next December
still gets a fresh entrance if the browser skipped the intervening months.
Reduced motion or unavailable local storage skips the entrance. At each
seasonal midnight a shooting star crosses the header for one minute,
advancing once a second. With reduced motion the star stays still.

Three events run from 00:00 until 06:00 site time. Santa crosses the sky
on December 25, fireworks light up the new year on January 1 and La Befana
flies over Rome on January 6. Presents stay under the tree from December 25
through January 6. Every five-minute window throughout the season has
a 1 in 1,000 chance of a UFO sighting. The renderer hashes the time so
all visitors see the same encounters, even across reloads.

Run `python3 scripts/art.py` to regenerate the header, skyline data, icons,
launch screens, social image and card background. Add `--check` to compare the generated
files byte for byte without writing them. The generator uses the Python
standard library. Go embeds the checked-in files directly.

## Site language

Use `-lang it` on first startup or when creating the first founder for
Italian. The default is English (`-lang en`). The first server startup
stores the selection in Redis. A later startup flag never overrides a
saved language. Home founders can change it under Account → Site settings
for all readers. Changes are recorded in the Home moderation log.
A request uses one language for the entire response, including streamed
comments. Changing it invalidates cached listings, discussions and RSS
across workers. An installed app picks up the translated offline page
when the browser activates the updated service worker.

The server embeds `locales/en.json` and `locales/it.json`. Use a key that
identifies the context, for example `{{t "feed.replies"}}` in HTML or
`q.lang.text("title.submit_to", where)` in Go. Prefer whole phrases, keep
format arguments in the same order and give singular and plural forms
separate keys where needed. English is the fallback. Only translate site
text. Keep user content, identifiers, commands and URLs intact.

For browser messages, mark an English string literal with a comment such
as `/*t:copy_link*/'Copy link'`. The server checks the matching
`script.copy_link` entry and quotes the chosen text as JSON when building
the scripts at startup. Bump affected asset versions for changes to those
messages. Go and Lua validation errors use the English text of an `error.*`
entry as their lookup value. Run `make test` to check both catalogs.

## Site time zone

Use `-timezone Europe/Rome` on first startup or when creating the first
founder to use Italian time, including daylight saving. The default is UTC,
independent of `-lang`. The first server startup saves the zone in Redis.
On an existing site, Home founders can change it under Account → Site
settings. Restarting with a different flag leaves the saved choice intact.
A change is logged and invalidates cached pages and feeds. Reload an open
page to pick up the new clock.

The server and settings form share `locales/timezones.txt`, containing UTC
and the sorted location names from the IANA time zone database's `zone.tab`.
The site clock drives displayed dates, drafts, feeds, the skyline and
holiday events. Daily allowances reset at local midnight, even on a short
or long day. Changing zones preserves the current counters until the next
midnight. A date-only anonymous receipt keeps its original date. Elapsed
intervals such as a 24-hour window keep their original duration.

## Installation and link previews

The footer offers **Install Macchina Zero** when the browser supplies a
native prompt or supports the iOS Home Screen instructions. It stays
hidden in standalone mode. The manifest
starts a standalone window at Home and offers New, Replies, Following and
Submit shortcuts on supporting platforms. Android builds its launch screen
from the manifest icon and background color. On Apple devices the site
links the portrait and landscape PNGs matching the screen's pixel dimensions.
Unlisted sizes and iPad multitasking windows may use the system default.
The OS controls the duration. The site adds no delay to navigation.

On platforms that support incoming web shares, choose Macchina Zero in
the system share sheet. A read-only GET to `/share` fills the Home submission
form with a link and optional title. The shared text may contain the URL.
It never becomes the story body. Review the fields and submit explicitly.
The app does not fetch the link or replace a stored draft.

In the installed app on touch devices, pull down from the top of a reading
page. Release when the ring around the computer above the header closes.
An earlier release cancels the gesture. Refresh in the footer works without
a gesture. Pulling ignores edited fields, open dialogs, selections and pinch
zoom. Writing and key recovery screens have no refresh shortcut. Ordinary
browser tabs keep their own reload controls. Miniere reserves gestures on
the game surface for play, including its own two-finger camera zoom.

After five minutes in the background, the installed app checks for new
stories or comments once when it returns. On first-page feeds and threads,
a dismissible count offers a manual refresh. The check reads existing
publication indexes and never replaces an open page automatically.

After an online visit, supported browsers install `/sw.js`. It includes
the offline page and its artwork. When a page navigation fails to reach
the server, Retry reloads the original URL, including filters and comment
anchors. Ordinary HTTP responses, including errors, pass through unchanged.
The worker never stores visited pages or queues submissions. Clearing site
data removes the worker until the next online visit.

Public pages include a canonical URL, description, Open Graph and X Card
tags. The home page describes the site in JSON-LD. Non-anonymous stories
with text also include discussion markup. Forms, personal feeds, errors,
removed stories and empty pages after page one have no social tags and
carry a noindex directive.
Comment links retain their fragments and share the story preview.

`/robots.txt` points crawlers to the sitemap index at `/sitemap.xml`.
Each approved community and Home have their own sitemaps with up to 512
live stories per file. These use canonical discussion URLs, including
for stories that link to other sites.

The 1200 × 630 PNG endpoints `/card/item/ID.png`, `/card/s/NAME.png` and
`/card/u/NAME.png` read the current public record without loading the
viewer’s session or fetching external URLs. The pixel alphabet covers
English and Italian. Titles with unsupported characters use the default
skyline image and retain their original text in the metadata. External
services may retain their own copies after an edit or removal.

## Try it locally

Install Redis 6.2 or newer. Use the Go version in `go.mod` (currently 1.27.5).
`make check-go` refuses other local compilers. Run `make test` with `redis-server`
on your PATH. Install Node.js to include the JavaScript tests.
From a clean checkout use `make release` to build a Linux amd64 executable and
the isolated server test binary under `dist/`. The target prints the exact
commit and application SHA256. Use `make release OUT=/absolute/path` for
a different destination. Generated binaries and private site configuration
stay outside version control.

The server fingerprints the embedded web files at startup. The existing
header and chat polls carry this fingerprint in `X-MZ-Release`. Idle
reading pages refresh when the header is visible and the version changes.
Chat checks its own poll, including when the installed app resumes.
A draft, an open dialog or reading earlier lines defers the refresh.
Chat and its imported modules use the same release in their URLs so the
browser can cache them without mixing versions. Editors and Miniere games
stay on their current version until navigation.

    make demo

Open http://127.0.0.1:8080 and use the temporary operator key printed in your
terminal. The demo uses a private Unix socket and discards its Redis data on
exit. Set PORT to choose another port or REDIS_SERVER to select a Redis binary.
Create a second account in a separate browser profile to try moderation.
The operator is a Home founder. Founders of individual communities have no
site-wide privileges.

## Run a persistent instance

    export REDIS_URL=redis://127.0.0.1:6379/0
    make build
    ./macchinazero -founder alice
    ./macchinazero

The founder command creates a new account once. Store its printed access key in
a password manager. There is no email recovery. The server never prints login
keys. Replacing a key requires the current key or a passkey. This revokes all
previous sessions. Log in at /login and check reported stories and comments at /review.

Sign-in persists across browser restarts. A successful signed-in HTML page
view after at least a day renews the browser cookie and Redis record for up
to 400 days. There is no fixed end date for returning readers. Background
requests, feeds and legacy pass redemption never extend a session. Existing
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

Allow up to 1,204 KiB of URL-encoded POST data at the proxy on `/submit`,
`/edit` and `/anonymous`. Allow 512 KiB on `/chat/sync` for multipart image
messages. Keep chat request bodies in memory at the proxy and disable
response caching for `/chat/image/`. Keep other routes at 32 KiB. Each four-byte
Unicode character can require twelve bytes on the wire. The server accepts
four large or chunked form requests at once, with eight waiting slots.
The normal 4,000-character comment limit also applies to comment edits.

For a restricted Redis user, allow `HMGET` and `ZMSCORE` on the primary
before upgrading. Hash-backed body shards also need `HMGET`. The app uses
these read commands to fetch profiles, reader state and comment bodies in
batches of up to 256 replies. The stored data format is unchanged.

### Traffic limits and diagnostics

Each process admits 96 simultaneous requests. Each Redis pool allows one
connection per request plus eight for background work. Discussions and RSS
share 12 slots and a queue of 24. Social preview images have four separate
slots and a queue of eight. Each slot covers the response write. Requests
can wait up to 250 ms before entering the general pool.

Each process can reuse up to four discussion buffers of at most 4 MiB each.
`make bench` starts a private Redis server. It measures HTML generation,
uncached reads with rendering, and guest cache hits including Redis checks.

Each worker caches up to 64 public responses for five seconds, with a 4 MiB
limit per entry and a 16 MiB total budget. Eligible pages are the first
Home Top, New and Comments pages, canonical discussions, public RSS feeds
and sitemaps, including the index.
Signed-in HTML and HTML with a query string always bypass this cache.

Workers check the site revision and one feed or discussion revision in
the same Redis round trip as the network block check. A comment updates
its discussion and its community's Comments feed, including RSS. A new
story updates Top and New. The sitemap index refreshes when a community
opens or a story is published or unlisted. Editing or removing a story also
refreshes its discussion and Comments. Replacing a pin updates both discussions.
Scores, reactions, listing counts and ordinary avatar changes can lag by
five seconds. Moderator grants and removals, avatar locks and account
retirements invalidate all pages. Update all workers together when moving
from the old single revision. Missing counters start at zero.

Home admins and Home founders can open **Server info** in the
footer at `/server`. The user and community counts come from the site
indexes. Redis memory covers the entire primary. To enable it on a
restricted Redis account, grant `+memory|stats` on the primary. Without
this grant the other figures remain available.

Cache counts cover the responding worker since startup. The hit rate
divides hits by all hits and misses for cacheable responses. Redirects,
errors and oversized pages are excluded. A cold miss means the page was
absent, including after eviction. Expiry takes precedence over a revision
change. The counters contain no reader identities or paths.

Each IPv4 address (or IPv6 /48) gets 300 ordinary requests per minute, including up
to 45 POSTs and four signup proofs. Background reading, mining and inbox
updates use a separate budget of 600 per address and 60 per signed-in
reader. The preview endpoint for older editor tabs allows 600 requests
per address and 180 per editor per minute. Each process tracks up to 16,384 exact sources and as many readers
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

## Passkeys

Signup still gives every member an access key. Keep it safe. After joining,
follow the optional setup link or open **Account → Security and data →
Passkeys**. Confirm with your access key and choose where to save the passkey
when the browser asks. The site assigns a name such as **Passkey 1**. Open
that entry to rename it. Each account can have up to eight passkeys, including
synced passkeys and compatible security keys.

On `/login`, choose a passkey from the username field’s autofill suggestions.
The username and access key form works without JavaScript and in browsers
without passkey autofill. To confirm a sensitive action with the access key
instead, uncheck **Confirm with a passkey**. Each confirmation applies only
to that form submission. The first passkey requires the access key. Adding
another, renaming or removing one requires either credential.

Removing a passkey disables it for every device that shares it. Delete the
saved copy separately in your password manager. If a device is lost, also
use **Log out everywhere** to end existing sessions. Signing out or replacing
the access key keeps passkeys. If you change the list of passkeys while a
passkey-authorized key replacement is pending, start the replacement again.
Telegram recovery and account closure revoke all passkeys.

The hostname from `-origin` is the WebAuthn relying party ID. Set a stable
HTTPS origin and preserve its exact scheme, hostname and port at the proxy.
After moving to a different hostname, sign in with the access key and register
a new passkey. Old entries remain removable in Account. For local testing,
use `-origin http://localhost:8080`
or `DEMO_HOST=localhost make demo` and open [localhost:8080](http://localhost:8080).
Numeric IP origins use access keys only. A disposable demo forgets credentials
on exit, so remove test passkeys from your provider afterward.

The server requires user verification and discoverable credentials. Redis
holds single-use challenges for up to five minutes, plus public credential
records, names and usage dates. The server never receives a private key,
device PIN or biometric sample. Keep the existing Redis signing secret
when migrating data. It also derives the stable account handle for passkeys.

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
2. In the original browser session, enter the eight-digit code and confirm
   with your access key or a passkey. Each private chat can link to one account.
3. For a lost key, open /recover on the site. Follow the bot link and press
   Start or send /recover from the Telegram account you linked.
   Enter your site username and the code. Save and confirm the new key. All
   earlier sessions, passkeys and the old key stop working.
4. To change chats, disconnect the current chat in Account using the current
   access key or a passkey. Then link the new one.

Codes expire in five minutes and are consumed atomically with the change.
Pairing allows five guesses in the original session after credential verification.
Recovery uses a random 22-character code with 132 bits of entropy. Failed
guesses cannot invalidate it. Only the linked chat can request a replacement,
at most once a minute. A repeat request shows the remaining wait and leaves
the current code intact. An unlinked chat gets setup instructions. A bare
/start or /help returns instructions without claiming a link.
Informational replies are limited to eight per chat and sixty overall per
rolling minute. These in-memory limits never gate codes or confirmations.
Both code messages have a Copy code button and remain protected.
Each poll batch can deliver four replies concurrently with five-second timeouts.
The web form cannot trigger a message. The bot never asks for an access key.
Anyone with control of the linked Telegram account can reset the site key.
Enable two-step verification on Telegram. Redis stores a keyed digest of the
private numeric chat ID, not a username or phone number. The signing secret
also lives in Redis, so protect backups as sensitive data.

An optional external backup monitor can send alerts to one operator.
Set MZ_BACKUP_OPERATOR to the lowercase name of a Home founder. Only that
founder's linked private chat can opt in with `/backupalerts`. This
explicitly stores the numeric chat ID for delivery, separately from
recovery. The linked operator can still remove the destination after
demotion with `/backupalerts off` or by unlinking.

## Public profile and privacy

Public profiles open on **Show all**, with signed contributions listed
newest first. Choose **Stories** or **Comments** to filter the list.
**Your contributions** in Account keeps the combined history. On the first startup
after upgrading, the server builds the two profile indexes in resumable
batches of up to 128 contributions, using IDs and publication order without
copying bodies.

Account lets a member publish a 160-character plain-text bio and one HTTPS
link. Website labels show the destination host. The server never contacts
that host. Owners can remove either field. Only a Home founder can clear
another member's bio and website together and lock both fields. Unlocking
them lets the member edit them again. It leaves both fields empty.

The Privacy link opens `/privacy`. Set MZ_PRIVACY_OPERATOR to the lowercase
username of the Home founder responsible for private requests. The contact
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

The JSON export requires a dedicated POST with an access key or passkey. It
contains profile and settings, account and reading counters, the last 1,000
streetcred entries, subscriptions, bookmark, mention and unread IDs and the member's
published contributions. It includes passkey names and dates, and excludes
credentials and recovery identifiers.

Before upgrading an existing deployment, index all legacy account keys with
`macchinazero -index-members`. Supply one Redis key per line from a privileged
SCAN of `mz:u:*` on stdin. The operation is safe to repeat. Stop older
writers before indexing and keep them stopped until upgrades finish. The app itself needs no SCAN privilege.
New accounts receive a sequence number at registration.

On the first start with profile filters and domain search, the server builds
separate story and comment indexes from each member's public history. It
also reads live story URLs from the body shards and indexes up to 500 recent
stories per normalized domain. Both jobs run in batches before serving
requests. They resume from `upgrade:profile-feeds` and `upgrade:domains`
in Redis after an interruption.

Deletion requires an access key or passkey and a ten-minute confirmation bound to
the member, key generation and session. A Redis script immediately retires
the name, revokes access, closes pending proposals and queues cleanup.
The worker uses bounded batches and a durable cursor. It redacts ledger
counterparties, founders, vote and moderation associations. New closures
retain all live stories and the comments covered by the seven-day rules,
including posts less than seven days old. Each gets a separate random
byline. Older jobs retain their recorded scope. A random receipt
opens `/account/deleted` for 30 days without identifying the former member.

For deployments with backups, mirror the ordered `retired` sorted set
independently of snapshots and authenticate it. Its entries are permanent
domain-separated HMACs for name reservations, the scope of each retirement
and individual story and comment removals. Receivers never need the signing secret.
MZ_ERASURE_MIRROR=1 makes confirmation wait for the highest contiguous
sequence acknowledged by both receivers, stored in `retired-synced`.
Without a mirror the local development setup only checks cleanup.

For recovery, first verify the signed current journal and the backup.
Load the snapshot into an isolated Redis with a private Unix socket, no
TCP listener, no web traffic and no bot. Set REDIS_URL to that socket and
pipe the verified payload to a trusted current build with
`-replay-retirements`. The first line is the site HMAC, followed by one
marker per line in sequence order. Only the offline process needs SCAN.
It rejects stale or divergent history, replays individual removals, reserves
names newer than the backup and finishes interrupted erasures. Always use
a version that supports story recovery. Older builds ignore the additional
markers and can restore bylines or erase retained posts. Require a successful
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
Array detection. Search indexes up to 16 title words and the hostname of
the submitted URL. Each index keeps the 500 newest matches. On the first
startup after upgrading, the server reads existing stories from the body
shards in batches of up to 128 IDs. It saves progress on the primary and
resumes after a restart.

By default everything lives in the primary. To preassign future ranges, set
MZ_RANGES to increasing first story IDs and Redis endpoints. For example,

    export MZ_RANGES='1000001=redis://127.0.0.1:6380;2000001=redis://127.0.0.1:6381'

All replies route by root story ID. Leave existing mappings unchanged. Stop
writers before moving any range, verify and back up the data, and update
every app process together. A range change does not migrate existing bodies.
Body storage precedes publication. An ambiguous timeout can leave an orphan.
Never retry an uncertain payment blindly. Use separate standalone Redis
instances, since the multi-key scripts are not Redis Cluster scripts.

### Miniere multiplayer

The three queues each hold one open group. A waiting player's seat expires
after eight seconds without a heartbeat. Starting the game, debiting all
entries and saving the shuffled roster happen atomically. Game snapshots
last 15 minutes after the last committed move. Online results last two
minutes and practice results last 90 seconds. A revision
check protects turn changes and prize payments against retries. The public
queue endpoint returns only the three occupancy counts.

For compatible binary updates, restart only the web service. Keep the
systemd socket, Redis and the signing secret in place. SIGTERM ends the
disposable movement streams promptly while ordinary requests finish.
The browser reconnects and reads the current turn revision and chat cursor.
Seats, deadlines, queues and entry charges stay in Redis. No lobby pause
is needed. Changes to the match format must still read in-flight rooms
and accept requests from already-open tabs.

Existing game requests update each seat's last contact time in the room.
At handoff, a player silent for at least ten seconds can be replaced for
that turn by the next connected teammate. The normal rotation is preserved.
Without a substitute the scheduled player gets the full 45 seconds. A
covered turn or a turn with no contact counts as one offline miss. Three
consecutive offline misses forfeit that seat. Any new contact resets the
count. Presence updates never extend the room lifetime or advance the board.

For live movement, allow the application Redis user `+publish +subscribe`
on `&mz:miniere:1:live:*` (substitute the configured key prefix for `mz:`,
including `test:` in a restricted test database). The reverse proxy must
honor `X-Accel-Buffering: no` for `POST /miniere/watch`. Each stream uses
one dedicated Redis connection for up to ten seconds before rechecking the
session and seat. Up to 48 streams run outside the ordinary request pool.
The stream relays validated movement, board revisions and chat sequence numbers.
The normal turn endpoint remains authoritative and clients fall back to
polling if streaming is unavailable.

All players in a match share one chat. `POST /miniere/chat` checks the current seat
and turn in Redis for both reads and sends. The shooter stays locked
through the retreat. Each player can send three messages in a burst,
then one every three seconds. Each message holds up to 160 characters.
The list `mz:miniere:1:chat:<match-id>` keeps the last 100 messages.
It expires with the room, two minutes after a result or 15 minutes after
the last move for an abandoned game. Reading and sending never extend
these deadlines. Chat text stays out of Pub/Sub and the match history.

Allow the application Redis user `+xadd` on `mz:miniere:1:matches` before
enabling paid games. The app does not need stream read permissions. Integration
tests also use `+xrange` on the test prefix.

Each completed online match appends one entry to this untrimmed stream in
the same Lua operation that pays the winners and updates the leaderboard
(`mz:miniere:1:elo`, a sorted set). Practice, canceled queues and rooms that
expire without a result are unrated. No backfill is needed. The stream ID
gives the finish time. To read a UTC interval as an operator, use inclusive
Unix milliseconds. For example, to read the first 100 results on 1 January 2027
UTC, run `XRANGE mz:miniere:1:matches 1798761600000 1798847999999 COUNT 100`.
Continue using `(last-id` as the exclusive lower bound.

`started` is Unix seconds (0 if unknown). `seed`, `turns`, `reason` and
`winner` describe the board and outcome (0 Gold, 1 Blue, -1 draw).
`seats` contains comma-separated `member-number:initial-Elo:delta` triples,
alternating Gold and Blue. A zero member number means unavailable. Bit 0
of `out` is the first seat, bit 1 the second and so on. Set bits identify
forfeited team seats. Watch the stream size as part of normal Redis capacity
planning. No moves, usernames or session identifiers are logged here.

Elo starts at 1,200 with K = 32. Expected score is
`1 / (1 + 10 ^ ((opposing mean - own mean) / 400))`. We round K times
the difference between actual and expected scores to the nearest integer.
The actual score is 1, 0.5 or 0 for a win, draw or loss. A player who forfeits
scores 0 regardless of their team's result. Expectations use pre-match
ratings, and changes apply to the latest rating even if a player left and
started another match.

### Private streetcred history

The account page shows the three most recent changes. Open
`/account/streetcred` for the latest 1,000, in pages of 50. The balance column
tracks available streetcred after each change. A proposal hold reduces it immediately.
Opening the community consumes that hold with zero further debit. Cancelling,
withdrawing or expiring a proposal returns the held amount.

The Lua script changing a balance prepends the actual signed amount, resulting
balance, time, reason and a short reference to a capped Redis list per account.
A sequence orders changes within one second. Upvote rewards omit the voter.
Anonymous charges record the local date without a post reference.
History starts at rollout. Direct administrative edits outside the app
bypass this log. Keep it private when handling backups or retiring accounts.

When upgrading from sorted sets, verify a fresh backup and the member
index first. Grant the app LPUSH, LTRIM and LSET on its own keys. With old
writers stopped, startup copies up to 100 existing receipts per member in
batches of eight, checks each sequence and compares each row byte for byte.
Only then does a second pass remove the old sets. Both passes resume from
`upgrade:ledger`. Earlier discarded receipts cannot be recovered. The list
grows to 1,000 as new transactions arrive. After conversion, never start a
sorted-set writer on the new database. Fix forward once writes resume.

### Public spending total

The account hash holds one cumulative `spent` counter. Final charges increase
it in the same Redis script as the payment. Votes count at settlement and
proposal holds count when the community opens. Transfers include the fee.
Anonymous posts, refunds, free actions and incoming payments add nothing.
Old pass charges stay in existing totals because subtracting them could
identify buyers. Deleting content doesn't undo its cost. Loading a profile
never reads transaction history.

Stop old writers before upgrading. The second version of the spending
migration runs once at startup and resumes from `spent:upgrade`. It skips
complete counters and temporarily indexes retained receipts for accounts
with missing history. It matches them against signed publications, paid
story extensions, opened communities and surviving settled votes.
Redis needs `HLEN` to check the size of each vote hash before reading it.
The limit of 4,096 now applies to voters per item, regardless of site size.

The migration keeps the higher of the existing and reconstructed totals,
then deletes its temporary indexes. It never changes balances, rewrites
receipts or attributes anonymous posts to members. Expired votes, erased
records and charges without receipts can still leave gaps. Older reports
were sometimes free, so a report alone cannot prove a payment. Profiles
show the number alone. The private account export retains `SpentPartial`.

## Home chat

Set `MZ_CHAT_REDIS` to a separate, private Redis socket to enable
`/chat` and the Home speech bubble. The site and Miniere do not depend
on the chat instance. Only `-demo` falls back to the main database.
Use a dedicated memory-only instance with no TCP listener, no replication,
no snapshots or AOF, no slow log and no backups. For example, with a
private runtime directory readable by the site service group:

```
port 0
unixsocket /run/mzchat/redis.sock
unixsocketperm 660
dir /run/mzchat
save ""
appendonly no
maxmemory 256mb
maxmemory-policy noeviction
slowlog-log-slower-than -1
slowlog-max-len 0
user default reset on nopass ~mz:chat:* -@all +ping +time +eval +evalsha +exists +expire +pexpireat +set +get +del +hget +hmget +hincrby +hset +hdel +zcard +zremrangebyscore +zscore +zadd +xrange +xrevrange +xadd +xtrim
```

The main database indexes up to 32 recent public story IDs in `chat:news`.
The first Home Top appearance is recorded along with the RSS marker.
Seeding and community feeds are excluded. The client sends the last news
revision so the titles are resolved only when the index or stories change.

Signed-in readers poll `POST /chat/sync` every two seconds while visible.
Each operation checks the session, CSRF token and Home ban. One request
returns at most 48 stream events. The initial page and older pages read
backward, reconnects resume after the newest observed event. The room
counts one visit per account over a 45-second window. The existing game
lobby check carries the five-minute activity indicator.

Signed-in members can always read and save the room unless banned.
Joining debits 1 streetcred and sets `chat-pass:<name>` on the main
database in one Lua call. The value is the expiry in Unix milliseconds.
The eight-hour TTL never slides. Only an explicit purchase after expiry
can start a new window. Sending, reacting and voting require this pass.
Home moderators retain their removal tools without one.

Personal mutes are free, including in read-only mode. The site stores up to
256 names per member in `chat-muted:<name>`. The member’s own revision
travels with the news revision so ordinary polls need no list scan. The
client hides muted messages, skips alerts and completion, and excludes them
from text downloads. The room still counts muted members in presence and
votes. Account export includes the list and account closure clears it.

The room checks who wrote the selected message and counts active pass
holders in `chat:participants`. Each score expires at the earlier of the
heartbeat deadline and the end of the pass. Only accounts already
participating at the start of a vote can support it. The main database
holds one two-minute ballot, with
a fixed threshold of half the initial active count rounded down plus one
(minimum two). Each vote and its one-point charge are atomic. On passage,
the voters are cleared, the room displays the result for eight seconds
and the account loses Home chat access for one hour. The initiator and
target each have a ten-minute cooldown in that role.

Long messages cost three points above 480 characters or three nonempty
lines after whitespace normalization. Rate limiting precedes charging.
The room deduplicates sends by account and nonce. The main database
deduplicates charges by an opaque payment identifier for one hour.
These are independent writes. If a response is lost, retry the same draft
in the same tab. No message content is stored with payments or votes.

The `mz:chat:history` stream keeps the latest 1,000 message IDs. A send
atomically trims the oldest ID and deletes its hash, including reactions
and any attached picture. The browser orients one image (up to 20 MiB)
and shrinks it to at most 1024 pixels on its longest side before sending it.
The server checks the JPEG dimensions before decoding and encodes a clean
JPEG and a thumbnail from pixels. Their combined limit is 141 KiB per
message, under 138 MiB of image payload for a full room. Polls carry only
dimensions. The two sizes are served on demand after checking room access.
The ordinary pass, caption pricing, send limits and moderation rules apply.

Moderator removal deletes the message hash and stores only a removal flag
in its place. The room shows “Message removed” without a name or avatar
until that slot leaves history. A separate bounded stream,
`mz:chat:updates`, carries 4,096 message and change notifications so reaction
traffic cannot displace history. A client that misses the entire update
stream fetches a fresh page. The old timed stream contributes only IDs,
and its hashes retain their original deadlines. A chat Redis restart empties
the room. A site process update preserves the room and pending games.

The @ picker uses the last ten minutes of messages, fetching earlier pages
as needed. Selecting a speaker or clicking a nickname links that mention
to one message ID. Each message can point to up to eight earlier lines.
The chat script checks authorship on write and read. Removing a source
or dropping it from history leaves a plain mention. No quote is stored.

## Reading and syndication

Search accepts a single title word. Focus the empty field to choose a filter,
or type one directly. Use one filter at a time.

- `site:example.com` matches the submitted URL only. Case, ports and a
  leading `www.` are ignored. Use `site:blog.example.com` for that subdomain.
- `author:marta` shows the public stories posted under that username,
  newest first. It uses the same index as the profile's **Stories** tab.

Under `/account#story-links`, choose whether a title opens the article
(the default) or the discussion. If you choose **Comments**, the domain
beside the title links to the article. Text stories always lead to the discussion.
The source address and Open button on a discussion always lead to the article.
**Open external links in** controls whether articles on other sites open
in the same tab (the default) or a new tab. Macchina Zero links always
stay in the current tab.

Just posted gives the two newest submissions up to ten minutes of extra
visibility on Top. It skips negative scores and stories already in the first
six positions. Its links always open the discussion in the current tab.
Click × to dismiss the strip in this browser until a newer
submission qualifies. A shortcut never changes the ranking or qualifies for Top RSS.

Public RSS 2.0 feeds each hold up to 50 entries. They ignore sessions, use
stable IDs and support conditional GET with ETags. The site advertises them
via HTML alternate links. A reader may retain its own copy after removal.

| Feed | URL |
| --- | --- |
| New Home stories | `/rss` |
| First appearances on Home Top | `/top/rss` |
| Recent comments on Home stories | `/comments/rss` |
| Community New and Top | `/s/NAME/rss` and `/s/NAME/top/rss` |
| Community comments | `/s/NAME/comments/rss` |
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
`avatar` field. Anonymous stories and comments use generated aliases.

Only a Home founder can use **Moderate avatar** on another member's profile
to remove the drawing and lock editing, or later unlock it. This lock is
independent of the bio and website lock. Redis checks roles, locks and the
previous drawing together and invalidates the guest cache on change.
The size limit reduces detail but cannot prevent abusive pixel art.

## Author controls

For 24 hours after publication, authors can edit the title and text of
a story, or the text of a comment. A story keeps its submitted URL and community.
A link may have an empty body. Text-only stories require some text.
There is no edit quota. Unchanged text leaves the guest cache intact.
Authors can delete comments for seven days and stories for seven days
only before the first comment. A hidden or deleted comment still counts.
After seven days **Remove my name** detaches a story or comment for free.
Each gets a separate random byline. Existing links, scores, reactions,
text and replies remain. Author controls, future rewards, profile and inbox
links go away. This cannot anonymize details in the text itself. Anyone
can request removal of personal data via the private form on **Privacy**.

The existing seven-day agreement covers earlier comments. There is no
additional acceptance step for stories. Before acceptance, older comments
without the archive flag retain their previous deletion rights unless the
member already extended the rules to them. Privacy requests, export and
account closure remain available. The retirement journal records the
applicable scope for restores.

Deleted comments disappear from the thread unless a reply needs a
placeholder. It shows a shared ghost avatar, the label `deleted comment`,
the original posting time and the settled score with voting disabled.
When a linked comment has no surviving replies, the browser can ask
the server to explain its deletion above the comments. Anonymous stories and comments
have no account owner and therefore no author controls.

On Submit and Edit story, **Expand editor** opens writing mode.
The compact form stays available without JavaScript. Preview, Markdown
download and draft recovery all run in the browser. Writing mode keeps
one new draft per account and community in local storage. Edits use a
separate draft per account and story. If the published version changes,
the editor offers to download the older draft to avoid overwriting newer
work. Drafts expire after 30 days, checked on visits. Drafts are plain text. Anyone with access to
that browser profile may be able to read them. Disabling autosave removes
the current local copy. Explicit logout clears drafts in this browser.

The editor saves after a second of inactivity and when the page is hidden.
If another tab changes that draft, autosave pauses. The writer can download
the text or explicitly replace the other version. Publishing a quick link
in a fresh compact form leaves a saved article untouched. After review,
the editor posts the same form with `X-Fragment: story`. It clears the
matching draft only after receiving the permalink and a 201 for a new
story or a 204 for an edit. Compact submissions and comments use the same
receipt mechanism. The browser sends a random key with each new submission.
For five minutes Redis matches identical retries from that form to the
published item so a dropped response cannot cause another charge. The
temporary key contains no text or account name. Editing the form or
reopening the page can start a new submission.
Failed requests keep the editor open. Check the story
or discussion before retrying an uncertain save. No write is replayed
automatically when the connection returns.

Signed-in comment and reply boxes keep a local draft per account and
parent for seven days, including text that may be posted anonymously.
The text returns automatically in the same box without opening closed
replies. Clearing the box removes its draft. Logout clears all local drafts.
Imported duplicate-link text and pass redemption forms are excluded.
A confirmed comment (201) clears only the matching draft.

The comment editor previews changes beside the source, or below it on
a narrow screen. Each input updates the preview locally. Only Save sends
the draft to the server, which checks the author, version and edit window.
The browser warns before leaving an unsaved edit. Saving or undoing back
to the original changes the heading and button to **Saved**. Without
JavaScript the editor shows the saved comment and still accepts edits.
Older tabs can still use the read-only `POST /edit/preview` endpoint.

The primary stores the latest title or comment in `replacement` and an
edited story body in `story_text`, with one version for the whole edit.
For stories longer than 5,000 characters, the regular body contains only
the first 1,000 characters and an ellipsis. Listings and RSS use this
opening. A single `i:<id>:article` key on the primary holds the complete
current text for the discussion, editing and export. The publication and
edit scripts update it atomically with the price. Shortening below the
long-story threshold, removal, merging and account erasure delete that key.
Older binaries only see the opening. Upgrade all readers and writers
together before accepting long stories.

An absent body field preserves the original. An empty field clears the
text of a link. The original body or opening stays on its shard. Redis
checks the author, publication time and version in the same script that
changes search results and invalidates caches. Deletion drops the replacement
and queues removal of the original body. The site removes the public byline
and profile entry. Private author metadata remains for inbox cleanup and
pending votes. A deployment that reads originals without applying replacements
would display obsolete content. Keep readers and writers on compatible builds.

## Founders

Open **[info] → Manage founders** in the community or use the founders
link in its footer. For Home, choose **Account → Moderation → Home founders**.
The header, forms, alerts and log identify the community.

A community's creator and backers become its initial founders. Founders
can moderate and vote on roles in their own community. Home founders and
Home admins moderate everywhere. Only Home founders can transfer streetcred
and vote on roles in Home. A Home role gives no extra vote in another
community. Election grants no streetcred, access
to the named operator’s privacy inbox or access to the host.

Each community can have one open founder ballot at a time. The candidate
receives a private header link to accept or decline. They can withdraw
consent before the decision. The proposer can withdraw the proposal. Each
action requires the member’s access key or a passkey. A sole founder’s
nomination counts as approval and takes effect immediately on acceptance.
In all other cases the proposer votes separately.

Only current founders of that community vote. A vote is final. Two thirds
of the whole group must vote in favor, rounded up. For example, one
founder needs one vote, two need both, three need two, and nineteen need
thirteen. The limit is 20 founders per community.

With at least three founders, choose **Propose removal** beside another
founder's name. The subject can see the proposal but cannot vote or veto
it. Two thirds of the remaining founders must approve, rounded up. With
three founders both others must vote in favor. With four, two of the
other three must approve.

Choose **Step down** to resign immediately. Confirm with your username
and your access key or a passkey. The last founder must appoint a successor first.
Role changes appear in the affected community’s moderation log.
Home founder changes end previous sessions. Leaving Home’s founding
team removes site-wide powers and the backup alert subscription.
The account, balance and independent community roles stay intact.
If the named privacy operator leaves, configure another founder as the
operator to restore access to the privacy inbox.

The result is decided once everyone eligible has voted and any required
acceptance has arrived, or after seven days. No consent means no
appointment. A change to the electorate cancels the open vote. A nominee
changing their key cancels an invitation, but a founder changing their
key cannot cancel their own removal vote. The maintenance loop settles
expired ballots. After a further day of downtime an unsettled ballot
expires without changing roles.

Redis holds aggregate counts and a per-round HMAC marker for each voter,
without a table of individual choices. The site shows neither counts nor
voter names. Small groups can still infer votes from the outcome. An
operator with access to Redis, persistence files or backups could correlate
writes. The live ballot is deleted at closure.

## Moderation

Home moderators (Home founders and Home admins) can moderate Home and every
community. A community appointment applies only in that community. Both
admins and founders can moderate stories and comments, edit community
descriptions, review reports and appeals, and issue warnings and bans
where they moderate. An admin appointment gives no vote on roles.

When signed in, choose **Admins** in the Home footer to see the Home team.
In a community, open **[info] → Admins**. Admins and founders also have an
**Admins** shortcut under **Account → Moderation**. Only current founders
of that scope can propose adding or removing an admin. Review the member
and community before confirming.
The proposal counts as one approval. A strict majority of all founders
must agree within seven days. One founder can decide alone, two need
both approvals and ten need six. Approvals may be withdrawn until a
majority agrees. The public log shows the result without naming voters.
A change to the electorate closes pending proposals. Each community can
have up to 16 simultaneous admin proposals (three per founder) and 64
appointed admins.

Bylines show MOD where the author has a moderation role. Profiles distinguish
site-wide moderation from direct community appointments. Home moderators
can review all report queues. Other moderators can see reports only in their
own communities. Only Home founders can merge stories across communities,
lock another member's bio, website or avatar, or change the site language
and time zone. The privacy inbox and backup alerts each require a separately
designated Home founder.

Home and each community have a public **Moderation log**. From the
introduction of the log, the latest 500 decisions per community include
the actor, time, action and affected item or moderator. Cross-community
merges appear in both logs. Reports, nominations and removed text stay
private. Names are resolved by member ID and disappear on account deletion.

Under Account → Moderation → Moderate users, select a scope and search for
an exact username. An empty scope means Home, distinct from /home. Alternatively
open Moderate on a story or comment and choose Moderate user. Contributions
without a named author cannot be used to identify an account. The private
Banned users list is ordered by the latest ban, 25 members per page.

On another member’s profile, local moderators see warning counts, ban
status and history links for their communities. Home moderators see Home
and communities with retained cases. Reasons and appeals stay on the
private case page. Only Home moderators can distinguish a deleted profile
from an unknown username at `/u/<name>`. The retirement journal has no
deletion dates. Account closure removes the member from the banned list
and deletes their private cases. Public card entries omit the recipient.

Yellow cards expire individually after 90 days. Three in one scope become an
automatic seven-day ban. A direct red can be timed or permanent. Home bans
cover every community and Miniere. Staff cannot sanction themselves. Refer
local staff conduct to Home moderators and Home admin conduct to Home
founders. Remove a Home founder through the existing governance process.
Confirmation expires in ten minutes. A different moderator reviews appeals.
Even a permanent ban allows reading, account management, privacy reports
and appeals under **Account → My moderation notices**. A Home ban stops
streetcred mining, removes waiting Miniere seats and forfeits active ones.

The public log records the moderator, hour, category, action and duration.
Keep personal details out of custom reasons. Only the member and authorized
moderators see those. The cleanup worker removes private cases 190 days
after expiry, revocation or a later appeal. Permanent bans remain until
revoked or the account closes. Expiry is enforced within each write even
when the cleanup worker is stopped. At startup a resumable pass over card
IDs indexes communities with retained cases in batches of 64. The last
case removed from a community also removes its entry for that member.

The user hash stores local moderation rights in `mod:<community>`,
with an empty suffix for Home. Local founders have value `founder`.
Home founders retain the original `mod=1` and `founder=1` flags.
Use the forms so roster indexes, permissions and guest caches stay in sync.

Before upgrading, take a snapshot and stop older writers. Startup seeds
active teams from the original founding records in batches of eight
communities. Original credits stay public after resignation or removal.
Existing admins retain their role. Old two-approval nominations close
and can be proposed again under the new rule. Once upgraded, use a
compatible build for rollback. Older builds use historical credits as
voting rights and cannot read the new admin ballots.

All submissions publish immediately, including anonymous stories and comments.
A comment costs 1 streetcred. A named story costs 4 for up to 5,000
characters, 6 up to 20,000, 8 up to 50,000 and 10 up to 100,000.
A URL in the URL field limits accompanying text to 5,000 characters.
The title is separate. The editor counts Unicode code points after
normalizing line breaks and trimming surrounding whitespace. The server
recalculates the price. A missing or mismatched quote for an increase
returns the draft for confirmation. On edits the author pays only the
difference above the highest tier already paid, stored in `story_paid`.
Shortening gives no refund. Anonymous posting stays at 12.

Within each community, including Home, submitting the same URL within
24 hours opens the existing discussion for free. No vote or comment is
sent. A one-use draft bound to the browser session and target story expires
after one minute in Redis. The discussion shows the submitted text in the
top-level comment box, with the original title, link and text available
separately under **Publish separately**. A long draft stays intact so the
writer can shorten it to the 4,000-character comment limit.

Use a separate story only for serious problems with the original title or
text. Confirmation preserves the byline and checks the link, community and
original story revision. The usual posting price, limits and cooldowns apply
only when publishing. The new story becomes the destination for subsequent
submissions. A removed discussion stays unavailable for the rest of the window.

Redis maps a community and normalized URL digest to the story ID for
24 hours from publication. The index ignores host case, common trackers
and simple section anchors, but preserves hash routes, query order and
unrecognized query fields. Old global reservations are checked against
the original URL before a vote. No index rebuild is needed.

Posting limits, cooldowns and the 14-day window for
unpinned discussions still apply. The always-open comment box and nested
replies lock at a zero balance.

Members can react to other people's comments even at zero streetcred.
Choose Love, Fun, Insightful, Thank you, WTF or Sad. Repeat the same choice to clear it.
Everyone can see the icon and count for each reaction a comment received.
An underline marks your own choice. Open React to change it.
Redis updates the reader's choice and totals together. For thread ranking,
Love, Fun, Insightful and Thank you each add 0.25 points. WTF and Sad are neutral.
Reactions leave the displayed score, balances and moderation unchanged.

Upvotes and comment downvotes cost 2 streetcred. A story downvote costs 3.
The downvote confirmation shows the fee before submitting. Redis checks it
against the item type and records the amount paid for the 60-second refund.
Older votes without a recorded price are refunded at their original cost of 2.

Each voter can reward the same author twice per site day across stories and
comments. Once the voter reaches that limit, further votes still affect the
score but do not advance rewards. Anonymous stories and comments earn nothing. Each
qualifying comment upvote pays 1 streetcred.

A named story earns 1 streetcred for each of the first four qualifying
upvotes, then 1 for every two through vote 12, then 1 for every four
through vote 28. This gives a maximum of 12, or 2 to 8 after the posting cost.
Only a completed reward uses a daily slot. Redis keeps the number of
rewards in `paid` and any progress toward the next point in
`reward_progress`. Existing stories continue from their old reward count.
Votes beyond the former cap receive no retroactive credit.

The orange envelope opens **Unread** for mentions, replies to your comments
and new top-level comments on stories you follow. Once caught up, it opens
**My comments**, including unanswered signed comments.
Each page has up to ten conversations ordered by your comment or its latest
incoming direct reply, whichever is newer. Each shows up to three replies
and links to the full discussion. Reactions are visible without moving a
conversation or creating alerts. **All replies** includes mentions and
responses to your stories, comments and posts you subscribe to. Unread and
All replies group direct replies on the current page under their original
comment. A hidden or deleted parent shows only a placeholder. Opening the
inbox in a visible tab
acknowledges just the IDs on that page. Other views acknowledge individual
replies after scrolling settles. With JavaScript disabled, use the button
to mark that page as read. The browser refreshes the count on returning to
a tab and once a minute while visible.

Public HTTP and HTTPS URLs in story bodies, comments and replies can
display the page title, hostname and a small icon. The editor keeps the
original URL. Story titles, the separate story URL, code and labeled
Markdown links keep their usual behavior.

Public links to this site show the current title and site icon on the
first page load. A comment link displays the story title and still jumps
to that comment. The server resolves these references locally, including
the www alias and community shortcuts. Private pages and missing or
removed destinations remain plain links.

Publishing or adding an external link starts a background lookup. The server
requests the page and favicon without cookies, a referrer, the URL fragment
or the surrounding text. The destination can see the request. Avoid
publishing private or one-time links. Pasting, saving a local draft, reading
a page and retrying an accepted submission never start external lookups.

Each post can have up to eight previews. Public URLs share titles across
posts. Favicons are shared by icon URL and stored as 16×16 PNGs. A cache
hit is visible immediately. Otherwise the link remains clickable and the
preview appears on a later page load. Removing the last reference releases
the cached data. The original text and link destination stay unchanged.

A title is fresh for seven days and an icon for 30 days. Sharing the URL
again or adding a reply to its discussion can refresh older results in the
background. Discussion checks are coalesced for an hour. Where supported,
the server uses ETag and Last-Modified to avoid downloading unchanged data.
A temporary failure keeps the last good preview. Further attempts require
new activity after a delay that starts at an hour and doubles up to a week.
Three consecutive HTTP 404 or 410 responses remove the missing title or
icon. A missing title leaves a plain link.

On the first start after this upgrade, a background worker scans existing
public posts and comments from newest to oldest in batches of 32 IDs. It
uses the current text, skips hidden and deleted content, and saves its
position in Redis under `upgrade:previews` with the site key prefix. Zero
means the scan is complete. A restart can repeat an unfinished batch
without duplicating stored previews. Active discussions take priority over
older batches. Maintenance yields to new posts and starts at most one
external lookup every two seconds across all workers, including the
optional favicon requests as part of that lookup.

For new posts each process allows up to 12 external lookups per account and
40 per source per minute. Its in-memory queue holds up to 12 jobs alongside
four active lookups. Queueing and fetching together have a four-second
limit. Concurrent requests for a page or icon share the lookup across
processes. Only public destinations on default web ports are eligible,
including redirects and icons. Deployments should also restrict outbound
network access to public web addresses at the firewall.

Type `u/nickname` in a post body or comment to link to a member. Story
titles always use plain text. The editor suggests the person you’re replying
to, then the story’s author and other participants. Each contribution can
mention up to 16 different usernames. Only existing accounts are linked.
The author receives no self-notification.

Use `s/retro` to link to a community or active proposal. The editor suggests
your subscriptions first, then communities you created or help run as a
founder. Community links never send notifications.

Shortcuts work at the beginning of a line or after whitespace. Type
`@nickname` for a person or `#retro` for a community. Use `s/` for names
starting with a digit. Suggestions are filtered locally. Tap a suggestion,
use the arrow keys and Enter, or type the full name even if it is absent
from the list. Email addresses, URLs and code are skipped.

**Mentions** keeps the posts and comments that mention you. A direct reply
or subscription that also mentions you appears once in **Unread**. Editing
a contribution updates its mentions. Unchanged mentions stay read. Hiding
a comment hides its mentions, and restoring it preserves read status.

Choose **Subscribe** beside RSS above the comments on another member’s
post. Future top-level comments from others appear in **Subscribed**
and **All replies**, newest first. They also turn the envelope orange and
appear in **Unread** until you read them. Existing subscriptions start
receiving alerts at upgrade without replaying older comments. Choose **Unsubscribe** on the story or go to
**Subscribed → Manage subscriptions** to remove those responses from
the inbox. Subscribing again starts fresh. You can follow up to 64 stories
at a time, independently of community subscriptions. Subscriptions are private
and apply to the selected post only. A merge ends updates on the source
post. Subscribe to the destination to follow its discussion.

Redis orders unread replies by publication sequence. The next page starts
before the last sequence shown, so reading a page cannot skip older replies.
The first startup builds the activity and per-comment reply indexes in
resumable batches of 128 item IDs. It preserves read receipts. Anonymous
comments never enter an author’s activity index. Stop older writers before
upgrading and keep all processes on the same inbox format.

Report opens a reason picker on stories and comments. Only an explicit
confirmation for the displayed version counts. Cancel sends nothing.
Moderators see reason totals without reporter names. A privacy report is free and goes
straight to the human queue. It cancels pending automatic screening. A
previous report may already have started screening. Other reports cost
1 streetcred. The limit of 10 reports per member per site day covers
stories and comments together.

For other reasons, reports from three different members put a story or comment in **Review reports**
at /review. A header bar links moderators to their communities’ pending
items. Home moderators can switch between **All communities**, Home and
each community with pending items. **View in context** opens the original discussion.
**Keep** clears the reports and returns to the same queue.
Set `-reports N` to choose a different threshold. Authors cannot report
their own signed posts. The same reporters can report a new version after
an edit. Editing never clears a pending report or lets one person count twice.

Moderators can also act directly from any discussion. Hiding a comment
preserves the branch. A `moderated comment` placeholder shows the ghost
avatar, posting time and settled score. Its body explains that a moderator
hid the comment. The author and text stay private while hidden.

Choose **Moderate → Unhide comment** on the placeholder to restore the
latest text at its original position in the discussion, feeds and inboxes.
The community log records both actions. Author-deleted comments cannot
be restored.

Removing a story unlists the thread and permanently deletes its body from live
storage. Hidden comments, administrative metadata and historical backups
remain private. A merge moves comments to the destination with their original
IDs, order, nesting and votes. The destination keeps its story and score.
Source permalinks redirect. Body deletion and merges resume after interruption.
Each merge batch refreshes both discussions and the affected feeds across workers.

### Pinning a story

Choose **Moderate** on a story, then **Pin to Top** for a Home story or
**Pin to /name** for a community story. Each feed has one independent
slot. A story can only be pinned in the community where it was posted.
The form identifies any story being replaced. Use **Unpin** in the same
place to restore the usual ranking. Pinning is free and leaves votes,
scores, New, Following and search unchanged.

The Redis `pins` hash maps Top feed names to story IDs. A single script
reads the pin and rank, moving the story to the first position across
pages without rewriting the sorted set. The moderation script checks the
current role, story version and previous pin before committing. Edits to
the title or text preserve the pin. Removing, deleting or merging away
a story clears its pin.
A discussion stays open while pinned. Removing the pin
restores the original deadline, 14 days after publication. Voting on
each story or comment still closes 14 days after that item was posted.

### Keeping a story off Top

Choose **Moderate → Keep off Top** on a Home or community story. Unpin
it first if necessary. The story leaves its own Top ranking, Top RSS
and Just posted. New, Following, search, the discussion and voting keep
working as usual. Edits and new votes cannot put it back on Top.

Find it again in New or the public moderation log. **Moderate → Allow
on Top** restores its rank using its original age and current score.
An existing Top RSS entry keeps its original date and position in the
feed history. Both decisions appear in the same community’s log.

### Optional moderation model

To label reported stories and comments, set MZ_MOD_URL to the full
chat-completions endpoint, MZ_MOD_MODEL to the model name and optionally
MZ_MOD_KEY to a bearer token. Use HTTPS or loopback. The endpoint receives
the reported text and any story title and URL. Check the provider’s
retention policy before enabling it. Model labels are advisory. Only a
moderator can hide content or dismiss a report.

### Anonymous posting

Signed-in members can post a story, comment or reply for 12 streetcred total.
The publish script checks the same cooldowns and daily limits as a named
post, debits the member and publishes under a fresh random alias. The item
stores only the alias as author. The private receipt omits the item ID,
alias and time of day. Public spending and publication counts stay unchanged.

Anonymous posts have no author controls, rewards or inbox. Replies to named
parents still reach those authors. The server sees the account during
publication. Activity records, transaction order, persistence logs, timing
and writing style can identify a person.

Pass sales have ended. Previously issued passes remain redeemable once
until their original 30-day expiry at `/anonymous` (optionally with
`?sub=name`) or `/anonymous/comment?parent=ID`. These legacy routes ignore
the session and never charge again. The old receipt links to redemption
until expiry. Anonymous activity advances the mining clock to the start
of the site day if it was earlier.

An older release cannot read the new `anonymous` receipts and may publish
a new form under a real name. After enabling writes, keep the byline
validation and receipt decoder in any rollback build.

## Product defaults

New accounts on macchinazero.com start with 0 streetcred. Members earn
their first 5 streetcred after ten minutes of active reading while signed
in and can spend them as soon as the server accepts the proof.

Mining and settled story and comment upvotes share a limit of 100 earned
streetcred per account per site day. Spending does not replenish it. Gifts,
transfers, refunds and released holds are excluded. Capped upvotes still
affect scores without advancing story rewards. The first startup counts
that day's retained mining and upvote receipts in batches. Later awards
update the day and amount on the account in the same script as the payment.

Each mining reward requires ten minutes of active reading and a proof of
work bound to the account. Redis checks the balance when it accepts the
proof. A balance of 0–9 earns 5 streetcred, 10–49 earns 2, and 50–99 earns
1. Mining pauses at 100. Crossing a tier keeps the full reward, subject to
the remaining daily allowance. The browser shows the actual amount credited.

The mining balance includes proposal holds and pending vote charges.
The short-lived `voting:<name>` hash tracks pending IDs and their total
so the reading checks never scan a member’s votes. Settlement and undo
remove each charge. Only settled votes count as activity.

After at least one full day without reading, posting, commenting or settling
a vote, the first reading signal sets a one-time wait of 10 minutes times
2 raised to the number of full days away, capped at seven days (21h 20m).
Reading time accumulates during the wait. The account’s `returning` flag
keeps the `next` deadline fixed across tabs and interrupted visits until
a proof pays out. The next reward needs just ten more minutes of active
reading unless the reader goes away for another full day.

An operator can grant a balance above the regular earning limit of 255
without changing roles. Such a balance is spendable and vote refunds still
work. Upvote rewards can resume when the balance falls below the limit
if the account still has room under the daily cap.

The site explains prices and limits at /about. Home is a community of its
own. Only stories submitted to Home appear in its Top, New, Just posted
and story RSS feeds. On upgrade, the server removes legacy duplicates from
those indexes before serving requests. Each community keeps its own stories,
pins and rankings. Following combines the latest stories from up to 32
subscriptions. After the first subscription, Communities opens a menu with
Macchina Zero, Following, the member’s subscriptions and a link to the
public directory. Unlisted communities stay in the menu. Search spans all
communities. Each Comments tab and its RSS feed stay within that community.

On a community page or in one of its discussions, Top, New, Comments and
Submit stay in that community. The masthead returns to Home. The submission
URL carries the destination through login and anonymous posting. Stop older
writers before upgrading. At startup the server partitions the old site-wide
Comments index once, in batches of 128, leaving only Home comments in it.

A community labelled `/name` lives at `/s/name`. That address shows the
community, its pending proposal or an invitation to start one.

Search on **Browse all communities** matches the beginning of any open
community’s name, regardless of activity. It ignores case and accepts
`music`, `/music` or `/s/music`. Results are alphabetical, 25 per page.

**Popular communities** lists up to 500 communities with a story in New
from the past seven days, ordered by total posts and then by name.
Replies and edits do not restart the clock. Unlisted communities keep
their URLs, subscriptions and submission forms. A new story lists them again.

Redis indexes a name when the community opens and updates the popularity
indexes when a story enters or leaves New. The newest remaining story
sets the activity date, and the size of New gives the count.
The first startup rebuilds these indexes in batches of 32 communities.

Proposals with more votes appear first, with newer proposals first on
ties. Opening a community takes ten votes by default. The creator casts
the first vote and needs nine other members (`-backers 9`). The maximum is
19 backers plus the proposer. Upgrading with the new default raises
outstanding three-person proposals to ten without changing votes, holds or
start times. Other targets stay as proposed.

Each member can have three open proposals and start five per site day,
including cancellations. The creator and each backer reserve 8 streetcred.
The creator can cancel and refund everyone. Backers can withdraw their own
vote. If the threshold is reached within seven days, the community opens,
the payments become final and the ordered list of founders stays public.
The proposer and all remaining backers automatically subscribe at opening.
Founders already following 32 communities keep their existing subscriptions.
Unsubscribing later leaves the public founder list intact.

Pending funds count toward earning and transfer limits. The seven days run
from the original proposal time, including for pending proposals at upgrade.
Withdrawing a vote does not reset the clock. Redis stores the membership
without a TTL so a restart cannot lose a refund. The maintenance loop refunds
expired proposals in batches. The same deadline check also runs on writes.
At startup, older proposals retain their original times and past payments
become holds once. Older binaries cannot settle holds or safely process
cancellations. Keep all writers on this version or newer.

Thread ranks top-level comments and each group of replies independently.
Go adds the reaction weights to the vote score when rendering the page.
It computes `(score + 1) / (age in hours + 24)^1.2` for nonnegative scores.
Negative totals sort last by score alone. Exact ties keep
publication order. Reactions and votes on replies affect only those replies.
Redis keeps the original publication sequence.

Outside the discussion, each comment has a **context** link that opens
the full thread at that comment. Inside the discussion, nested replies
have a **parent** link to the comment they answer. In Thread, clicking
a timestamp highlights just that comment and updates the address bar
without moving the page. In other views it opens the full thread there.
Newest lists replies in reverse publication order.
Since last visit uses a browser-local publication sequence, without a server
read-history table. Story and comment permalinks show the entire discussion
in one page. Redis reads use batches of 100 comments. Large responses
stream once they exceed the 4 MiB guest cache limit.
Sharing, folding branches and the Since last visit link work while comments
are still arriving. The browser records the visit after parsing the thread.

On discussion pages only, the share button beside the bookmark opens
**Copy link** and, when supported, **More options** for the device’s share sheet.
Story links open the discussion. Comment links point to the exact reply
in the full thread, even when shared from a filtered view.

Comment permalinks end in `#cID`. The browser jumps to the comment and
guests can share the cached story page. If a comment is missing, JavaScript
retries once with `?focus=ID` so the server can check that it belonged to
this story and show the deletion notice. Older links with `?focus=` still
work. Without JavaScript, a fragment pointing to a deleted leaf opens
the thread without that notice.

Story addresses use `/item/ID/title_in_lowercase`. Only the numeric ID
identifies the story. The server derives up to 80 ASCII characters from
the current title, folding Italian accents and separating words with
underscores. Numeric links and old titles redirect to the current address
without storing a title history. The numeric path remains canonical for
empty slugs, the reserved word `rss` and surviving discussions of erased
stories. Thread feeds stay at `/item/ID/rss` and RSS identifiers stay fixed.

### Text formatting

Go renders published content and escapes HTML. The live preview follows
the same rules using DOM text nodes. The server checks the first 128 link
candidates in a story and the first 16 in a comment. Further links stay
visible as plain text.

* In stories, use `## Heading`, `### Subheading`, numbered lists
  (`1. First`, `2. Second`) and `---` on a line by itself for a divider.

* Use `[label](https://example.com)` for a named link. Labels are plain
  text. Bare HTTP and HTTPS URLs also become links. In
  `(https://example.org/Go_(language)).`, the link includes the parentheses
  around `language`. Links inside code stay literal.
* Use `**bold**`, `*italic*` or `_italic_`, and `***both***` on one line.
  Unmatched delimiters, multiplication and underscores inside words stay literal.
  A backslash escapes a star, underscore, plus, minus, greater-than sign,
  backtick or another backslash.
* Start each bullet with `*`, `-` or `+` followed by a space. Indent a
  bullet by one to three spaces for a single nested level. Use one line
  per item. A blank line or a line without a bullet ends the list.
* Start a quote with `>`. The following lines of text stay in the quote,
  even if you omit `>`. Leave a blank line before your reply for a short
  gap. Use `>` on a line by itself to keep a blank line inside the quote.
  Lists, code blocks, story headings and dividers start their own blocks.
* Use single backticks for inline code. Indent a line by four spaces or
  surround a block with lines of three backticks. A missing closing fence
  keeps the rest of the text inside the block. Code preserves stars,
  backslashes and URLs literally.
* Add a language to the opening fence for basic syntax highlighting.
  Supported names include `c`, `cpp` or `c++`, `go`, `javascript` or `js`,
  `typescript` or `ts`, `python` or `py`, `java`, `rust` or `rs`, `sh` or
  `bash`, `sql` and `json`. Names are case-insensitive. Unknown languages
  stay plain. The editor and server share the same rules and stop coloring
  after 2,048 spans in a story or 128 in a comment.

### Proof of work

A worker solves chained 16-bit SHA-256 generalized birthday puzzles. Signup
uses 96 rounds, rising to 192 after three registrations from the same
network in a site clock hour. Redis enforces the minimum when the key is confirmed.
Prefetching cheap tickets cannot bypass the increase, and other networks
keep their own difficulty. Reading uses six rounds.
Increasing the round count keeps the solver's peak table size constant.
Each proof tree has eight leaves. The server authenticates the difficulty,
purpose, owner and issue time, then verifies each tree and the chain.
The work raises the cost of automation. A sufficiently resourced attacker
can still solve puzzles and rotate networks.

There is no global signup cutoff. Redis caps registrations at eight per
IPv4 /24 or IPv6 /48 per site clock hour. Hourly counters use rotating keyed
digests. The separate welcome limit stores only the latest three grant
timestamps and serial numbers under a keyed network digest for 24 hours.

## Tests

    make test
    REDIS_SERVER=/path/to/another/redis-server make test

Tests launch isolated Redis processes and never use REDIS_URL. Node.js enables
the avatar tests in JavaScript and the tests that run the browser worker
against the Go verifier. Production does not require Node.js. No frontend
installation or bundle step is needed.
