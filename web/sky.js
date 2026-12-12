import {stars, landscape} from './landscape.js?v=1';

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

// The sun crosses Rome's meridian around 11:10 UTC. Using UTC keeps the
// arc continuous through daylight saving changes everywhere in the world.
function skyTime(date) {
  const day = (date - Date.UTC(date.getUTCFullYear(), 0, 1)) / 86400000;
  const halfDay = 360 + 91 * cos((day - 172) * 2 * PI / 365.25);
  const offset = (date.getUTCHours() * 60 + date.getUTCMinutes() + 50) % 1440 - 720;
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

// Two endless strips drift left. Each cell contains a wisp and its trailing
// flecks, or clear sky. Hashing the cell index keeps the shape stable as it
// crosses the screen, including across page loads and midnight.
function clouds(minute, left, right, extra, stroke) {
  function layer(near, spacing, drift) {
    const first = floor((left + drift) / spacing);
    for (let i = first; i * spacing - drift < right; i++) {
      let h = i * 2 + Number(near);
      h = Math.imul(h ^ (h >>> 16), 0x7feb352d);
      h = Math.imul(h ^ (h >>> 15), 0x846ca68b);
      h ^= h >>> 16;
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

function draw(ctx, date) {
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

  const clock = skyTime(date), colors = lighting(clock);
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
  ctx.putImageData(frame, 0, 0);
}

const ctx = document.querySelector('.mast canvas')?.getContext('2d');
if (ctx) {
  let timer;
  function update() {
    clearTimeout(timer);
    if (document.hidden) return;
    draw(ctx, new Date());
    timer = setTimeout(update, 60000 - Date.now() % 60000 + 5);
  }
  document.addEventListener('visibilitychange', update);
  if (window.ResizeObserver) new ResizeObserver(update).observe(ctx.canvas.parentElement);
  else window.addEventListener('resize', update);
  update();
}
