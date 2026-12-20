'use strict';

// Load with the stylesheet. Waiting for the rest of a long discussion or
// a deferred script would let the static sunset appear before the real sky.
if (typeof skyArt !== 'undefined') {
  const {stars, landscape} = skyArt;
  const {min, max, round, floor, abs, cos, sin, PI} = Math;
  const clamp = x => min(1, max(0, x));
  const mix = (a, b, t) => a.map((v, i) => v + (b[i] - v) * t);

  // Each palette has nine sky bands, two cloud colors, then the fourteen
  // landscape colors in the order used by scripts/art.py.
  function palette(sky, town) {
    return (sky + ' ' + town).split(' ').map(hex =>
      [0, 2, 4].map(i => parseInt(hex.slice(i, i + 2), 16)));
  }

  const night = palette(
    '191748 1c1b50 20205d 25276a 2b347a 36478c 40589c 5366a6 637bbc',
    '364489 5364ab 354383 272b67 212259 1d1b4e 110e36 ffcb79 da826e 6461ac 5f67ac 807ec7 ac7199 564781 ffa978 b86983');
  const blueHour = palette(
    '2e276e 383287 4e439f 6654ac 8061b0 9d70af c181ab eb9eaa fdb094',
    '966fc1 e297b2 745398 493f88 33306f 292359 19183f ffbe78 ba7890 665597 6d5994 a66899 e68e89 745493 ffa287 b7739e');
  const sunset = palette(
    '372f81 473e92 5c4ba2 8055a6 ac649e d17497 ef888e ffa487 ffbd83',
    'd17497 ffa487 925695 5c428a 3c3275 30275e 1f1b48 ffb478 9e6d9a 665494 74518c bd6a87 b46087 80528c ffa487 b56994');
  const dawn = palette(
    '3e3889 5e56b3 846cce a482ce ce96bf f3a7af ffbc96 ffd29b ffe2b2',
    'ffb8bf ffdea9 af7cac 705d9e 504485 443376 241f54 ffc88a a881a9 77659a 87639a e28b86 ffa780 815e94 ffc183 d4898e');
  const gold = palette(
    '383985 595cba 746fc4 9984c8 cea1bf ffbb9a ffc578 ffdb82 ffe9a6',
    'ffca9b ffe199 c78d9b 8b669a 634b8a 453773 2e2357 ffd782 b5889c 885c8c 935d8c fa986d ffc778 956986 ffac73 d88777');
  const morning = palette(
    '344887 506fc1 6289d5 79a4e1 97bfea bbcfe8 f3d3cc ffdfb6 ffebbe',
    'ffded7 fff1ce 978bb8 626ba1 485296 393d74 272359 d98580 786791 686a9e 5e5586 ffba8e ffd998 90608a ffc59f c48586');
  const noon = palette(
    '303f88 346aca 4083d9 559ee7 70b8ec 87d1ef a4e3ef cef4eb f7f9d6',
    'dcf8ff fffbec 7193c6 4d72ad 3c569b 373d76 231f59 9381a3 5a72aa 51649d 696395 fa9982 ffd098 946689 f4ae8b b17189');

  // Express the site's wall clock as date fields independent of the
  // visitor's time zone. Keep absolute time for animation and shared events.
  function siteClock({timezone, zoneOffset}) {
    try {
      const format = new Intl.DateTimeFormat('en-GB', {
        timeZone:timezone, year:'numeric', month:'numeric', day:'numeric',
        hour:'numeric', minute:'numeric', hourCycle:'h23'
      });
      return date => {
        const parts = {};
        for (const {type,value} of format.formatToParts(date)) parts[type] = Number(value);
        return new Date(Date.UTC(parts.year,parts.month-1,parts.day,parts.hour,parts.minute));
      };
    } catch {
      // The browser's time zone database may predate a new IANA location.
      return date => new Date(date.getTime()+Number(zoneOffset)*1000);
    }
  }

  // Keep the illustrated skyline's seasonal arc around local noon.
  function skyTime(date) {
    const day = (date - Date.UTC(date.getUTCFullYear(), 0, 1)) / 86400000;
    const halfDay = 360 + 91 * cos((day - 172) * 2 * PI / 365.25);
    const offset = date.getUTCHours() * 60 + date.getUTCMinutes() - 720;
    return {offset, halfDay, light: halfDay - abs(offset)};
  }

  function lighting({offset, light}) {
    const keys = [[-95, night], [-42, blueHour], [0, offset < 0 ? dawn : sunset],
                  [50, gold], [110, morning], [255, noon]];
    const i = keys.findIndex(([time]) => light <= time);
    if (i < 0) return noon;
    if (i === 0) return night;
    const [a, start] = keys[i - 1], [b, end] = keys[i];
    return start.map((color, j) => mix(color, end[j], (light - a) / (b - a)));
  }

  function orbit({offset, halfDay, light}, left, right, extra) {
    // Let the skyline hide the whole disc and the glow fade before switching.
    const twilight = 32;
    const moon = light < -twilight;
    const halfArc = moon ? 720 - halfDay - twilight : halfDay;
    const minutes = moon ? -light - twilight : light;
    const progress = minutes / (2 * halfArc);
    const phase = (offset < 0) !== moon ? progress : 1 - progress;
    const rise = max(left + 14, 270), set = min(right - 14, 427);
    const x = rise + (set - rise) * phase;

    // Continue the steep ends of the arc at a steady speed through the horizon.
    const edge = 18;
    const arc = sin(PI / 2 * max(minutes, edge) / halfArc) ** .61;
    const descent = max(0, edge - minutes) * (.60 + extra * .008);
    const y = 34 - (25 + extra) * arc + 6 * (1 - arc) ** 3 + descent;
    const radius = moon ? 8.3 : 10.2 - 2.6 * arc;
    const brightness = moon ? clamp(minutes / 26) : clamp((light + twilight) / 18);
    return {moon, x, y, radius, brightness};
  }

  function hash(n) {
    n = Math.imul(n ^ (n >>> 16), 0x7feb352d);
    n = Math.imul(n ^ (n >>> 15), 0x846ca68b);
    return (n ^ (n >>> 16)) >>> 0;
  }

  // Two endless strips drift left. Each cell contains a wisp and its trailing
  // flecks, or clear sky. Hashing the cell index keeps the shape stable as it
  // crosses the screen, including across page loads and midnight.
  function clouds(minute, left, right, extra, stroke) {
    function layer(near, spacing, drift) {
      const first = floor((left + drift) / spacing);
      for (let i = first; i * spacing - drift < right; i++) {
        const h = hash(i * 2 + Number(near));
        if ((h & 7) < (near ? 1 : 2)) continue;

        const x = i * spacing - drift + ((h >>> 3) & 31);
        const y = (near ? 23 - round(extra * .38) : 12 - round(extra * .76)) + ((h >>> 8) & 7);
        const width = (near ? 17 : 10) + ((h >>> 11) & 15);
        const top = x + 2 + ((h >>> 15) & 7);
        const ridge = round(width * .37) + ((h >>> 18) & 3);
        stroke(x, y, width, near);
        stroke(top, y - 1, ridge, near);
        if (near && ((h >>> 20) & 1)) stroke(top + 2, y - 2, round(ridge * .46), false);
        if ((h >>> 21) & 1) stroke(x + width + 3, y, 2 + ((h >>> 22) & 3), false);
      }
    }
    layer(false, 84, floor(minute / 2));
    layer(true, 76, minute);
  }

  // Ordered dithering keeps the halo and the sky on the original pixel grid.
  const bayer = [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5];
  const threshold = (x, y) => (bayer[(y & 3) * 4 + (x & 3)] + .5) / 16;
  const town = landscape.map(row => Uint8Array.from(row, digit => parseInt(digit, 16)));

  // Both dates are inclusive in the site time zone.
  const decemberStart = 8, januaryEnd = 6;
  function christmasTime(date, local) {
    const month = local.getUTCMonth(), day = local.getUTCDate();
    if (!(month === 11 && day >= decemberStart || month === 0 && day <= januaryEnd)) return null;
    const minute = local.getUTCHours() * 60 + local.getUTCMinutes();
    const night = minute < 6 * 60;
    const utcMinute = floor(date.getTime() / 60000);
    return {
      eve: month === 11 && day === 24,
      season: String(local.getUTCFullYear() - Number(month === 0)),
      santa: month === 11 && day === 25 && night,
      befana: month === 0 && day === 6 && night,
      fireworks: month === 0 && day === 1 && night,
      progress: minute / 359,
      // All visitors share the same 1-in-1,000 chance per five-minute window.
      ufo: hash(floor(utcMinute / 5)) % 1000 === 0,
      midnight: minute === 0,
      gifts: month === 0 || day >= 25,
      minute: utcMinute
    };
  }

  function christmasScene(time, {crop, left, right, extra, headroom, day, dot, pixel}) {
    const snow = [255, 254, 255], ice = mix([184, 211, 255], snow, day);
    const shade = mix([112, 136, 197], [162, 199, 236], day);
    const ink = [22, 16, 51], gold = [255, 196, 63], cream = [255, 249, 196];
    const red = [255, 63, 63], mint = [62, 241, 172];
    const bulbs = [red, gold, mint, gold];
    function tint(x, y, color, opacity) {
      if (x >= crop && x < right && y >= -extra && y < 52)
        dot(x, y, mix(pixel(x, y), color, opacity));
    }
    function bar(x, y, width, color) {
      for (let i = 0; i < width; i++) dot(x + i, y, color);
    }
    function glow(x, y, color, radius) {
      for (let j = 1 - radius; j < radius; j++) {
        for (let i = 1 - radius; i < radius; i++) {
          const strength = 1 - Math.hypot(i, j) / radius;
          if (strength > 0) tint(x + i, y + j, color, strength ** 2 * (.85 - .67 * day));
        }
      }
    }

    // Follow the roof silhouettes in the generated landscape, including
    // foreground roofs seen against the lighter buildings behind them.
    for (let x = left + 4; x < right; x++) {
      const fade = clamp((x - left - 4) / 16);
      let roof = false;
      for (let y = 12; y < 50; y++) {
        const code = town[y][x];
        if (!code || code < 3) continue;
        if (code === 6 || code === 13 || code === 14)
          tint(x, y, gold, fade * (.56 - .42 * day));
        if (roof && !(code === 5 && town[y - 1][x] === 3 && y >= 39)) continue;
        roof = true;
        if (y < 14 || x === 366) continue;
        tint(x, y, shade, .85 * fade);
        tint(x, y - 1, ice, fade);
        if ((y >= 20 && y < 32) || (y >= 36 && sin(x * .6) > 0))
          tint(x, y - 2, snow, fade);
      }
    }
    bar(352, 33, 29, ice);
    for (let x = crop; x < right; x++) {
      const top = round(48.5 + sin(x * .066) + .7 * cos(x * .17) + .4 * sin(x * .38));
      for (let y = top; y < 52; y++)
        tint(x, y, y === top ? snow : y === top + 1 ? ice : shade, .52 + .48 * clamp((x - left + 22) / 38));
    }

    // Three depths of snow drift with the existing minute clock. Keep
    // the logo area clear and paint the foreground lights over the snow.
    const noise = n => hash(n) / 4294967296;
    const height = 52 + extra;
    const count = (time.eve ? 620 : 510) * height / 52;
    for (let i = 1; i < count; i++) {
      const size = noise(i * 3);
      const x = (floor(noise(i * 3 + 1) * 520) + floor(time.minute / 3)) % 520;
      const y = (floor(noise(i * 3 + 2) * height) + time.minute * (1 + floor(size * 3))) % height - extra;
      if (x < crop || x >= right || (x < left + 5 && y > 6 - extra && y < 44)) continue;
      const opacity = (.3 + .7 * size) * (x < left ? .55 : 1);
      tint(x, y, snow, opacity);
      if (size > .89) {
        tint(x + 1, y, ice, .72 * opacity);
        tint(x, y - 1, snow, .54 * opacity);
      }
      if (size > .97) {
        tint(x - 1, y, snow, .75 * opacity);
        tint(x, y + 1, ice, .68 * opacity);
      }
    }

    // One cable hung between two street lamps. On phones it moves down
    // into the foreground, clear of the dome's windows and the wordmark.
    const tree = min(414, right - 16);
    const low = left > 301;
    const start = low ? 288 : max(256, left + 9);
    const end = 348, level = low ? 40 : 31;
    if (start >= crop && tree > end + 16) {
      for (const x of [start, end]) {
        for (let y = level; y < 49; y++) bar(x - 1, y, 2, ink);
        bar(x - 2, 48, 5, ink);
        const cap = level - (low ? 4 : 6);
        bar(x - 2, cap, 5, snow);
        for (let y = cap + 1; y <= level; y++) bar(x - 3, y, 7, ink);
        glow(x, level - 2, gold, 7);
        for (let y = cap + 2; y < level; y++) bar(x - 1, y, 3, gold);
        if (!low) dot(x, level - 3, cream);
        dot(x, level - 2, cream);
      }
      const sag = low ? 3 : min(8, round((end - start) / 10));
      const cable = t => level + round(4 * sag * t * (1 - t));
      for (let x = start; x <= end; x++) dot(x, cable((x - start) / (end - start)), ink);
      const gaps = floor((end - start) / 7);
      for (let i = 1; i < gaps; i++) {
        const x = round(start + (end - start) * i / gaps), y = cable(i / gaps) + 3;
        const color = bulbs[(i - 1) % bulbs.length];
        bar(x - 1, y - 2, 3, ink);
        for (let j = -1; j <= 1; j++) bar(x - 2, y + j, 5, ink);
        bar(x - 1, y + 2, 3, ink);
        glow(x, y, color, 6);
        for (let j = -1; j <= 1; j++) bar(x - 1, y + j, 3, color);
        dot(x, y - 1, cream);
      }
    }

    if (tree < left + 15) return;
    const pine = [10, 78, 70], bough = [21, 113, 90];
    for (let y = 44; y < 50; y++) bar(tree - 1, y, 3, ink);
    for (let tier = 0; tier < 4; tier++) {
      const top = 14 + tier * 6, rows = 12 + tier;
      for (let j = 0; j < rows; j++) {
        const width = floor(j * (6 + tier * 2) / (rows - 1));
        for (let dx = -width; dx <= width; dx++) {
          const edge = abs(dx) === width || (j === rows - 2 && (dx + 14 + tier) % 7 < 5);
          dot(tree + dx, top + j, edge ? ice : j === rows - 1 ? ink : dx < 0 ? bough : pine);
        }
      }
    }
    const ornaments = [[-7,39],[-3,40],[2,40],[7,38],[-5,33],[-1,34],[4,32],
                       [-4,27],[0,28],[4,26],[-2,21],[2,22]];
    ornaments.forEach(([dx, y], i) => {
      const color = bulbs[i % bulbs.length];
      glow(tree + dx, y, color, 4);
      bar(tree + dx, y, 2, color);
    });
    glow(tree, 13, gold, 9);
    bar(tree - 3, 13, 7, gold);
    for (let y = 10; y <= 16; y++) dot(tree, y, gold);
    bar(tree - 1, 12, 3, gold);
    bar(tree - 1, 14, 3, gold);
    dot(tree, 13, cream);
    if (time.gifts) {
      for (const [dx, height, color] of [[-10,6,red],[-3,4,mint],[4,7,red]]) {
        const x = tree + dx;
        for (let y = 50 - height; y < 50; y++) {
          bar(x, y, 6, y === 51 - height ? gold : color);
          dot(x + 2, y, gold);
        }
        dot(x + 1, 49 - height, gold);
        dot(x + 3, 49 - height, gold);
      }
    }

    // The top strip over the wordmark stays clear of the other midnight events.
    if (time.midnight) {
      const x = crop + 94 - round(time.second * .75), y = 5 - extra + floor(time.second / 15);
      for (let i = 1; i <= 25; i++) {
        const trail = y - round(i / 5);
        tint(x + i, trail, cream, 1 - i / 26);
        tint(x + i, trail + 1, ice, .45 * (1 - i / 26));
      }
      glow(x, y, gold, 7);
      bar(x - 2, y, 5, cream);
      for (let i = -2; i <= 2; i++) dot(x, y + i, cream);
      dot(x, y, snow);
    }
    if (time.fireworks) {
      const colors = [red, gold, mint];
      for (const [k, x] of [left + 14, tree - 22, 459].entries()) {
        if (x + 9 >= right) continue;
        const color = colors[(time.minute + k) % colors.length];
        const y = k === 1 ? 9 : 11;
        for (let i = 0; i < 12; i++) {
          const angle = i * PI / 6 + (time.minute % 3) * PI / 18;
          for (let r = 4; r <= 9; r++) {
            tint(x + round(r * cos(angle)), y + round(r * sin(angle)) - extra, color, r / 9);
          }
        }
      }
    }
    const colors = {r: red, w: snow, b: ink, g: gold, m: mint, i: ice, p: [216, 75, 120],
                    f: [255, 186, 128], t: [186, 103, 70], l: [239, 172, 91]};
    function sprite(x, y, rows) {
      rows.forEach((row, j) => {
        for (let i = 0; i < row.length; i++) {
          if (row[i] !== '.') dot(x + i, y + j, colors[row[i]]);
        }
      });
    }
    if (time.ufo) {
      const x = crop + 119 - (time.minute % 5) * 16;
      const y = floor((headroom - 9) / 2) - extra;
      glow(x + 9, y + 5, mint, 10);
      sprite(x, y, ['.......mmmmm','......mwwmmmm','.....mwmmmmmmm',
                    '....mmmmmmmmmmm','..iiiiiiiiiiiiiii','iiiiiiiiiiiiiiiiiii',
                    '.bbrbbgbbmbbgbbrbb','...iiiiiiiiiiiii','......mmmmmmm']);
    }
    if (time.santa || time.befana) {
      const santa = time.santa;
      const from = max(crop + 140, min(240, left + 8));
      const x = from + round(((santa ? 292 : 350) - from) * time.progress);
      const y = (santa ? 1 : 0) + max(0, floor((headroom - 12) / 2)) - extra;
      for (let i = 1; i < 23; i++) tint(x - i, y + 8 + round(sin(i) * 2), gold, 1 - i / 24);
      if (santa) {
        sprite(x, y, ['......wrrr','.......rrrr','.......wwww','...g...wfbff','..ggg..rwww',
                      '..gtgg.rrww..r','rggttgrrrrbbwrr','rrrrrrrrrrrrrr','..rrrrrrrrrrr',
                      '...g......g...g','.ggggggggggggg']);
        for (let i = 0; i < 25; i++) dot(x + 14 + i, y + 5 + round(sin(i * .33) * 1.5 - i * .1), gold);
        for (let j = 0; j < 2; j++) {
          sprite(x + 18 + j * 16, y - j, ['........b.b.b','.........bbb','........b.tll','w.......ttttr',
                                       '.tttttttttt','..tttttttt','..t....t.t','.b......b.b','b..........b']);
        }
      } else {
        colors.b = [155, 127, 207];
        sprite(x, y, ['..........b','.........bbb','........bbbbb','......bbbbbbbbb',
                      '........bffbf','.....p..bbff','....ppp.bbpp','...pppbbbbbbb',
                      'ggg.bbbbbbb.b','ggggtttttttttttttttttt','ggg...bbb.b','..........bbb']);
      }
    }
  }

  // December and the following January share a season. Remember only its
  // starting year, so even a browser closed all summer gets a fresh reveal.
  const seenKey = 'mz:christmas';
  function firstVisit(holiday) {
    try {
      const seen = localStorage.getItem(seenKey);
      if (!holiday) {
        if (seen) localStorage.removeItem(seenKey);
      } else if (seen !== holiday.season) {
        localStorage.setItem(seenKey, holiday.season);
        return true;
      }
    } catch {} // Without storage, show the finished scene on every page.
    return false;
  }

  // Draw the two skies only once. The comet uncovers the festive pixels
  // behind it, then lands on the star at the top of the tree.
  function entrance(ctx, ordinary, festive, treeX, treeY, headroom, brand, finish) {
    const {width, height} = ctx.canvas;
    const frame = ctx.createImageData(width, height);
    const pixels = new Uint32Array(frame.data.buffer);
    const winter = new Uint32Array(festive.data.buffer);
    const gold = '#ffcb52', white = '#fffde3', frost = '#d1f6ff';
    const start = 25, flight = 1550, landing = 1850, duration = 2950;
    const trail = [];
    for (let x = start; x <= treeX; x++) {
      const t = (x - start) / (treeX - start);
      // Stay above the type, then arc down over the skyline.
      trail[x] = round(headroom / 2 + 2 * cos(4 * PI * t) +
        (treeY - headroom / 2 - 2) * t ** 5);
    }
    function spark(x, y, radius, color, alpha) {
      ctx.fillStyle = color;
      ctx.globalAlpha = clamp(alpha);
      ctx.fillRect(x - radius, y, radius * 2 + 1, 1);
      if (radius) ctx.fillRect(x, y - radius, 1, radius * 2 + 1);
    }
    function paint(ms) {
      const t = clamp((ms - (landing - flight)) / flight);
      const x = round(start + (treeX - start) * (.5 - .5 * cos(PI * t)));
      const y = trail[x];
      const burst = clamp((ms - landing) / (duration - landing));
      const edge = x - 37 * (1 - t) + (width - treeX + 55) * clamp(burst * 3);
      pixels.set(ordinary);
      for (let row = 0; row < height; row++) {
        const front = edge - row * .27 + 4 * sin(row * .3 + ms * .006);
        const offset = row * width;
        const stop = max(0, min(width, floor(front - 8)));
        pixels.set(winter.subarray(offset, offset + stop), offset);
        for (let col = stop; col < min(width, front + 8); col++) {
          if (col < front + 16 * (threshold(col, row) - .5))
            pixels[offset + col] = winter[offset + col];
        }
      }
      ctx.putImageData(frame, 0, 0);

      // Flakes tumble at different speeds, with a few bright near ones.
      for (let i = 0; i < width; i++) {
        const seed = hash(i + 1);
        const col = seed % width;
        if (col > edge + 14) continue;
        const speed = 16 + (seed >>> 26);
        const row = round(((seed >>> 10) % height + ms * speed / 1000) % height);
        const wind = round(6 * sin(i + ms / 430) + 2 * cos(i + ms / 170));
        const alpha = clamp((edge + 14 - col) / 42) * (1 - burst) * speed / 90;
        const behindText = col + wind < brand && row >= headroom && row < height - headroom;
        spark(col + wind, row, speed > 76 ? 1 : 0, frost, behindText ? alpha * .14 : alpha);
      }

      // Gold dust scatters from the curved tail, falling away under gravity.
      for (let i = 0; i < 90 && x > start; i++) {
        const u = i / 90, col = x - round(u * min(74, x - start));
        const dust = round((8 + 9 * sin(i * 23 + ms / 160)) * u * u);
        spark(col, trail[col] + dust, i % 17 === 0 ? 1 : 0, i % 3 ? gold : white,
              (1 - u) * clamp(ms / 300) * clamp(1 - burst * 4));
      }
      const light = clamp((ms - 110) / 230) * (1 - burst);
      const pulse = sin(PI * min(1, burst * 3));
      const radius = 4 + round(5 * pulse);
      for (let r = 16 + round(12 * pulse); r > 0; r -= 3) {
        ctx.fillStyle = gold;
        ctx.globalAlpha = .1 * light;
        for (let j = -r; j <= r; j++) {
          const half = round(Math.sqrt(r * r - j * j));
          ctx.fillRect(x - half, y + j, 2 * half + 1, 1);
        }
      }
      spark(x, y, radius + 1, gold, light);
      spark(x, y, radius, white, light);
      spark(x - 1, y - 1, 1, white, light);
      spark(x + 1, y + 1, 1, white, light);
      if (burst) {
        for (let i = 0; i < 70; i++) {
          const angle = 2 * PI * i / 70;
          const distance = (12 + hash(i) % 46) * (1 - (1 - burst) ** 3);
          const dx = round(cos(angle) * distance);
          const dy = round(sin(angle) * distance * .66 + 32 * burst ** 2);
          spark(treeX + dx, treeY + dy, i % 9 === 0 ? 1 : 0,
                i % 2 ? white : gold, (1 - burst) ** 1.5);
        }
      }
      ctx.globalAlpha = 1;
    }

    const hat = ctx.canvas.parentElement.querySelector('.hat').animate?.([
      {transform: 'translateY(-160%) rotate(-24deg)'},
      {transform: 'translateY(6%) rotate(5deg)', offset: .62},
      {transform: 'translateY(-12%) rotate(-3deg)', offset: .82},
      {transform: 'none'}
    ], {delay: 380, duration: 540, fill: 'backwards', easing: 'ease-out'});
    let id, startTime;
    function tick(now) {
      if (startTime === undefined) startTime = now;
      const elapsed = now - startTime;
      if (elapsed >= duration) {
        finish();
        return;
      }
      paint(elapsed);
      id = requestAnimationFrame(tick);
    }
    id = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(id);
      hat?.cancel();
    };
  }

  function draw(ctx, date, local, holiday, onFinish) {
    const canvas = ctx.canvas;
    const mast = canvas.parentElement;
    const rect = mast.getBoundingClientRect();
    if (!rect.width || !rect.height) return;

    // Crop around the dome on small screens. Extra sky above the original
    // 520 × 52 drawing lets the sun clear the dome even on a narrow phone.
    const extra = round(22 * clamp((460 - rect.width) / 140));
    const height = 52 + extra;
    const width = min(520, round(rect.width * height / rect.height));
    const wordmark = mast.querySelector('span').getBoundingClientRect();
    const brand = Math.ceil((wordmark.right - rect.left) * width / rect.width);
    const crop = max(0, min(520 - width, round(377 - (width + brand) / 2)));
    const left = crop + brand, right = crop + width;
    if (canvas.width !== width) canvas.width = width;
    if (canvas.height !== height) canvas.height = height;

    const frame = ctx.createImageData(width, height);
    const data = frame.data;
    const index = (x, y) => ((x - crop) + (y + extra) * width) * 4;
    function dot(x, y, color) {
      if (x < crop || x >= right || y < -extra || y >= 52) return;
      const i = index(x, y);
      data[i] = color[0];
      data[i + 1] = color[1];
      data[i + 2] = color[2];
      data[i + 3] = 255;
    }
    function pixel(x, y) {
      const i = index(x, y);
      return [data[i], data[i + 1], data[i + 2]];
    }

    const clock = skyTime(local), colors = lighting(clock);
    const day = clamp(clock.light / 105);
    const bands = [0, 11, 17, 22, 26, 30, 34, 38, 42].map((y, i) =>
      i ? round(y - day * (9 - i) * 1.48 - extra * (1 - y / 45)) : -extra);
    for (let y = -extra; y < 52; y++) {
      let band = 8;
      while (y < bands[band]) band--;
      // Keep the sky dark behind the cream wordmark.
      const edge = max(left + (28 - y) * .77, 270 - bands[band] - y * 2);
      for (let x = crop; x < right; x++) {
        const fade = clamp((x - edge + 9) / (day * 22 + 14));
        dot(x, y, fade > threshold(x, y) ? colors[band] : colors[0]);
      }
    }

    for (const [x, starY, kind] of stars) {
      const y = starY - round(extra * (1 - starY / 32));
      if (x < crop || x >= right || (x < left + 3 && y > 9 - extra * .82)) continue;
      const flicker = .90 + .10 * cos(x + date.getUTCMinutes() * PI / 10);
      const strength = clamp((37 - clock.light) / 65) * [.6, .25, .5, .9, 1][kind] * flicker;
      if (strength <= 0) continue;
      const base = colors[y > 12 && x > 260 ? 1 : 0];
      if (kind === 4) {
        const tint = mix(base, [207, 207, 255], strength * .83);
        dot(x - 1, y, tint);
        dot(x + 1, y, tint);
        dot(x, y - 1, tint);
        dot(x, y + 1, tint);
      }
      dot(x, y, mix(base, [255, 246, 203], strength));
    }

    const {moon, x: sx, y: sy, radius, brightness} = orbit(clock, left, right, extra);
    const glow = moon ? [167, 209, 255] : [255, 213, 101];
    const span = moon ? 26 : 44;
    const sun = mix([255, 244, 198], [255, 255, 225], day);
    for (let y = -extra; y < 52; y++) {
      for (let x = max(round(sx) - span, crop, left - 18); x < min(sx + span, right); x++) {
        const dx = x - sx, dy = y - sy;
        const dist = Math.sqrt(dx * dx + dy * dy);
        if (dist > span) continue;
        const base = pixel(x, y);
        const amount = clamp(1 - (dist - radius) / (span - radius));
        const halo = floor(amount * amount * 7 + threshold(x, y)) / 7;
        const intensity = halo * (moon ? .34 : .53) * brightness * clamp((x - left + 18) / 30);
        let color = mix(base, glow, intensity);
        if (dist <= radius) {
          if (!moon) {
            color = dy >= 5 ? [255, 218, 122] : sun;
          } else if ((dx - 4) ** 2 + (dy + 3) ** 2 > 7.6 ** 2) {
            color = mix(base, dy >= 5 ? [182, 219, 255] : [241, 250, 255], brightness);
          }
        }
        dot(x, y, color);
      }
    }

    const highlight = moon ? [155, 176, 224] : [255, 241, 192];
    clouds(floor(date.getTime() / 60000), left, right, extra, (start, y, length, near) => {
      const edge = max(left + (28 - y) * .77, 270 - y * 3);
      for (let x = start; x < start + length; x++) {
        if (x < left || x >= right || (x - edge) / (day * 22 + 14) < threshold(x, y)) continue;
        const distance = Math.hypot(x - sx, y - sy);
        const light = brightness * clamp(1 - distance / 54);
        const tint = mix(colors[near ? 10 : 9], highlight, light * (moon ? .29 : .48));
        dot(x, y, mix(pixel(x, y), tint, (near ? .92 : .78) * (1 - .83 * light)));
      }
    });

    // Painting the town last hides the setting sun one pixel row at a time.
    for (let y = 0; y < town.length; y++) {
      const row = town[y];
      for (let x = crop; x < min(right, row.length); x++) {
        if (!row[x]) continue;
        let color = colors[10 + row[x]];
        if (x < left + 18 && y < 50) {
          color = mix(color, colors[0], clamp((left + 18 - x) / 43));
        }
        dot(x, y, color);
      }
    }
    mast.classList.toggle('christmas', !!holiday);
    if (holiday) {
      const headroom = round((wordmark.top - rect.top) * height / rect.height);
      const ordinary = onFinish && new Uint32Array(data.buffer).slice();
      if (onFinish) ctx.putImageData(frame, 0, 0);
      christmasScene(holiday, {crop, left, right, extra, headroom, day, dot, pixel});
      if (onFinish) return entrance(ctx, ordinary, frame, min(414, right - 16) - crop,
                                    13 + extra, headroom, brand, onFinish);
    }
    ctx.putImageData(frame, 0, 0);
  }

  // The canvas follows the wordmark so its first layout has all the
  // dimensions we need. Stop observing as soon as the parser reaches it.
  const header = new MutationObserver(() => {
    const canvas = document.querySelector('.mast canvas');
    if (!canvas) return;
    header.disconnect();
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const localTime = siteClock(document.body.dataset);
    const motion = window.matchMedia?.('(prefers-reduced-motion: reduce)');
    let timer, cancel, season, size;
    function update() {
      clearTimeout(timer);
      cancel?.();
      cancel = undefined;
      if (document.hidden) return;
      const date = new Date();
      const local = localTime(date);
      const holiday = christmasTime(date, local);
      const current = holiday?.season || null;
      const reveal = current !== season && firstVisit(holiday) && !motion?.matches;
      season = current;
      const movingStar = holiday?.midnight && !motion?.matches;
      if (holiday) holiday.second = movingStar ? date.getUTCSeconds() : 30;
      size = canvas.parentElement.getBoundingClientRect();
      cancel = draw(ctx, date, local, holiday, reveal ? update : null);
      if (cancel) return;
      const interval = movingStar ? 1000 : 60000;
      timer = setTimeout(update, interval - Date.now() % interval + 5);
    }
    document.addEventListener('visibilitychange', update);
    motion?.addEventListener?.('change', update);
    if (window.ResizeObserver) {
      new ResizeObserver(() => {
        const rect = canvas.parentElement.getBoundingClientRect();
        if (!size || rect.width !== size.width || rect.height !== size.height) update();
      }).observe(canvas.parentElement);
    } else window.addEventListener('resize', update);
    update();
  });
  header.observe(document.documentElement, {childList: true, subtree: true});
}
