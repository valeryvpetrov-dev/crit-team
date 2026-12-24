'use strict';

const $ = id => document.getElementById(id);
const queue = $('reviews');
const status = $('status');
// A delayed list response must never erase the result of a user action.
const openStatus = $('openStatus');
const refresh = $('refresh');
const notifications = $('notifications');
let interval = 30_000;
let timer;
let seen;
let loading = false;
let audio;
let opening = false;
// A list response can lack parent SHAs. Do not retry a rejected chain on
// every poll. A manual refresh explicitly asks for another attempt.
const rejectedStacks = new Set();
let reviews = [];
let filter = 'all';
const search = $('search');
const groups = [['all', 'All'], ['open', 'Open'], ['assigned', 'Assigned'], ['finished', 'Finished']];
const hints = {
  check_gh: 'Check gh auth status and your repository access.',
  check_glab: 'Check glab auth status and your repository access.',
  project_mismatch: 'Check the configured project and the clone’s origin URL.',
  revision_changed: 'The review changed. Refresh Inbox before opening it.',
  stack_changed: 'The branch no longer includes the current parent revision. Open the single review or use Refresh to retry after the stack updates.',
  fetch_commits: 'Fetch the base and head into the configured clone, then retry.',
  folder_changed: 'Check the directory configured for documents.',
  too_many_results: 'This source has more results than the plugin can load.',
};
function explain(message) {
  return message.replace(/plugin returned ([a-z_]+)/g, (original, code) => Object.hasOwn(hints, code) ? hints[code] : original);
}
for (const [value, title] of groups) {
  const tab = element('button', title);
  tab.type = 'button';
  tab.dataset.state = value;
  tab.addEventListener('click', () => { filter = value; render(); });
  $('filters').appendChild(tab);
}
search.addEventListener('input', render);

