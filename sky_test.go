package main

import (
	"os/exec"
	"testing"
)

func TestChristmasHeader(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const script = name => fs.readFileSync('web/' + name + '.js', 'utf8');
let frame, active, width = 1060, now = 0, update, delay, reduced = false;
const mast = {
  classList: {toggle(name, on) { assert.equal(name, 'christmas'); active = on; }},
  getBoundingClientRect: () => ({width, height:width < 690 ? 74 : 100, left:0, top:0}),
  querySelector: () => ({getBoundingClientRect: () => ({right:width < 690 ? 234 : 350, top:width < 690 ? 22 : 29})})
};
const canvas = {
  parentElement:mast,
  getContext: () => ({
    canvas,
    createImageData: (w,h) => ({data:new Uint8ClampedArray(w*h*4)}),
    putImageData: ({data}) => { frame = data; }
  })
};
const context = {
  Date:class extends Date { constructor(t=now) { super(t); } static now() { return now; } },
  document:{body:{dataset:{timezone:"Europe/Rome",zoneOffset:"3600"}},querySelector:()=>canvas, addEventListener() {}, hidden:false},
  window:{addEventListener() {}, matchMedia:()=>({get matches() { return reduced; }})},
  MutationObserver:class {
    constructor(fn) { this.observe = fn; }
    disconnect() {}
  },
  clearTimeout() {}, setTimeout(fn, ms) { update = fn; delay = ms; }
};
vm.runInNewContext(script('landscape') + '\n' + script('sky'), {...context});
function check(instant, expected) {
  now = Date.parse(instant);
  active = frame = undefined;
  update();
  assert.equal(active, expected, instant);
  assert.equal(frame.length, canvas.width * canvas.height * 4);
}
const rgb = i => (frame[i] << 16) | (frame[i+1] << 8) | frame[i+2];
function checkLights(instant, expected) {
  check(instant, expected);
  // Bulbs have a cream highlight above two rows of saturated color.
  // Count whole bulbs so a clipped strand or a single bright pixel fails.
  const stride = canvas.width * 4;
  let bulbs = 0;
  for (let i = 0; i < frame.length; i += 4) {
    if (rgb(i) !== 0xfff9c4) continue;
    const c = rgb(i+stride);
    if ([0xff3f3f,0xffc43f,0x3ef1ac].includes(c) &&
        rgb(i+stride-4) === c && rgb(i+stride+4) === c && rgb(i+2*stride) === c) bulbs++;
  }
  assert.ok(expected ? bulbs >= 4 : bulbs === 0, instant + ' width ' + width + ' bulbs ' + bulbs);
}
for (width of [320, 390, 460, 1060]) {
  checkLights('2026-12-07T22:59Z', false);
  checkLights('2026-12-07T23:00Z', true);
  checkLights('2026-12-24T11:00Z', true);
  checkLights('2027-01-06T22:59Z', true);
  checkLights('2027-01-06T23:00Z', false);
  checkLights('2027-07-01T10:00Z', false);
  checkLights('2027-12-07T23:00Z', true);

  // Look for the distinctive sprite colors above the skyline.
  function skyHas(color) {
    for (let i = 0; i < canvas.width * 4 * 12; i += 4) {
      if (rgb(i) === color) return true;
    }
    return false;
  }
  for (const [date, color] of [['2026-12-25',0xff3f3f], ['2027-01-01',0xff3f3f], ['2027-01-06',0xd84b78]]) {
    const midnight = Date.parse(date + 'T00:00+01:00');
    for (const minute of [-1, 0, 180, 359, 360]) {
      const instant = new Date(midnight + minute * 60000).toISOString();
      check(instant, true);
      assert.equal(skyHas(color), minute >= 0 && minute < 360, instant);
    }
  }
  // These five-minute slots include a daytime encounter and a night one.
  for (const stamp of ['2026-12-18T14:45Z', '2026-12-21T02:10Z', '2027-01-02T11:05Z']) {
    for (const minute of [-1, 0, 4, 5]) {
      check(new Date(Date.parse(stamp) + minute * 60000).toISOString(), true);
      assert.equal(skyHas(0x3ef1ac), minute >= 0 && minute < 5);
    }
  }
}
width = 1060;
const at = (x,y) => rgb((canvas.width*y+x)*4);
check('2026-12-08T00:00:00+01:00', true);
assert.equal(at(414,13), 0xfff9c4);
check('2026-12-15T00:00:00+01:00', true);
assert.equal(delay, 1005);
assert.equal(at(94,5), 0xfffeff);
check('2026-12-15T00:00:40+01:00', true);
assert.equal(at(64,7), 0xfffeff);
check('2026-12-15T00:01:00+01:00', true);
assert.equal(delay, 60005);
reduced = true;
check('2026-12-15T00:00:00+01:00', true);
assert.equal(delay, 60005);
const still = frame;
check('2026-12-15T00:00:40+01:00', true);
assert.deepEqual(frame, still);

// A season spans New Year. Opening another page or resizing must not
// restart the entrance. Tests above run with browser storage unavailable.
const storage = new Map();
let tick, starts = 0;
context.localStorage = {
  getItem:key=>storage.get(key) ?? null,
  setItem:(key,value)=>storage.set(key,value),
  removeItem:key=>storage.delete(key)
};
context.requestAnimationFrame = fn => { tick = fn; return 1; };
context.cancelAnimationFrame = () => { tick = undefined; };
mast.querySelector = () => ({
  getBoundingClientRect: () => ({right:350, top:29}),
  animate() { starts++; }
});
const getContext = canvas.getContext;
canvas.getContext = () => ({...getContext(), fillRect() {}});
function visit(instant, expected) {
  now = Date.parse(instant);
  vm.runInNewContext(script('landscape') + '\n' + script('sky'), {...context});
  assert.equal(!!tick, expected, instant);
  if (!expected) return;
  const ordinary = frame;
  tick(0);
  tick(1200);
  assert.notDeepEqual(frame, ordinary);
  tick(3000);
  assert.equal(tick, undefined);
  const completed = frame;
  update();
  assert.deepEqual(frame, completed);
}
reduced = false;
visit('2026-12-15T16:00Z', true);
visit('2026-12-15T16:01Z', false);
visit('2027-01-06T22:59Z', false);
visit('2027-01-06T23:00Z', false);
assert.equal(storage.size, 0);
visit('2028-01-01T04:30Z', true);
visit('2028-12-08T16:00Z', true);
reduced = true;
visit('2029-12-24T11:00Z', false);
reduced = false;
visit('2030-01-02T11:00Z', false);
assert.equal(starts, 3);

// Same instant, different site calendars. The visitor's device clock is irrelevant.
reduced = true;
for (const [timezone, midnight] of [['UTC','2026-12-08T00:00Z'], ['America/New_York','2026-12-08T05:00Z'],
    ['Asia/Kathmandu','2026-12-07T18:15Z'], ['Australia/Sydney','2026-12-07T13:00Z']]) {
  context.document.body.dataset.timezone = timezone;
  visit(midnight, false);
  check(new Date(Date.parse(midnight)-60000).toISOString(),false);
  check(midnight,true);
  check(new Date(Date.parse(midnight)+30*86400000).toISOString(),false);
}
context.document.body.dataset = {timezone:'Missing/Zone',zoneOffset:'20700'};
visit('2026-12-07T18:15Z',false);
check('2026-12-07T18:14Z',false);
check('2026-12-07T18:15Z',true);

`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
