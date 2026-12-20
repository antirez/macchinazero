// Installed apps lack a browser toolbar. Keep the footer action available
// with a keyboard and on platforms without overscroll control.
const button = document.getElementById('refresh');
const labels = button.dataset;
const action = button.textContent;
const shell = document.querySelector('.shell');
const indicator = document.createElement('div');
indicator.id = 'pull-refresh';
const announcement = document.createElement('span');
announcement.className = 'visually-hidden';
announcement.setAttribute('role', 'status');
indicator.append(announcement);
shell.before(indicator);

let start, refreshing = false;
// Translate the page as a unit. The header and the thread keep their layout.
function show(distance, progress, text) {
  shell.style.transform = distance ? 'translateY(' + distance + 'px)' : '';
  indicator.style.height = distance + 'px';
  indicator.style.setProperty('--pull', progress);
  if (announcement.textContent !== text) announcement.textContent = text;
}

function reset() {
  start = null;
  if (!indicator.className) return;
  indicator.className = '';
  show(0, 0, '');
}

function edited() {
  if (document.querySelector('#avatar-editor:not([hidden])')) return true;
  for (const field of document.querySelectorAll('textarea,input:not([type=hidden]),select')) {
    if (field.type === 'checkbox' || field.type === 'radio') {
      if (field.checked !== field.defaultChecked) return true;
    } else if (field.tagName === 'SELECT') {
      const initial = field.querySelector('option[selected]') || field.options[0];
      if (field.selectedIndex !== initial?.index) return true;
    } else if (field.value !== field.defaultValue) return true;
  }
  return false;
}

function refresh() {
  if (refreshing) return;
  refreshing = true;
  button.textContent = labels.loading;
  if (start) {
    start = null;
    indicator.className = 'refreshing';
    show(64, 1, labels.loading);
  }
  location.reload();
}

button.hidden = false;
button.onclick = () => {
  if (!edited() || confirm(labels.discard)) refresh();
};
window.addEventListener('pageshow', () => {
  refreshing = false;
  button.textContent = action;
  reset();
});

// Use passive listeners so normal scrolling, text selection and pinch zoom
// stay native. Suppress the browser's own refresh only while this is enabled.
if (navigator.maxTouchPoints && CSS.supports('overscroll-behavior-y', 'none')) {
  document.documentElement.classList.add('pull-enabled');
  const threshold = 100;
  const passive = {passive:true};
  const fields = 'input,textarea,select,[contenteditable]';

  function blocked() {
    return scrollY > 0 || window.visualViewport?.scale > 1.01 ||
      document.hidden || !getSelection()?.isCollapsed ||
      document.activeElement?.matches(fields) || document.querySelector('dialog[open]');
  }

  document.addEventListener('touchstart', event => {
    if (refreshing) return;
    if (start) reset();
    if (event.touches.length !== 1 || blocked()) return;
    const touch = event.touches[0];
    if (touch.clientX < 20 || touch.clientX > innerWidth - 20 ||
        event.target.closest(fields + ',button,summary,form,pre,details[open]')) return;
    start = touch;
  }, passive);

  document.addEventListener('touchmove', event => {
    if (!start) return;
    const touch = event.touches[0];
    if (event.touches.length !== 1 || touch.identifier !== start.identifier || scrollY > 0) return reset();
    const dy = touch.clientY - start.clientY, dx = Math.abs(touch.clientX - start.clientX);
    if (!indicator.classList.contains('dragging')) {
      if (Math.abs(dy) < 10 && dx < 10) return;
      if (dy < 10 || dx > dy || blocked() || edited()) return reset();
      indicator.className = 'dragging';
    }
    if (dy <= 0 || dx > dy) return reset();
    const ready = dy >= threshold;
    indicator.classList.toggle('ready', ready);
    // Follow the finger initially, then resist longer pulls.
    const distance = Math.round(dy / (1 + dy / 220));
    show(distance, Math.min(1, dy / threshold), ready ? labels.release : labels.pull);
  }, passive);

  document.addEventListener('touchend', event => {
    if (!start) return;
    const ready = indicator.classList.contains('ready') && !event.touches.length;
    if (ready && !blocked() && !edited()) refresh();
    else reset();
  }, passive);
  document.addEventListener('touchcancel', () => { if (start) reset(); }, passive);
  document.addEventListener('visibilitychange', () => { if (start) reset(); });
}
