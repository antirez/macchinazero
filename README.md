# Macchina Zero

[Macchina Zero](https://macchinazero.com) is a link and discussion site for
Italy’s hacker community. Readers can follow communities, catch up on new
replies in long threads and spend *streetcred* to post, vote or start a community.

Go renders the HTML on the server. One binary embeds the templates, static
assets and Lua scripts. Redis is the only database.

## Try it locally

Install Go 1.27.5 (the exact version in [go.mod](go.mod)) and Redis 6.2 or
newer. With `redis-server` on your PATH, run

```sh
make demo
```

Open [127.0.0.1:8080](http://127.0.0.1:8080) and sign in as `operator` with
the temporary access key printed in your terminal. Ctrl+C stops the demo
and discards its private Redis database. To try [passkeys](GUIDE.md#passkeys),
use `DEMO_HOST=localhost make demo` and open [localhost:8080](http://localhost:8080).

For the Miniere game, run `make miniere` and open
[the arcade](http://127.0.0.1:8080/miniere). Practice is free. For an online match,
sign in with the printed demo keys in 2, 4 or 8 separate browser profiles.
Choose a size and press **Play online** in one window. In the others, click
**Join** in the corresponding **Players waiting** row.
The server splits larger groups into two random teams. Tap a team's health
bar to see the roster. Teammates alternate turns with their four miners.

The queue stays open while the browser keeps checking in. Two rising notes
announce an arrival, falling notes signal a departure, and a double beat
followed by a chord starts play. Cancel before the start to avoid a charge.
Each player has 45 seconds to fire. A missed turn passes to the other team.
While connected you can miss any number of turns. Reopen Miniere to rejoin
after a disconnect. Three consecutive turns missed offline forfeit your
seat. In team matches a connected teammate takes an offline player's turn
at handoff. The server checks deadlines on requests from any player.
After 15 minutes without a game update the match expires without a payout.

Walk with **← →** and aim with **↑ ↓** or click. **Enter** jumps forward,
**Backspace** jumps backward, and **Q** and **E** jump left and right.
You can jump or use the rope once per turn. Press **R** or **9**, aim
up at a rock face or overhang, and press **Space** to hook on.
Swing with **← →** and reel with **↑ ↓**. Press **Space** again to let go.
The rope releases automatically after six seconds. You can fire after landing.
Each crew can teleport once per match. Select **Teleport** or press **T**,
then click or tap just above a ledge. Check the blue marker and press
**Space** or **Warp** to move there and end the turn. **Esc** cancels.
Pick a weapon with **1–8** or **F1–F8**.
Select the grenade again with **5** or its icon to cycle the fuse through
2, 3 and 1 seconds. Blast or drill into red dynamite bundles in the rock
to trigger a chain reaction under a ledge.
Hold **Space** or the fire button to build power and release to shoot.
**Esc** cancels the charge. Fixed-power weapons fire immediately.
If you come through the shot unhurt, walk to cover for up to three seconds.
Press **Space** or **Done** to finish early.
The 1920×1080 camera moves in on the active miner and pulls back to follow the shot.
Scroll or pinch to zoom, drag to pan, or press **0** (Fit) for the whole mine.
Firing resumes tracking from a zoomed view. Fit stays wide for the shot.
Press **Home** (Auto) to resume tracking at any time.
With reduced motion enabled, the camera defaults to the whole mine.

Run `make test` to check the code or `make build` to build the server.
Node.js is optional and enables the avatar and proof-of-work JavaScript tests.

See the [guide](GUIDE.md) for persistent setup, moderation and implementation
details. Macchina Zero is released under the [MIT license](LICENSE).
