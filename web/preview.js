// The editor mirrors format.go locally so the next paint always shows the
// current draft. The server formats published text. All user text
// goes through DOM text nodes, including link labels and highlighted code.
const inlineToken = /\\[\\*_+>`-]|`[^`]+`|\[[^\[\]]+\]\(https?:\/\/(?:[^ \t\r\n\f\p{Z}<>"'`()]|\([^ \t\r\n\f\p{Z}<>"'`()]*\))+\)|https?:\/\/[^ \t\r\n\f\p{Z}<>"'`]+|\*+|_+/gu;
const bullet = /^( {0,3})[-*+][ \t]+([^ \t].*)$/s;
const numbered = /^( {0,3})[0-9]{1,9}\.[ \t]+([^ \t].*)$/s;
// Only the server's fixed language definitions supply patterns. A fence
// in the draft can only select one of these entries by name.
const languages = new Map();
for (const rule of JSON.parse(document.getElementById('code-languages').textContent)) {
  const language = {
    tokens: new RegExp(rule.Tokens, 'gu'), words: new Set(rule.Keywords.split(' ')),
    directives: rule.Directives, sql: rule.Names === 'sql'
  };
  for (const name of rule.Names.split(' ')) languages.set(name, language);
}

function child(parent, tag) {
  const node = document.createElement(tag);
  parent.append(node);
  return node;
}

function codeStyle(token, lang) {
  if (token[0] === '/' || token[0] === '-') return 'comment';
  if (token[0] === '#') return lang.directives ? 'keyword' : 'comment';
  if (/^["'`]/.test(token)) return 'string';
  if (/^[0-9]/.test(token)) return 'number';
  if (lang.words.has(lang.sql ? token.toLowerCase() : token)) return 'keyword';
}

const emphasisTags = new Map([
  ['*', ['em']], ['_', ['em']], ['**', ['strong']], ['***', ['em','strong']]
]);

// Pair delimiters before rendering so incomplete markup stays visible.
function emphasis(line, tokens) {
  const open = new Map();
  for (const token of tokens) {
    const marker = token[0], tags = emphasisTags.get(marker);
    if (!tags) continue;
    // Two UTF-16 code units on either side cover each adjacent code point.
    const end = token.index + marker.length;
    const before = line.slice(Math.max(0,token.index-2),token.index), after = line.slice(end,end+2);
    const start = open.get(marker);
    if (start && !/\p{White_Space}$/u.test(before) && !/^[\p{L}\p{M}\p{N}_]/u.test(after)) {
      start.tags = tags;
      token.close = tags.length;
      for (const [key, other] of open) {
        if (other.index >= start.index) open.delete(key);
      }
    } else if (after && !/[\p{L}\p{M}\p{N}_]$/u.test(before) && !/^\p{White_Space}/u.test(after)) {
      open.set(marker,token);
    }
  }
}

function bareURL(token) {
  let depth = 0, end = 0;
  for (let i = 0; i < token.length; i++) {
    if (token[i] === '(') depth++;
    else if (token[i] === ')') {
      if (!depth) continue;
      depth--;
    } else if ('.,;!'.includes(token[i])) continue;
    end = i + 1;
  }
  return token.slice(0,end);
}

function validLink(raw) {
  const host = raw.split(/[/?#]/,4)[2];
  if (!host || /[@%]/.test(host) || /[\\\p{Cc}\p{Bidi_Control}]/u.test(raw) ||
      /%(?![\da-f]{2})/i.test(raw.split('?',1)[0]) || new TextEncoder().encode(raw).length > 2048) return false;
  try {
    const url = new URL(raw);
    return (url.protocol === 'https:' || url.protocol === 'http:') && !url.username && !url.password;
  } catch {
    return false;
  }
}

function previewBody(text, budget = {links:16, highlights:128}, plain = false) {
  const out = document.createDocumentFragment();
  // A cached section only resumes in plain text after an empty line.
  let blank = plain;

  function inline(parent, line) {
    const tokens = Array.from(line.matchAll(inlineToken));
    emphasis(line,tokens);
    let last = 0;
    for (const token of tokens) {
      const raw = token[0];
      if (token.index > last) parent.append(line.slice(last,token.index));
      last = token.index + raw.length;
      if (token.tags) {
        for (const tag of token.tags) parent = child(parent,tag);
      } else if (token.close) {
        for (let i=0; i<token.close; i++) parent = parent.parentNode;
      } else if (raw[0] === '*' || raw[0] === '_') parent.append(raw);
      else if (raw[0] === '\\') parent.append(raw.slice(1));
      else if (raw[0] === '`') child(parent,'code').textContent = raw.slice(1,-1);
      else {
        const cut = raw[0] === '[' ? raw.indexOf('](') : -1;
        const href = cut < 0 ? bareURL(raw) : raw.slice(cut+2,-1);
        const label = cut < 0 ? href : raw.slice(1,cut);
        const allowed = budget.links > 0;
        if (allowed) budget.links--;
        if (allowed && label.trim() && validLink(href)) {
          const a = child(parent,'a');
          a.rel = 'ugc nofollow noreferrer';
          a.setAttribute('href',href);
          a.textContent = label;
          if (cut < 0) last = token.index + href.length;
        } else parent.append(raw);
      }
    }
    if (last < line.length) parent.append(line.slice(last));
  }

  function code(src, name) {
    const lang = languages.get(name);
    const node = child(child(out,'pre'),'code');
    let last = 0;
    if (lang && budget.highlights) {
      for (const token of src.matchAll(lang.tokens)) {
        if (!budget.highlights) break;
        const style = codeStyle(token[0], lang);
        if (!style) continue;
        node.append(src.slice(last,token.index));
        const span = child(node,'span');
        span.className = 'c-' + style;
        span.textContent = token[0];
        last = token.index + token[0].length;
        budget.highlights--;
      }
    }
    node.append(src.slice(last));
  }

  const lines = text.replace(/\r\n/g,'\n').split('\n');
  const fence = '```';
  let i = 0;
  function marker(line) {
    if (bullet.test(line)) return bullet;
    if (budget.story && numbered.test(line)) return numbered;
  }
  function list(parent, parentIndent, pattern) {
    const group = child(parent,pattern === bullet ? 'ul' : 'ol');
    while (i < lines.length) {
      const match = pattern.exec(lines[i]);
      if (!match || match[1].length <= parentIndent) break;
      i++;
      const li = child(group,'li');
      inline(li,match[2]);
      if (parentIndent === -1 && i < lines.length) {
        const next = marker(lines[i]);
        if (next && next.exec(lines[i])[1].length > match[1].length) list(li,match[1].length,next);
      }
    }
  }
  // Match format.go. Ignore escaped pipes and pipes inside inline code.
  function tableCells(line) {
    if (!line.includes('|') || line.startsWith('    ')) return [];
    line = line.trim();
    const cells = [];
    let start = 0;
    for (const token of line.matchAll(/\\[\\`|]|`[^`]+`|\|/g)) {
      if (token[0] !== '|') continue;
      if (token.index) cells.push(line.slice(start,token.index).trim());
      start = token.index + 1;
    }
    if (start && start < line.length) cells.push(line.slice(start).trim());
    return cells;
  }

  function tableRow(line) {
    if (line.startsWith(fence) || line.startsWith('>') || marker(line) ||
        (budget.story && (line.startsWith('## ') || line.startsWith('### ')))) return [];
    return tableCells(line);
  }

  function table() {
    if (i+1 >= lines.length || !lines[i].includes('|') || !lines[i+1].includes('-')) return false;
    const divider = tableCells(lines[i+1]);
    if (!divider.length || !divider.every(cell => /^:?-+:?$/.test(cell))) return false;
    const header = tableRow(lines[i]);
    if (header.length !== divider.length) return false;
    const align = divider.map(cell => !cell.endsWith(':') ? '' : cell.startsWith(':') ? 'center' : 'right');

    function row(parent, tag, cells) {
      const tr = child(parent,'tr');
      for (const [j, cell] of cells.entries()) {
        const node = child(tr,tag);
        if (align[j]) node.className = align[j];
        inline(node,cell.replaceAll('\\|','|'));
      }
    }
    if (plain && blank) out.append('\n');
    const scroll = child(out,'div');
    scroll.className = 'table-scroll';
    const grid = child(scroll,'table');
    row(child(grid,'thead'),'th',header);
    const body = child(grid,'tbody');
    i += 2;
    while (i < lines.length) {
      const cells = tableRow(lines[i]);
      if (cells.length !== header.length) break;
      row(body,'td',cells);
      i++;
    }
    return true;
  }
  while (i < lines.length) {
    if (table()) {
      plain = false;
      continue;
    }
    const pattern = marker(lines[i]);
    const quote = lines[i].startsWith('>');
    if (plain && blank && (pattern || quote)) out.append('\n');
    if (pattern) {
      list(out,-1,pattern);
      plain = false;
      continue;
    }
    const line = lines[i++];
    if (line.startsWith(fence)) {
      if (line.length >= 6 && line.endsWith(fence)) code(line.slice(3,-3));
      else {
        const start = i;
        while (i < lines.length && lines[i].trim() !== fence) i++;
        code(lines.slice(start,i).join('\n'),line.slice(3).trim().toLowerCase());
        i++;
      }
    } else if (line.startsWith('    ')) {
      const block = [line.slice(4)];
      while (i < lines.length && lines[i].startsWith('    ')) block.push(lines[i++].slice(4));
      code(block.join('\n'));
    } else if (budget.story && (line.startsWith('## ') || line.startsWith('### '))) {
      const sub = line[2] === '#';
      inline(child(out,sub ? 'h3' : 'h2'),line.slice(sub ? 4 : 3).trim());
    } else if (budget.story && line === '---') child(out,'hr');
    else if (quote) inline(child(out,'q'),line.slice(1).trim());
    else {
      if (plain) out.append('\n');
      inline(out,line);
      plain = true;
      blank = line === '';
      continue;
    }
    plain = false;
  }
  return out;
}

// An anonymous comment is final. Let the writer check it locally before
// spending the pass. Neither the draft nor the pass goes to a preview API.
const anonymous = document.getElementById('anonymous-comment');
if (anonymous) {
  const field = anonymous.elements.text;
  const preview = document.getElementById('comment-preview');
  function update() {
    preview.parentElement.hidden = !field.value.trim();
    preview.replaceChildren(previewBody(field.value.replace(/^\n+|\n+$/g,'')));
  }
  field.addEventListener('input',update);
  window.addEventListener('pageshow',update);
  update();
}

const editor = document.getElementById('edit-comment');
if (editor) {
  const field = editor.elements.text;
  const heading = document.getElementById('preview-title');
  const preview = document.getElementById('comment-preview');
  const save = editor.querySelector('button');
  const status = editor.querySelector('[role=status]');
  const saved = Array.from(preview.childNodes);
  const warn = event => { event.preventDefault(); event.returnValue = true; };
  let dirty;

  function update() {
    const changed = field.value !== field.defaultValue || editor.hasAttribute('data-draft');
    const restored = dirty && !changed;
    if (changed !== dirty) {
      dirty = changed;
      heading.textContent = changed ? 'Live preview' : 'Saved';
      save.textContent = changed ? 'Save' : 'Saved';
      save.disabled = !changed;
      status.textContent = changed ? 'Unsaved changes' : '';
    }
    if (!changed) {
      window.removeEventListener('beforeunload',warn);
      // Reuse the server's published version on first load and after undo.
      if (restored) preview.replaceChildren(...saved);
      return;
    }
    window.addEventListener('beforeunload',warn);

    const scroll = preview.scrollTop;
    preview.replaceChildren(previewBody(field.value.replace(/^\n+|\n+$/g,'')));
    // Keep the tail visible when typing at the end of a long comment.
    preview.scrollTop = field.selectionStart === field.value.length ? preview.scrollHeight : scroll;
  }
  field.addEventListener('input',update);
  editor.addEventListener('submit',() => window.removeEventListener('beforeunload',warn));
  window.addEventListener('pageshow',update);
  update();
}

// A blank line outside a fence is a safe restart point for the parser.
// Group short paragraphs to keep the number of DOM operations bounded.
// The blank line belongs to the previous group, so the next one starts in
// plain-text state. A missing closing fence consumes the rest of the draft.
function* sections(text) {
  const lines = text.split('\n');
  let start = 0, size = 0, code = false;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    size += line.length + 1;
    if (code) {
      if (line.trim() === '```') code = false;
    } else if (line.startsWith('```')) {
      code = line.length < 6 || !line.endsWith('```');
    } else if (!line && size >= 512) {
      yield lines.slice(start,i+1).join('\n');
      start = i+1;
      size = 0;
    }
  }
  if (start < lines.length) yield lines.slice(start).join('\n');
}

// Reuse unchanged sections, even after an insertion. The link and syntax
// budgets flow across section boundaries just as they do on the server.
function storyPreview(container) {
  let previous = [];
  return text => {
    const budget = {story:true, links:128, highlights:2048};
    const parts = Array.from(sections(text));
    const next = [];
    let suffix = 0;
    while (suffix < Math.min(previous.length,parts.length) &&
           previous.at(-1 - suffix).source === parts.at(-1 - suffix)) suffix++;
    for (const [i, source] of parts.entries()) {
      const remaining = parts.length - i;
      let part = remaining <= suffix ? previous.at(-remaining) :
        i < previous.length - suffix ? previous[i] : null;
      if (!part || part.source !== source || part.first !== (i === 0) ||
          part.links !== budget.links || part.highlights !== budget.highlights) {
        const node = document.createElement('div');
        part = {node, source, first:i === 0, links:budget.links, highlights:budget.highlights};
        node.append(previewBody(source,budget,i > 0));
        part.after = {...budget};
      } else Object.assign(budget,part.after);
      next.push(part);
    }
    const keep = new Set(next);
    for (const part of previous) if (!keep.has(part)) part.node.remove();
    let cursor = container.firstChild;
    for (const part of next) {
      if (part.node !== cursor) container.insertBefore(part.node,cursor);
      else cursor = cursor.nextSibling;
    }
    previous = next;
  };
}

const writing = document.getElementById('writing');
if (writing) import('./writer.js?v=3').then(module => module.setup(writing,storyPreview));