const key = new URLSearchParams(location.hash.slice(1)).get('key');
if (key && /^[a-zA-Z0-9_-]{43}$/.test(key)) {
  localStorage.setItem('crit-team-inbox-key', key);
  history.replaceState(null, '', location.pathname + location.search);
}
const authorization = () => 'Bearer ' + (localStorage.getItem('crit-team-inbox-key') || '');

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function safeLocal(value) {
  try {
    const url = new URL(value);
    if (url.protocol === 'http:' && (['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) || /^review-[a-f0-9]{24}\.localhost$/.test(url.hostname))
        && !url.username && !url.password) return url.href;
  } catch {
    // Invalid links are omitted.
  }
  return '';
}

function button(label, key, handler) {
  const node = element('button', label);
  node.type = 'button';
  node.dataset.key = key;
  node.addEventListener('click', handler);
  return node;
}

function cardKey(card) {
  return [card.plugin, card.id, card.generation, card.head, card.round].join(':');
}

async function open(card, scope, trigger) {
  if (opening) return;
  opening = true;
  trigger.disabled = true;
  openStatus.textContent = 'Opening review…';
  try {
    const response = await fetch('/api/open', {
      method: 'POST',
      headers: {'Content-Type': 'application/json', Authorization: authorization()},
      body: JSON.stringify({plugin: card.plugin, id: card.id, head: card.head, scope}),
    });
    if (!response.ok) throw new Error((await response.text()).trim());
    const url = safeLocal((await response.json()).url);
    if (!url) throw new Error('Review returned an invalid URL.');
    location.assign(url);
  } catch (error) {
    openStatus.textContent = explain(error.message || 'Could not open the review.');
    opening = false;
    trigger.disabled = false;
    if (scope === 'stack' && error.message === 'plugin returned stack_changed') {
      rejectedStacks.add(cardKey(card));
      trigger.hidden = true;
    }
  }
}

function renderCard(card) {
  const row = element('li');
  const label = element('div', '', 'entry');
  row.dataset.state = card.state;
  const verdict = {approved: 'Approved', changes_requested: 'Changes requested', discussed: 'Discussed'};
  if (card.state === 'finished' && Object.hasOwn(verdict, card.verdict)) {
    label.appendChild(element('span', verdict[card.verdict], 'badge ' + card.verdict));
  }
  label.appendChild(element('strong', card.title));
  const parts = [card.project, card.kind, card.head?.slice(0, 8), card.round ? 'Round ' + card.round : ''];
  if (card.priority) parts.push(['', 'Low', 'Medium', 'High'][card.priority]);
  if (card.started_at && !card.started_at.startsWith('0001-')) {
    parts.push(new Date(card.started_at).toLocaleString());
  }
  label.appendChild(element('p', parts.filter(Boolean).join(' · '), 'meta'));
  row.appendChild(label);

  const actions = element('div', '', 'actions');
  const key = cardKey(card);
  const localURL = safeLocal(card.url);
  if (localURL) {
    const link = element('a', 'Open review', 'button');
    link.href = localURL;
    link.dataset.key = key;
    actions.appendChild(link);
  } else if (card.state === 'assigned' && card.plugin) {
    actions.appendChild(button('Open review', key, e => open(card, 'layer', e.currentTarget)));
    if (card.has_delta) actions.appendChild(button('View changes since review', key + ':delta', e => open(card, 'delta', e.currentTarget)));
    if (card.has_stack && !rejectedStacks.has(key)) actions.appendChild(button('View full stack', key + ':stack', e => open(card, 'stack', e.currentTarget)));
  }
  if (card.state === 'finished' && /^[a-f0-9]{12}$/.test(card.id) &&
      /^[0-9TZ.:+-]+$/.test(card.generation) && Number.isSafeInteger(card.round) && card.round > 0) {
    const command = 'crit-team team result --session ' + card.id + ' --generation ' + card.generation + ' --round ' + card.round;
    actions.appendChild(button('Copy result command', key + ':copy', async () => {
      try {
        await navigator.clipboard.writeText(command);
        status.textContent = 'Copied. Run the command in your terminal to read the saved review.';
      } catch {
        status.textContent = command;
      }
    }));
  }
  if (actions.childElementCount) row.appendChild(actions);
  return row;
}

function render() {
  const terms = search.value.toLowerCase().trim().split(/\s+/);
  const matches = reviews.filter(card => {
    const text = [card.title, card.project, card.kind, card.head, card.plugin, card.verdict?.replaceAll('_', ' ')].join(' ').toLowerCase();
    return terms.every(term => text.includes(term));
  });
  groups.forEach(([state, title], index) => {
    const tab = $('filters').children[index];
    const count = matches.filter(card => state === 'all' || card.state === state).length;
    tab.replaceChildren(document.createTextNode(title), element('span', String(count)));
    tab.setAttribute('aria-pressed', String(filter === state));
  });
  const cards = matches.filter(card => filter === 'all' || card.state === filter);
  const focused = queue.contains(document.activeElement) ? document.activeElement.dataset.key : null;
  queue.replaceChildren();
  for (const [title, state] of [['Open', 'open'], ['Assigned', 'assigned'], ['Finished', 'finished']]) {
    const group = cards.filter(card => card.state === state);
    if (!group.length) continue;
    const list = element('ul');
    for (const card of group) list.appendChild(renderCard(card));
    queue.append(element('h2', title), list);
  }
  if (!cards.length) {
    queue.append(element('p', reviews.length ? 'No matching reviews. Try a different filter or search.' : 'Your Inbox is empty.', 'empty'));
  }
  if (focused) queue.querySelector('[data-key="' + CSS.escape(focused) + '"]')?.focus({preventScroll: true});
}

function ping() {
  if (!audio || audio.state !== 'running') return;
  const tone = audio.createOscillator();
  const gain = audio.createGain();
  tone.frequency.value = 620;
  gain.gain.setValueAtTime(0.06, audio.currentTime);
  gain.gain.exponentialRampToValueAtTime(0.001, audio.currentTime + 0.19);
  tone.connect(gain).connect(audio.destination);
  tone.start();
  tone.stop(audio.currentTime + 0.20);
}

function signal(cards, enabled) {
  const open = cards.filter(card => card.state !== 'finished');
  const newCards = seen ? open.filter(card => !seen.has(cardKey(card))) : [];
  seen = new Set(open.map(cardKey));
  notifications.hidden = !enabled || !('Notification' in window);
  if (newCards.length && enabled) {
    ping();
    if ('Notification' in window && Notification.permission === 'granted') {
      new Notification(newCards.length === 1 ? newCards[0].title : 'New reviews in Crit Team');
    }
  }
}

async function reload(manual = false) {
  if (loading) return;
  const retry = manual ? new Set(rejectedStacks) : null;
  if (manual && !opening) openStatus.textContent = '';
  loading = true;
  window.clearTimeout(timer);
  refresh.setAttribute('aria-disabled', 'true');
  try {
    const sentAuthorization = authorization();
    const response = await fetch('/api/reviews', {headers: {Authorization: sentAuthorization}});
    if (response.status === 401) {
      if (sentAuthorization === authorization()) localStorage.removeItem('crit-team-inbox-key');
      throw new Error('Open the private Inbox URL printed in your terminal.');
    }
    if (!response.ok) throw new Error('Could not load reviews.');
    const data = await response.json();
    interval = data.refresh * 1000;
    status.textContent = explain(data.errors?.join(' ') || '');
    if (!seen && !data.reviews.length) $('start').open = true;
    reviews = data.reviews;
    if (retry) for (const key of retry) rejectedStacks.delete(key);
    if (!data.errors?.length && rejectedStacks.size) {
      const current = new Set(reviews.filter(card => card.has_stack).map(cardKey));
      for (const key of rejectedStacks) if (!current.has(key)) rejectedStacks.delete(key);
    }
    if (!opening) render();
    signal(data.reviews, data.notifications);
  } catch (error) {
    status.textContent = error.message || 'Could not load reviews.';
  } finally {
    refresh.removeAttribute('aria-disabled');
    loading = false;
    timer = window.setTimeout(reload, interval);
  }
}

window.addEventListener('pageshow', event => {
  if (!event.persisted) return;
  if (opening) openStatus.textContent = '';
  opening = false;
  render();
  reload();
});
refresh.addEventListener('click', () => reload(true));
notifications.addEventListener('click', async () => {
  audio ??= new AudioContext();
  await audio.resume();
  const permission = await Notification.requestPermission();
  status.textContent = permission === 'granted' ? 'Notifications enabled.' : 'Desktop notifications are unavailable.';
});

document.addEventListener('keydown', event => {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  if (event.target === search) {
    if (event.key === 'Escape') {
      event.preventDefault();
      search.value = '';
      render();
      search.blur();
    }
    if (event.key === 'Enter') queue.querySelector('[data-key]')?.focus();
    return;
  }
  if (event.key === '/') {
    event.preventDefault();
    search.focus();
    return;
  }
  if (!['j', 'k'].includes(event.key)) return;
  const actions = Array.from(queue.querySelectorAll('[data-key]'));
  if (!actions.length) return;
  event.preventDefault();
  const current = actions.indexOf(document.activeElement);
  const next = current === -1 ? (event.key === 'j' ? 0 : actions.length - 1) :
    Math.max(0, Math.min(actions.length - 1, current + (event.key === 'j' ? 1 : -1)));
  actions[next].focus();
});

reload();
