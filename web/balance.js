// Shared by the discussion pages and Miniere. Only exchange server snapshots,
// never deltas. A late reply must not roll back a newer transaction.
function trackBalance(counter, changed) {
  let current = {balance:+counter.textContent, tx:+counter.dataset.tx, held:+counter.dataset.held};
  let channel;

  function apply(next) {
    if (!next) return false;
    const {balance, tx, held} = next;
    if (tx <= current.tx || ![balance,tx,held].every(n => Number.isSafeInteger(n) && n >= 0)) return false;
    current = {balance,tx,held};
    counter.dataset.tx = tx;
    counter.dataset.held = held;
    counter.textContent = balance;
    changed?.();
    return true;
  }

  function connect() {
    try {
      channel = new BroadcastChannel('mz:balance:' + counter.dataset.account);
    } catch { return; } // Still update this page if messaging is unavailable.
    channel.onmessage = ({data}) => {
      // A slow page load or a restored page may have missed a transaction.
      if (data?.hello && data.tx < current.tx) channel.postMessage(current);
      else apply(data);
    };
    channel.postMessage({...current, hello:true});
  }

  connect();
  window.addEventListener('pagehide', () => {
    channel?.close();
    channel = null;
  });
  window.addEventListener('pageshow', event => { if (event.persisted) connect(); });

  return (balance,tx,held) => {
    if (apply({balance,tx,held})) channel?.postMessage(current);
  };
}
