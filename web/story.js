'use strict';

// The server quotes again before accepting a higher price. Keep the live
// quote on this device so typing never sends a draft over the network.
{
  const form = document.querySelector('.story-form');
  const meter = form.querySelector('.story-meter');
  const text = form.elements.text;
  const paid = Number(meter.dataset.paid);
  const tiers = [...meter.querySelectorAll('[data-limit]')].map(el => ({
    limit: Number(el.dataset.limit), price: Number(el.dataset.price)
  }));
  const named = form.querySelector('[data-story-button]');
  const find = form.elements.lookup;
  const counter = document.querySelector('[data-balance]');
  const anonymous = form.querySelector('button[value=anonymous]');
  const hint = form.querySelector('#story-hint');
  const counts = form.querySelectorAll('[data-count],[data-review-count]');
  const review = form.querySelector('#review-story');
  const format = new Intl.NumberFormat(document.documentElement.lang, {useGrouping:'always'}).format;

  // Some browsers emit an input event for every line of a single paste.
  // Read the new value once and skip duplicate notifications.
  let previous, withLink, withTitle;
  function update(event) {
    const raw = text.value;
    const link = meter.hasAttribute('data-link') || !!form.elements.url?.value.trim();
    const balance = Number(counter?.textContent);
    // Keep Enter bound to Post on a funded form. Once a free lookup is
    // offered, a refund must never turn it into a paid submission.
    if (find?.type === 'button' && link && balance < tiers[0].price && form.dataset.view !== 'review') {
      find.type = 'submit';
    }
    const lookup = find?.type === 'submit' && find;
    const titled = !lookup || !!form.elements.title.value.trim();
    if (event?.type === 'input' && raw === previous && link === withLink && titled === withTitle) return;
    previous = raw;
    withLink = link;
    withTitle = titled;
    // A textarea exposes LF line endings. Count each surrogate pair once,
    // with the same whitespace trimming as strings.TrimSpace in Go.
    const first = raw.search(/\P{White_Space}/u);
    let length = 0;
    if (first >= 0) {
      let end = raw.length;
      while (/\p{White_Space}/u.test(raw[end - 1])) end--;
      length = end - first;
      for (let i = first; i < end; i++) {
        const unit = raw.charCodeAt(i);
        if (unit >= 0xdc00 && unit <= 0xdfff) length--;
      }
    }
    const max = link ? tiers[0].limit : tiers[tiers.length - 1].limit;
    const over = length > max;
    for (const count of counts) count.textContent = format(length) + ' / ' + format(max);
    const tier = tiers.find(t => Math.min(length, max) <= t.limit);
    const charge = Math.max(0, tier.price - paid);
    const short = named && charge > balance;
    // Keep actions in place during review, even when posting becomes disabled.
    if (lookup && form.dataset.view !== 'review') {
      lookup.hidden = lookup.disabled = !link;
      named.hidden = link && (short || !titled);
      form.elements.title.required = !link;
    }
    if (named) {
      form.elements.price.value = charge;
      named.disabled = over || short;
      if (review) review.disabled = over;
      for (const price of form.querySelectorAll('[data-charge],[data-review-price]')) price.textContent = charge;
      if (paid) {
        for (const extra of form.querySelectorAll('[data-extension]')) extra.hidden = !charge;
      } else {
        const increase = tier.price - tiers[0].price;
        for (const extra of form.querySelectorAll('[data-extra],[data-review-extra]')) {
          extra.hidden = !increase;
          extra.textContent = /*t:extra*/'Includes %d for length'.replace('%d',increase);
        }
      }
    }
    if (anonymous) anonymous.disabled = over || balance < 12 || !titled;
    let message;
    if (over) {
      message = length - max === 1 ? /*t:trim_one*/'Remove 1 character' :
        /*t:trim_many*/'Remove %d characters'.replace('%d',format(length - max));
      if (link && !paid && length <= tiers[tiers.length - 1].limit) message += /*t:or_clear_the_url*/' or clear the URL';
      message += '.';
    } else if (lookup && link && !short && !titled) {
      message = /*t:add_title*/'Add a title to publish a new story.';
    } else if (lookup && link && short) {
      message = /*t:free_lookup*/'Find an existing discussion for free.';
    } else if (short) {
      message = charge - balance === 1 ? /*t:short_one*/'You need 1 more streetcred for this length.' :
        /*t:short_many*/'You need %d more streetcred for this length.'.replace('%d',charge - balance);
    } else if (link) {
      message = /*t:stories_with_a_url_can_include_up*/'Stories with a URL can include up to 5,000 characters.';
    } else if (!named) {
      message = /*t:your_pass_covers_the_full_story*/'Your pass covers the full story.';
    } else {
      const index = tiers.findIndex(t => t.price > Math.max(paid, tier.price));
      if (index >= 0) {
        const next = tiers[index].price - tiers[index - 1].price;
        message = /*t:next_price*/'Price increases by %d at %s characters.'
          .replace('%d',next).replace('%s',format(tiers[index - 1].limit + 1));
      } else if (paid) {
        message = charge ? /*t:you_only_pay_the_difference_for_the*/'You only pay the difference for the longer story.' : /*t:you_ve_already_paid_for_this_length*/'You’ve already paid for this length.';
      } else {
        message = /*t:the_price_stays_the_same_up_to*/'The price stays the same up to 100,000 characters.';
      }
    }
    // Leave the text intact, even when a paste exceeds the limit.
    text.setCustomValidity(over ? message : '');
    if (hint.textContent !== message) hint.textContent = message;
    meter.classList.toggle('over', Boolean(over || (short && !named.hidden)));
  }
  form.addEventListener('input', update);
  form.addEventListener('balance', update);
  window.addEventListener('pageshow', update);
  update();
}
