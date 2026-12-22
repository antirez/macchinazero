// Passkeys enhance the existing forms. Never prompt for login on page load.
(() => {
  const api = window.PublicKeyCredential;
  const enrolled = document.currentScript.hasAttribute('data-enrolled');
  const login = document.querySelector('form[action="/login"]');
  const section = document.querySelector('#passkeys');
  const unavailable = document.querySelector('[data-passkey-unavailable]');
  if (section) {
    const open = () => { if (location.hash === '#passkeys') section.open = true; };
    window.addEventListener('hashchange',open);
    open();
  }
  const failure = /*t:passkey_error*/'Couldn’t complete the passkey request. Try again or use your access key.';

  // Safari and other browsers supported conditional UI before the JSON helpers.
  const bytes = s => Uint8Array.from(atob(s.replace(/-/g,'+').replace(/_/g,'/')), c => c.charCodeAt(0));
  const encode = b => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'');
  function options(value, creating) {
    const parse = creating ? api.parseCreationOptionsFromJSON : api.parseRequestOptionsFromJSON;
    if (parse) return parse.call(api,value);
    value.challenge = bytes(value.challenge);
    if (creating) value.user.id = bytes(value.user.id);
    for (const key of value.allowCredentials || value.excludeCredentials || []) key.id = bytes(key.id);
    return value;
  }
  function stringify(credential) {
    if (credential.toJSON) return JSON.stringify(credential);
    const {id, type, rawId, response} = credential;
    const data = {};
    for (const key of ['clientDataJSON','attestationObject','authenticatorData','signature','userHandle']) {
      if (response[key]) data[key] = encode(response[key]);
    }
    data.transports = response.getTransports?.();
    return JSON.stringify({id, type, rawId:encode(rawId), response:data,
      clientExtensionResults:credential.getClientExtensionResults()});
  }

  async function begin(path, fields, signal) {
    const res = await fetch(path,{method:'POST', body:fields, signal, redirect:'error'});
    if (!res.ok) {
      const message = res.headers.get('Content-Type')?.startsWith('text/plain') && (await res.text()).trim();
      throw new Error(message || failure);
    }
    return options((await res.json()).publicKey,path === '/passkeys/add');
  }
  function finish(path, fields, credential) {
    // Use a normal navigation for redirects, key confirmations and downloads.
    // Send only the fields that were verified, even if the form has since changed.
    fields.delete('key');
    fields.set('passkey',stringify(credential));
    const post = document.createElement('form');
    post.method = 'post';
    post.action = path;
    post.hidden = true;
    for (const [name,value] of fields) {
      const input = document.createElement('input');
      input.type = 'hidden';
      input.name = name;
      input.value = value;
      post.append(input);
    }
    document.body.append(post);
    // Notify the normal logout handler only after the user has confirmed.
    post.requestSubmit();
    setTimeout(() => post.remove(),0);
  }

  function autofill() {
    let pending, timer;
    function stop() {
      clearTimeout(timer);
      pending?.abort();
      pending = null;
    }
    async function start() {
      if (document.hidden || pending) return;
      const controller = new AbortController();
      pending = controller;
      const fields = new URLSearchParams({csrf:login.elements.csrf.value,next:login.elements.next.value});
      // Refresh only while visible. A stale tab can resume on return.
      timer = setTimeout(() => { stop(); start(); }, 240000);
      try {
        const request = new URLSearchParams(fields);
        request.set('target','/login');
        const publicKey = await begin('/passkeys/options',request,controller.signal);
        const credential = await navigator.credentials.get({publicKey,mediation:'conditional',signal:controller.signal});
        if (credential && !controller.signal.aborted) {
          stop();
          finish('/login',fields,credential);
        }
      } catch {
        // Lack of a provider, cancellation and network failures leave normal login intact.
        if (pending === controller) stop();
      }
    }
    login.addEventListener('submit',stop);
    login.elements.name.addEventListener('focus',start);
    window.addEventListener('pagehide',stop);
    window.addEventListener('pageshow',start);
    document.addEventListener('visibilitychange',start);
    start();
  }

  function enhance(input) {
    const form = input.form;
    const path = form.getAttribute('action');
    const adding = path === '/passkeys/add';
    if (!adding && !enrolled) return;
    const error = document.createElement('div');
    error.className = 'passkey-error';
    error.setAttribute('role','alert');
    error.hidden = true;
    const label = input.closest('label');
    label.after(error);
    if (enrolled) {
      const toggle = document.createElement('label');
      toggle.className = 'use-passkey';
      const check = document.createElement('input');
      check.type = 'checkbox';
      check.defaultChecked = true;
      check.autocomplete = 'off';
      toggle.append(check, /*t:passkey_confirm*/'Confirm with a passkey');
      label.before(toggle);
      const update = () => {
        input.disabled = label.hidden = check.checked;
        error.hidden = true;
      };
      check.addEventListener('change',update);
      update();
    }
    form.addEventListener('submit',async e => {
      if (form.hasAttribute('aria-busy')) return e.preventDefault();
      if (e.submitter?.formNoValidate || (!adding && !input.disabled)) return;
      e.preventDefault();
      const fields = new URLSearchParams(new FormData(form));
      if (e.submitter?.name) fields.append(e.submitter.name,e.submitter.value);
      form.setAttribute('aria-busy','true');
      error.hidden = true;
      try {
        let credential;
        if (input.disabled) {
          const request = new URLSearchParams(fields);
          request.set('target',path);
          const publicKey = await begin('/passkeys/options',request);
          credential = await navigator.credentials.get({publicKey});
          if (!adding) return finish(path,fields,credential);
          fields.set('passkey',stringify(credential));
        }
        const publicKey = await begin('/passkeys/add',fields);
        input.value = '';
        credential = await navigator.credentials.create({publicKey});
        finish('/passkeys/register',fields,credential);
      } catch (err) {
        if (err.name === 'AbortError') return;
        error.textContent = err.name === 'InvalidStateError'
          ? /*t:passkey_duplicate*/'This device or password manager already has a passkey for this account.'
          : err.name === 'Error' ? err.message : failure;
        error.hidden = false;
      } finally {
        form.removeAttribute('aria-busy');
      }
    });
  }

  if (api && navigator.credentials && !login) {
    for (const input of document.querySelectorAll('input[type=password][name=key]')) enhance(input);
  }
  async function checkSupport() {
    let available = false;
    try {
      available = !!navigator.credentials && !!(await api?.isConditionalMediationAvailable?.());
    } catch {}
    if (unavailable) unavailable.hidden = available;
    if (!available) return;
    for (const el of document.querySelectorAll('[data-passkey-supported]')) el.hidden = false;
    if (login) autofill();
  }
  if (login || section || document.querySelector('[data-passkey-supported]')) checkSupport();
})();
