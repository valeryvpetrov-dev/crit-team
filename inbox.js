'use strict';

const ui = window.crit.teamUI;
const {element} = ui;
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
let opening = false;
// A list response can lack parent SHAs. Do not retry a rejected chain on
// every poll. A manual refresh explicitly asks for another attempt.
const rejectedStacks = new Set();
let reviews = [];
let filter = 'all';
const search = $('search');
const russian = uiLanguage() === 'ru';
function uiLanguage() { return window.crit.i18n?.language || 'en'; }
const t = window.crit.i18n?.t || (en => en);
if (window.crit.i18n) notifications.before(window.crit.i18n.picker(true, () => authorization()));
if (russian) {
  document.documentElement.lang = 'ru';
  for (const node of document.querySelectorAll('[data-ru]')) node.textContent = node.dataset.ru;
  $('projectScope').setAttribute('aria-label', 'Проект');
  search.placeholder = 'Поиск по названию, проекту или SHA';
  search.setAttribute('aria-label', 'Поиск ревью');
  $('filters').setAttribute('aria-label', 'Статус ревью');
}
for (const [id, label] of [['refresh', 'Обновить'], ['toggleSearch', 'Поиск и фильтры'], ['notifications', 'Включить уведомления']]) {
  const button = $(id);
  if (russian) button.setAttribute('aria-label', label);
  button.title = button.getAttribute('aria-label');
}
function connection(state, text) {
  $('live').className = 'viewed-count ' + state;
  $('live').textContent = text;
  $('live').title = text;
}
connection('pending', t('Connecting', 'Подключение'));
const groups = [
  ['all', t('All', 'Все')], ['open', t('Open', 'Открытые')],
  ['assigned', t('Incoming', 'Входящие')], ['finished', t('Finished', 'Завершённые')],
];
const hints = {
  check_gh: t('Check gh auth status and your repository access.', 'Проверь gh auth status и доступ к репозиторию.'),
  check_glab: t('Check glab auth status and your repository access.', 'Проверь glab auth status и доступ к репозиторию.'),
  project_mismatch: t('Check the configured project and the clone’s origin URL.', 'Проверь проект и адрес origin в локальной копии.'),
  revision_changed: t('The review changed. Refresh Inbox before opening it.', 'Версия изменилась. Обнови Inbox перед открытием.'),
  stack_changed: t('The branch no longer includes the current parent revision. Open the single review or use Refresh to retry after the stack updates.', 'Родительская ветка изменилась. Открой один MR или обнови Inbox, когда цепочка будет готова.'),
  fetch_commits: t('Fetch the base and head into the configured clone, then retry.', 'Загрузи оба коммита в локальную копию и попробуй снова.'),
  folder_changed: t('Check the directory configured for documents.', 'Проверь папку с документами.'),
  too_many_results: t('This source has more results than the plugin can load.', 'В источнике слишком много результатов для загрузки.'),
};
function explain(message) {
  return message.replace(/plugin returned ([a-z_]+)/g, (original, code) => Object.hasOwn(hints, code) ? hints[code] : original);
}
for (const [value, title] of groups) {
  const tab = ui.button(title);
  tab.dataset.state = value;
  tab.addEventListener('click', () => { filter = value; render(); });
  $('filters').appendChild(tab);
}
search.addEventListener('input', render);

// The catalog select stays the source of truth for storage, counts and filtering.
function projectPicker(select, mark) {
  const box = element('div', '', 'project-picker');
  const trigger = ui.button('', 'project-trigger');
  const list = element('div', '', 'project-options');
  const label = select.getAttribute('aria-label');
  list.id = select.id + '-list';
  list.hidden = box.hidden = true;
  list.setAttribute('role', 'listbox');
  list.setAttribute('aria-label', label);
  trigger.setAttribute('role', 'combobox');
  trigger.setAttribute('aria-label', label);
  trigger.setAttribute('aria-controls', list.id);
  trigger.setAttribute('aria-expanded', 'false');
  box.append(trigger, list);
  select.after(box);
  select.classList.add('project-model');

  let active, prefix = '', lastKey = 0;
  function highlight(row) {
    if (!row) return;
    active?.classList.remove('highlighted');
    active = row;
    row.classList.add('highlighted');
    trigger.setAttribute('aria-activedescendant', row.id);
    row.scrollIntoView({block:'nearest'});
  }
  function toggle(open) {
    list.hidden = !open;
    trigger.setAttribute('aria-expanded', String(open));
    prefix = '';
    if (open) highlight(list.children[select.selectedIndex]);
    else {
      active?.classList.remove('highlighted');
      active = null;
      trigger.removeAttribute('aria-activedescendant');
    }
  }
  function choose(row) {
    toggle(false);
    trigger.focus({preventScroll:true});
    if (row.dataset.value === select.value) return;
    select.value = row.dataset.value;
    select.dispatchEvent(new Event('change', {bubbles:true}));
  }
  trigger.addEventListener('click', () => {
    trigger.focus({preventScroll:true});
    toggle(list.hidden);
  });
  box.addEventListener('focusout', event => {
    if (!box.contains(event.relatedTarget)) toggle(false);
  });
  document.addEventListener('pointerdown', event => {
    if (!list.hidden && !box.contains(event.target)) toggle(false);
  });
  list.addEventListener('mousedown', event => event.preventDefault());
  list.addEventListener('click', event => {
    const row = event.target.closest('[role=option]');
    if (row) choose(row);
  });
  trigger.addEventListener('keydown', event => {
    if (event.isComposing || event.ctrlKey || event.metaKey) return;
    const key = event.key;
    if (key === 'Tab') { toggle(false); return; }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End', 'Enter', ' ', 'Escape'].includes(key) && key.length !== 1) return;
    event.preventDefault();
    event.stopPropagation();
    if (key === 'Escape') return toggle(false);
    const typing = prefix && event.timeStamp - lastKey < 600;
    if (key === 'Enter' || (key === ' ' && !typing)) {
      if (!event.repeat) list.hidden ? toggle(true) : choose(active);
      return;
    }
    if (list.hidden) toggle(true);
    if (key.length !== 1) prefix = '';
    if (key === 'ArrowDown') highlight(active.nextElementSibling);
    else if (key === 'ArrowUp') highlight(active.previousElementSibling);
    else if (key === 'Home') highlight(list.firstElementChild);
    else if (key === 'End') highlight(list.lastElementChild);
    else {
      prefix = (typing ? prefix : '') + key.toLocaleLowerCase(uiLanguage());
      lastKey = event.timeStamp;
      highlight([...list.children].find(row => row.title.toLocaleLowerCase(uiLanguage()).startsWith(prefix)));
    }
  });

  // Preserve the highlighted project when a background refresh changes its count.
  let previous;
  return () => {
    box.hidden = select.hidden || select.selectedIndex < 0;
    if (box.hidden) { toggle(false); previous = null; return; }
    if (previous === select.selectedOptions[0]) return;
    previous = select.selectedOptions[0];
    const pending = active?.dataset.value;
    const items = [...select.options].map((option, i) => {
      const row = element('div', '', 'project-option');
      row.id = list.id + '-' + i;
      row.dataset.value = option.value;
      row.setAttribute('role', 'option');
      row.setAttribute('aria-selected', String(option.selected));
      const split = option.text.lastIndexOf(' · ');
      row.title = option.value || option.text.slice(0, split);
      const icon = element('span', '', option.value ? 'project' : 'project-grid');
      icon.setAttribute('aria-hidden', 'true');
      if (option.value) mark(icon, option.value);
      row.append(icon, element('span', row.title, 'project-label'), ui.badge(option.text.slice(split + 3)));
      return row;
    });
    list.replaceChildren(...items);
    const current = items[select.selectedIndex];
    trigger.title = current.title;
    trigger.value = select.value;
    trigger.replaceChildren(...[...current.children].map(node => node.cloneNode(true)));
    if (!list.hidden) highlight(items.find(row => row.dataset.value === pending) || current);
  };
}

function markProject(tag, project) {
  // Give a project the same palette colour across filters and refreshes.
  let color = 0;
  for (const c of project) color = (color * 31 + c.codePointAt(0)) % 5;
  tag.dataset.color = String(color);
}

const projectScope = $('projectScope');
const projectKey = 'crit-team-inbox-project';
let selectedProject = '';
try { selectedProject = sessionStorage.getItem(projectKey) || ''; } catch { /* Storage is optional. */ }
projectScope.setAttribute('aria-label', t('Project', 'Проект'));
const updateProjectPicker = projectPicker(projectScope, markProject);
projectScope.addEventListener('change', () => {
  selectedProject = projectScope.value;
  updateProjectPicker();
  try {
    if (selectedProject) sessionStorage.setItem(projectKey, selectedProject);
    else sessionStorage.removeItem(projectKey);
  } catch { /* Keep the choice in memory in restricted browsers. */ }
  render();
});

function projectName(card) {
  return card.project || card.plugin || t('Local', 'Локально');
}

function projectReviews() {
  return selectedProject ? reviews.filter(card => projectName(card) === selectedProject) : reviews;
}

function syncProjects() {
  // Keep the selection even when the last review finishes or a source is offline.
  const counts = new Map();
  if (selectedProject) counts.set(selectedProject, 0);
  let total = 0;
  for (const card of reviews) {
    const name = projectName(card);
    const active = card.state === 'finished' ? 0 : 1;
    counts.set(name, (counts.get(name) || 0) + active);
    total += active;
  }
  const projects = [...counts].sort(([a], [b]) => a.localeCompare(b, uiLanguage()));
  const options = [['', t('All projects', 'Все проекты') + ' · ' + total],
    ...projects.map(([name, count]) => [name, name + ' · ' + count])];
  // Replacing identical options interrupts native keyboard navigation on refresh.
  if (projectScope.length !== options.length || options.some(([value, label], i) =>
    projectScope.options[i].value !== value || projectScope.options[i].textContent !== label)) {
    projectScope.replaceChildren(...options.map(([value, label]) => new Option(label, value)));
  }
  projectScope.value = selectedProject;
  projectScope.hidden = !counts.size;
  updateProjectPicker();
}

const authorization = () => '';
function inboxHandoff(value) {
  const url = new URL(value);
  url.searchParams.set('from-inbox', '1');
  return url.href;
}

const safeLocal = window.demoReviewLink;
function button(label, key, handler, classes = '') {
  const node = ui.button(label, classes);
  node.dataset.key = key;
  node.addEventListener('click', handler);
  return node;
}

function cardKey(card) {
  return [card.plugin, card.id, card.generation, card.head, card.round].join(':');
}

async function open(card, scope, trigger) {
  if (frameKey) return showReview(card, scope);
  return requestReview(card, scope, trigger);
}

async function requestReview(card, scope, trigger) {
  if (opening) return;
  opening = true;
  if (trigger) trigger.disabled = true;
  openStatus.textContent = t('Opening review…', 'Открываю ревью…');
  try {
    const response = await fetch('/api/open', {
      method: 'POST',
      headers: {'Content-Type': 'application/json', Authorization: authorization()},
      body: JSON.stringify({plugin: card.plugin, id: card.id, head: card.head, scope,
        // Keep the request under the existing 8 KiB limit even with escaped text.
        project: card.project?.length <= 1024 ? card.project : undefined}),
    });
    if (!response.ok) throw new Error((await response.text()).trim());
    const url = safeLocal((await response.json()).url);
    if (!url) throw new Error('Review returned an invalid URL.');
    if (!trigger) { opening = false; return url; }
    location.assign(inboxHandoff(url));
  } catch (error) {
    openStatus.textContent = explain(error.message || t('Could not open the review.', 'Не удалось открыть ревью.'));
    opening = false;
    if (trigger) trigger.disabled = false;
    if (scope === 'stack' && error.message === 'plugin returned stack_changed') {
      rejectedStacks.add(cardKey(card));
      if (trigger) trigger.hidden = true;
    }
  }
}

// A separate storage key per pin prevents concurrent changes in other
// tabs from overwriting unrelated pins. Never store raw plugin IDs.
const pinPrefix = 'crit-team-inbox-pin:';
const memoryPins = new Map();
function pinned(card) {
  const key = pinPrefix + card.pin_key;
  if (memoryPins.has(key)) return memoryPins.get(key);
  try { return localStorage.getItem(key) === '1'; } catch { return false; }
}

window.addEventListener('storage', event => {
  if (event.key === null || event.key.startsWith(pinPrefix)) {
    if (event.key === null) memoryPins.clear();
    else memoryPins.delete(event.key);
    if (!opening && seen) render();
  }
});

function pinButton(card) {
  const active = pinned(card);
  const label = active ? t('Unpin', 'Открепить') : t('Pin to top', 'Закрепить наверху');
  const pin = button('', cardKey(card) + ':pin', () => {
    const key = pinPrefix + card.pin_key;
    try {
      if (active) localStorage.removeItem(key);
      else localStorage.setItem(key, '1');
      memoryPins.delete(key);
    } catch { memoryPins.set(key, !active); }
    render();
  });
  pin.className = 'pin ft-toggle';
  pin.title = label;
  pin.setAttribute('aria-label', label + ' · ' + card.title);
  pin.setAttribute('aria-pressed', String(active));
  pin.append($('pinIcon').content.cloneNode(true));
  return pin;
}

function timing(card) {
  const time = element('time', '', 'timing crit-story-toc__meta');
  const start = Date.parse(card.started_at);
  if (!Number.isFinite(start) || card.started_at.startsWith('0001-')) return time;
  time.dateTime = card.started_at;
  time.title = new Date(start).toLocaleString(uiLanguage());
  const minutes = Math.max(0, Math.floor((Date.now() - start) / 60000));
  if (minutes === 0) {
    time.textContent = card.state === 'open' ? t('Just opened', 'Только что открыто') : t('Just updated', 'Только что изменено');
    return time;
  }
  const elapsed = minutes < 60 ? minutes + t(' min', ' мин') :
    minutes < 1440 ? Math.floor(minutes / 60) + t(' h', ' ч') : Math.floor(minutes / 1440) + t(' d', ' дн.');
  time.textContent = (card.state === 'open' ? t('Open ', 'Открыто ') : t('Updated ', 'Изменено ')) + elapsed + (card.state === 'open' ? '' : t(' ago', ' назад'));
  return time;
}

const localKinds = new Map([
  ['Document', 'Документ'], ['Merge request', 'Merge request'], ['Watched PR', 'Выбранный PR'],
  ['Watched MR', 'Выбранный MR'], ['files', 'Файлы'], ['git', 'Git'],
]);

const verdicts = {
  approved: t('Approved', 'Одобрено'), changes_requested: t('Changes requested', 'Есть замечания'),
  discussed: t('Discussed', 'Обсудили'),
};
function cardKind(card) {
  return russian ? localKinds.get(card.kind) || card.kind : card.kind;
}

function duration(seconds) {
  if (seconds < 60) return seconds + t(' sec', ' с');
  return Math.floor(seconds / 60) + t(' min', ' мин');
}

function extensionInfo(info, card) {
  const followup = {
    reply: t('New reply', 'Новый ответ'),
    revision: t('New revision', 'Новая версия'),
    unknown: t('Could not check replies', 'Не удалось проверить ответы'),
  };
  const reasons = {
    blocking: t('Dependent MRs · ', 'Зависимых MR · ') + card.blocks,
    quick: t('Short review', 'Короткое ревью'),
    waiting: t('Waiting over a day', 'Ждёт больше суток'),
    assigned: t('Assigned to you', 'Назначено тебе'),
    revision: t('Follow-up', 'Повторное ревью'),
    reply: t('New reply', 'Новый ответ'),
  };
  const preparation = {
    preparing: t('Preparing snapshot', 'Готовлю снимок'),
    ready: t('Snapshot ready', 'Снимок готов'),
    restored: t('Guide restored', 'Обзор восстановлен'),
    failed: t('Preload failed. Open to retry.', 'Не удалось подготовить. Открой для повторной попытки.'),
  };
  if (Object.hasOwn(followup, card.followup)) {
    info.append(element('span', followup[card.followup], 'followup'));
  }
  if (Object.hasOwn(reasons, card.priority_reason) && card.priority_reason !== card.followup) {
    info.append(element('span', reasons[card.priority_reason]));
  }
  if (Object.hasOwn(preparation, card.preparation)) info.append(element('span', preparation[card.preparation]));
  if (card.estimate_minutes) info.append(element('span', '≈ ' + card.estimate_minutes + t(' min', ' мин')));
  if (card.active_seconds) info.append(element('span', t('Active ', 'Активно ') + duration(card.active_seconds)));
}

function renderAnalytics(stats) {
  const summary = $('analytics');
  summary.hidden = !stats;
  summary.textContent = stats ? [
    t('Active time ', 'Активное время ') + duration(stats.active_seconds),
    t('Finished ', 'Завершено ') + stats.finished,
    t('Approved ', 'Одобрено ') + stats.approved,
    t('Changes requested ', 'С замечаниями ') + stats.changes_requested,
    t('Discussed ', 'Обсудили ') + stats.discussed,
  ].join(' · ') : '';
}

function renderCard(card) {
  const row = element('li', '', 'card crit-story-toc__item');
  const text = element('div', '', 'text crit-story-toc__main');
  const title = element('div', '', 'title crit-story-toc__title');
  const info = element('div', '', 'info');
  const key = cardKey(card);
  row.dataset.state = card.state;
  const finished = card.state === 'finished';
  const project = projectName(card);
  const tag = element('span', project, 'project');
  markProject(tag, project);
  if (finished) {
    info.append(tag);
    if (Object.hasOwn(verdicts, card.verdict)) info.append(element('span', verdicts[card.verdict], card.verdict));
    if (card.started_at && !card.started_at.startsWith('0001-')) info.append(element('span', new Date(card.started_at).toLocaleString(uiLanguage())));
  } else {
    row.append(tag, timing(card), pinButton(card));
  }
  const localURL = safeLocal(card.url);
  let primary;
  if (localURL) {
    primary = element('a', card.title);
    primary.href = inboxHandoff(localURL);
    primary.addEventListener('click', event => {
      if (!frameKey || finished || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      showReview(card, card.scope || 'layer');
    });
    primary.dataset.key = key;
  } else if (card.state === 'assigned' && card.plugin) {
    primary = button(card.title, key, e => open(card, 'layer', e.currentTarget));
  }
  if (primary) {
    primary.className = 'primary';
    primary.title = t('Open review', 'Открыть ревью') + ' · ' + project;
    title.append(primary);
  } else {
    title.textContent = card.title;
  }
  if (!finished && card.agent_guide === 'preparing') {
    info.append(element('span', t('Preparing guide', 'Подготовка глав')));
  }
  if (card.agent_job === 'retry') info.append(element('span', t('No answer saved. Ask again.', 'Ответ не сохранён. Повтори вопрос.')));
  extensionInfo(info, card);
  const kind = cardKind(card);
  for (const label of [kind, card.priority === 1 && t('Low priority', 'Низкий приоритет'), card.head?.slice(0, 8), card.round ? t('Round ', 'Раунд ') + (card.round + (card.agent_turns || 0)) : '']) {
    if (label) info.append(element('span', label));
  }
  if (card.state === 'assigned' && card.plugin) {
    if (card.has_delta) info.append(button(t('View changes since review', 'С прошлого ревью'), key + ':delta', e => open(card, 'delta', e.currentTarget)));
    if (card.has_stack && !rejectedStacks.has(key)) info.append(button(t('View full stack', 'Вся цепочка'), key + ':stack', e => open(card, 'stack', e.currentTarget)));
  }
  text.append(title, info);
  row.append(text);
  if (finished && /^[a-f0-9]{12}$/.test(card.id) &&
      /^[0-9TZ.:+-]+$/.test(card.generation) && Number.isSafeInteger(card.round) && card.round > 0) {
    const command = 'crit-team team result --session ' + card.id + ' --generation ' + card.generation + ' --round ' + card.round;
    const copy = button(t('Copy result command', 'Скопировать команду'), key + ':copy', async () => {
      try {
        await navigator.clipboard.writeText(command);
        status.textContent = t('Copied. Run the command in your terminal to read the saved review.', 'Команда скопирована. Выполни её в терминале, чтобы прочитать результат.');
      } catch {
        status.textContent = command;
      }
    }, 'btn btn-sm');
    row.append(copy);
  }
  return row;
}

const levels = [
  t('Pinned', 'Закреплённые'), t('High priority', 'В первую очередь'), t('Follow-up reviews', 'Повторные ревью'),
  t('Medium priority', 'Средний приоритет'), t('Incoming reviews', 'Входящие ревью'), t('Other reviews', 'Остальные'),
];

function levelFor(card) {
  if (pinned(card)) return 0;
  if (card.priority === 3) return 1;
  if (card.priority === 1) return 5;
  if (card.has_delta || card.round > 1 || card.followup === 'reply' || card.followup === 'revision') return 2;
  if (card.priority === 2) return 3;
  return card.plugin && !card.own ? 4 : 5;
}

function column(id, label, cards) {
  const section = element('section', '', 'queue-column');
  section.id = id;
  section.setAttribute('aria-labelledby', id + '-heading');
  const heading = element('h2', label, 'line');
  heading.id = id + '-heading';
  heading.append(ui.badge(cards.length));
  section.append(heading);
  if (!cards.length) section.append(element('p', t('No active reviews', 'Нет активных ревью')));
  const buckets = levels.map(() => []);
  for (const card of cards) buckets[levelFor(card)].push(card);
  buckets.forEach((items, level) => {
    if (!items.length) return;
    const group = element('section', '', 'group');
    const divider = ui.divider(levels[level]);
    divider.id = id + '-level-' + level;
    group.setAttribute('aria-labelledby', divider.id);
    const rank = element('span', level ? 'P' + level : '', 'rank crit-story-toc__index');
    rank.dataset.level = level;
    if (!level) rank.append($('pinIcon').content.cloneNode(true));
    divider.prepend(rank);
    divider.append(element('span', items.length, 'total'));
    const list = element('ul', '', 'crit-story-toc');
    list.append(...items.map(renderCard));
    group.append(divider, list);
    section.append(group);
  });
  return section;
}

function render() {
  const terms = search.value.toLowerCase().trim().split(/\s+/);
  const matches = projectReviews().filter(card => {
    const verdict = Object.hasOwn(verdicts, card.verdict) ? verdicts[card.verdict] : '';
    const text = [card.title, projectName(card), card.kind, cardKind(card), card.head,
      card.plugin, verdict, card.verdict?.replaceAll('_', ' ')].join(' ').toLowerCase();
    return terms.every(term => text.includes(term));
  });
  groups.forEach(([state, title], index) => {
    const tab = $('filters').children[index];
    const count = matches.filter(card => state === 'all' || card.state === state).length;
    tab.replaceChildren(title, ui.badge(count));
    tab.setAttribute('aria-pressed', String(filter === state));
  });
  const cards = matches.filter(card => filter === 'all' || card.state === filter);
  const active = cards.filter(card => card.state !== 'finished');
  const finished = cards.filter(card => card.state === 'finished');
  const focused = queue.contains(document.activeElement) ? document.activeElement.dataset.key : null;
  const previous = $('history');
  const expanded = previous?.dataset.query === search.value && previous.dataset.filter === filter &&
    previous.dataset.project === selectedProject ? previous.open : null;
  queue.replaceChildren();
  $('count').textContent = active.length;
  $('empty').hidden = cards.length > 0;
  if (!cards.length) {
    $('empty').querySelector('h2').textContent = selectedProject && !search.value && filter === 'all' ?
      t('No reviews for this project. Try All projects.', 'В этом проекте нет ревью. Выбери «Все проекты».') : reviews.length ?
      t('No matching reviews. Try a different filter or search.', 'Ничего не найдено. Измени поиск или фильтр.') :
      t('Your Inbox is empty.', 'Нет активных ревью');
  }
  if (active.length) {
    const rows = element('div');
    rows.id = 'rows';
    const own = card => !card.plugin || card.own;
    rows.append(column('mine', t('My changes', 'Мои изменения'), active.filter(own)),
      column('others', t('Others’ changes', 'Чужие изменения'), active.filter(card => !own(card))));
    queue.append(rows);
  }
  if (finished.length) {
    const history = element('details', null, 'crit-team-details');
    history.id = 'history';
    history.dataset.query = search.value;
    history.dataset.filter = filter;
    history.dataset.project = selectedProject;
    history.open = expanded ?? (!active.length || !!search.value.trim());
    const summary = element('summary', t('Finished', 'Завершённые') + ' · ' + finished.length);
    summary.dataset.key = 'history';
    const list = element('ul', '', 'crit-story-toc');
    list.append(...finished.map(renderCard));
    history.append(summary, list);
    queue.append(history);
  }
  if (focused) queue.querySelector('[data-key="' + CSS.escape(focused) + '"]')?.focus({preventScroll: true});
}

function signal(cards, enabled) {
  const open = cards.filter(card => card.state !== 'finished' && card.agent_guide !== 'preparing');
  // A fast answer can arrive between polls without a visible pending state.
  const notificationKey = card => cardKey(card) + ':' + (card.agent_turns || 0);
  const newCards = seen ? open.filter(card => !seen.has(notificationKey(card))) : [];
  seen = new Set(open.map(notificationKey));
  notifications.hidden = !enabled || !('Notification' in window);
  if (newCards.length && enabled) {
    window.dispatchEvent(new Event('crit-inbox-update'));
    if ('Notification' in window && Notification.permission === 'granted') {
      new Notification(newCards.length === 1 ? newCards[0].title : t('New reviews in Crit Team', 'Новые ревью в Crit Team'));
    }
  }
}

async function reload(manual = false) {
  if (loading) return;
  const poll = ++pollNumber;
  const retry = manual ? new Set(rejectedStacks) : null;
  if (manual && !opening) openStatus.textContent = '';
  loading = true;
  window.clearTimeout(timer);
  refresh.setAttribute('aria-disabled', 'true');
  try {
    const sentAuthorization = authorization();
    const response = await fetch('/api/reviews', {headers: {Authorization: sentAuthorization}});
    if (response.status === 401) {
      const notice = $('teamUpdate');
      if (notice) notice.hidden = true;
      if (sentAuthorization === authorization()) localStorage.removeItem('crit-team-inbox-key');
      connection('off', t('Access required', 'Нужен ключ'));
      status.textContent = t('Open the private Inbox URL printed in your terminal.', 'Открой личную ссылку на Inbox из терминала.');
      reviews = [];
      projectScope.hidden = true;
      projectScope.replaceChildren();
      updateProjectPicker();
      frameKey = '';
      updateViewer(false, poll);
      renderAnalytics(null);
      render();
      $('empty').hidden = true;
      return;
    }
    if (!response.ok) throw new Error(t('Could not load reviews.', 'Не удалось загрузить список ревью.'));
    const data = await response.json();
    const notice = $('teamUpdate');
    if (notice) {
      notice.hidden = !data.update;
      if (data.update) {
        notice.querySelector('summary').textContent = 'Crit Team ' + data.update.version + ' ' + t('available', 'доступен');
        notice.querySelector('p').textContent = data.update.notes;
        notice.querySelector('code').textContent = data.update.local
          ? t('Run crit-team update with the same --source path.', 'Укажи прежний путь --source в команде crit-team update.')
          : 'crit-team update';
      }
    }
    connection('', t('Auto-refresh', 'Автообновление'));
    interval = data.refresh * 1000;
    status.textContent = explain(data.errors?.join(' ') || '');
    if (!seen && !data.reviews.length) $('start').open = true;
    frameKey = data.frame_key || '';
    reviews = data.reviews.filter(card => card.agent_job !== 'pending');
    syncProjects();
    renderAnalytics(data.analytics);
    if (retry) for (const key of retry) rejectedStacks.delete(key);
    if (!data.errors?.length && rejectedStacks.size) {
      const current = new Set(reviews.filter(card => card.has_stack).map(cardKey));
      for (const key of rejectedStacks) if (!current.has(key)) rejectedStacks.delete(key);
    }
    if (!opening) render();
    signal(reviews, data.notifications);
    updateViewer(true, poll, !!data.errors?.length);
  } catch (error) {
    connection('off', t('Offline', 'Нет связи'));
    updateViewer(false, poll);
    status.textContent = error.message || t('Could not load reviews.', 'Не удалось загрузить список ревью.');
  } finally {
    refresh.removeAttribute('aria-disabled');
    loading = false;
    const wait = current?.done && nextOptions().some(preparing);
    timer = window.setTimeout(reload, refreshAfterPoll ? 0 : wait ? Math.min(5000, interval) : interval);
    refreshAfterPoll = false;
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
  window.dispatchEvent(new Event('crit-notifications-enabled'));
  const permission = await Notification.requestPermission();
  status.textContent = permission === 'granted' ? t('Notifications enabled.', 'Уведомления включены.') : t('Desktop notifications are unavailable.', 'Уведомления недоступны.');
});

function showSearch(show) {
  $('tools').hidden = !show;
  $('toggleSearch').setAttribute('aria-expanded', String(show));
  if (show) search.focus();
  else {
    filter = 'all';
    search.value = '';
    render();
  }
}
$('toggleSearch').addEventListener('click', () => showSearch($('tools').hidden));
document.addEventListener('keydown', event => {
  if (viewer.open || event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  if (event.target === projectScope || event.target.closest('.project-picker')) return;
  if (event.target === search) {
    if (event.key === 'Escape') {
      event.preventDefault();
      showSearch(false);
      $('toggleSearch').focus();
    }
    if (event.key === 'Enter') queue.querySelector('#rows .primary, #history[open] .primary, #history[open] button')?.focus();
    return;
  }
  if (event.key === '/') {
    event.preventDefault();
    showSearch(true);
    return;
  }
  if (event.key === 'Escape' && !$('tools').hidden) {
    showSearch(false);
    $('toggleSearch').focus();
    return;
  }
  if (event.key === 'Enter' && event.repeat && event.target.closest('.card')) event.preventDefault();
  const horizontal = ['ArrowLeft', 'ArrowRight'].includes(event.key);
  const vertical = ['ArrowUp', 'ArrowDown'].includes(event.key);
  const linear = ['j', 'k'].includes(event.key);
  if (!horizontal && !vertical && !linear) return;
  if (!linear && event.target !== document.body && !event.target.closest('.card')) return;
  const stacked = window.matchMedia('(max-width: 850px)').matches;
  const current = event.target.closest('.queue-column');
  const scope = !linear && current && !stacked ? current : queue;
  const selector = linear ?
    '#rows .primary, #rows .info button:not([hidden]), #history[open] .primary, #history[open] button' :
    '#rows .primary, #history[open] .primary, #history[open] li:not(:has(.primary)) button';
  const actions = Array.from(scope.querySelectorAll(selector));
  const anchor = actions.includes(event.target) ? event.target :
    event.target.closest('.card')?.querySelector('.primary') || event.target;
  let index = actions.indexOf(anchor);
  let target;
  if (horizontal) {
    if (stacked) return;
    const dest = $(event.key === 'ArrowLeft' ? 'mine' : 'others');
    if (!dest || dest === current) return;
    const targets = dest.querySelectorAll('.primary');
    target = targets[Math.max(0, Math.min(index, targets.length - 1))];
  } else {
    const forward = event.key === 'j' || event.key === 'ArrowDown';
    if (index < 0) index = forward ? 0 : actions.length - 1;
    else index += forward ? 1 : -1;
    target = actions[Math.max(0, Math.min(index, actions.length - 1))];
  }
  if (target) {
    event.preventDefault();
    target.focus({preventScroll: true});
    target.closest('.card').scrollIntoView({block: 'nearest'});
  }
});

// The Inbox owns navigation. The review can only signal a saved Finish or
// veto leaving while it has drafts. A new iframe gets a new message port.
const viewer = $('viewer');
const viewerStatus = $('viewerStatus');
const sequence = window.crit.reviewSequence;
let frameKey = '';
let pollNumber = 0;
let moving = false;
let current;
let refreshAfterPoll = false;
const passed = new Set();

function identity(card) {
  return card.plugin && card.head ?
    [card.plugin, card.source_id || card.id, card.head].join(':') : cardKey(card);
}

function setReceiptTitle(asked) {
  $('continuation').querySelector('h2').textContent = asked ?
    t('Question sent to the agent', 'Вопрос отправлен агенту') : t('Review saved', 'Результат сохранён');
}

function startReturnTimer() {
  const close = element('div', null, 'review-close');
  const countdown = element('span');
  countdown.setAttribute('role', 'timer');
  const keep = ui.button(t('Keep open', 'Оставить открытым'));
  close.append(countdown, keep);
  $('continuation').append(close);


  const page = current;
  const deadline = performance.now() + 3000;
  let timeout;
  function cancel() {
    clearTimeout(timeout);
    // Keep the next button under the pointer until the click lands.
    close.style.visibility = 'hidden';
    if (document.activeElement === keep) {
      ($('nextReview').hidden ? $('leaveReview') : $('nextReview')).focus();
    }
  }
  function tick() {
    if (!viewer.open || current !== page) return;
    const left = deadline - performance.now();
    if (left <= 0) return leaveReview();
    const seconds = Math.ceil(left / 1000);
    countdown.textContent = t('Back to Inbox in ' + seconds + 's', 'Возврат в Inbox через ' + seconds + ' с');
    timeout = setTimeout(tick, Math.min(1000, left));
  }
  keep.onclick = cancel;
  const events = new AbortController();
  page.clearCountdown = () => { events.abort(); clearTimeout(timeout); close.remove(); };
  for (const event of ['pointerdown','keydown','close']) viewer.addEventListener(event, cancel, {once:true,signal:events.signal});
  window.addEventListener('pagehide', cancel, {once:true,signal:events.signal});
  tick();
}

function releaseFrame() {
  current?.clearCountdown?.();
  clearTimeout(current?.timeout);
  current?.channel?.close();
  current?.frame?.remove();
  current = null;
}

function mayLeave() {
  const page = current;
  if (!page?.channel || page.done) return Promise.resolve(true);
  if (page.pending) return page.pending;
  page.pending = new Promise(resolve => {
    const id = ++page.request;
    const timeout = setTimeout(() => page.reply(id, false), 3000);
    page.reply = (replyID, ok) => {
      if (id !== replyID) return;
      clearTimeout(timeout);
      page.pending = null;
      if (!ok) viewerStatus.textContent = t('Save or discard your draft before leaving.', 'Сохрани или отмени черновик перед переходом.');
      resolve(ok && page === current);
    };
    page.channel.postMessage({type:'leave', id});
  });
  return page.pending;
}

async function leaveReview() {
  if (moving || !await mayLeave()) return;
  releaseFrame();
  viewer.close();
  passed.clear();
  $('directReview').removeAttribute('href');
  openStatus.textContent = '';
  render();
  refreshQueue();
}
$('leaveReview').onclick = leaveReview;
viewer.addEventListener('cancel', event => { event.preventDefault(); leaveReview(); });
viewer.addEventListener('keydown', event => {
  if (event.key === 'Enter' && event.repeat) event.preventDefault();
});
if (russian) $('ranges').setAttribute('aria-label', 'Диапазон ревью');

function refreshQueue() {
  if (loading) refreshAfterPoll = true;
  else reload();
}

function controls() {
  const nav = $('ranges');
  const previous = nav.contains(document.activeElement) && document.activeElement.getAttribute('aria-label');
  nav.replaceChildren();
  if (!current || current.done || !sequence) return;
  const route = sequence.linked(projectReviews(), current.card);
  if (route?.live && rejectedStacks.has(cardKey(route.live))) route.live = {...route.live, has_stack:false};
  if (route) sequence.controls(nav, route, current.scope, showReview, t);
  if (previous) [...nav.children].find(node => node.getAttribute('aria-label') === previous)?.focus();
}

async function showReview(card, scope) {
  if (moving || opening || !frameKey) return;
  moving = true;
  try {
    if (!await mayLeave()) return;
    const previous = current;
    const wasDone = previous?.done;
    const url = safeLocal(card.url) || await requestReview(card, scope);
    if (!url) {
      if (previous) { viewerStatus.textContent = openStatus.textContent; controls(); }
      return;
    }
    // A provider can take seconds. Check again before removing an editor.
    if (previous && (previous !== current || !await mayLeave() || previous.done !== wasDone)) return;
    openStatus.textContent = '';
    releaseFrame();
    const frame = element('iframe');
    const address = new URL(url);
    address.searchParams.set('frame', frameKey);
    frame.referrerPolicy = 'no-referrer';
    frame.title = card.title;
    frame.src = address.href;
    const page = current = {card, scope, frame, origin:address.origin, request:0};
    $('viewerTitle').textContent = card.title;
    $('directReview').hidden = false;
    $('directReview').href = url;
    $('viewerBody').hidden = false;
    $('continuation').hidden = true;
    viewerStatus.textContent = t('Opening review…', 'Открываю ревью…');
    controls();
    if (!viewer.open) viewer.showModal();
    $('viewerBody').replaceChildren(frame);
    page.timeout = setTimeout(() => {
      if (page === current && !page.channel) {
        viewerStatus.textContent = t('Review unavailable here? Use Open separately.', 'Если ревью не открылось, нажми «Отдельно».');
      }
    }, 8000);
  } finally {
    moving = false;
  }
}

window.addEventListener('message', event => {
  const page = current;
  if (!page || page.done || page.frame.contentWindow !== event.source || page.origin !== event.origin ||
      event.data !== 'crit-team-viewer' || event.ports.length !== 1) return;
  clearTimeout(page.timeout);
  page.channel?.close();
  const channel = page.channel = event.ports[0];
  viewerStatus.textContent = '';
  channel.onmessage = ({data}) => {
    if (current !== page || channel !== page.channel || page.done) return;
    if (data?.type === 'leave') page.reply?.(data.id, data.ok === true);
    if (data?.type !== 'finished' && data?.type !== 'asked') return;
    setReceiptTitle(data.type === 'asked');
    page.done = true;
    $('directReview').hidden = true;
    page.finishedAt = pollNumber;
    passed.add(identity(page.card));
    $('viewerBody').hidden = true;
    $('continuation').hidden = false;
    if (data.type === 'asked') startReturnTimer();
    $('nextChoices').replaceChildren();
    $('nextReview').hidden = true;
    $('nextTitle').textContent = t('Checking the queue…', 'Проверяю очередь…');
    viewerStatus.textContent = '';
    controls();
    refreshQueue();
  };
});

function nextOptions() {
  const available = c => c && c.state !== 'finished' && !passed.has(identity(c)) &&
    (c.state === 'assigned' || safeLocal(c.url));
  const candidates = projectReviews();
  const route = sequence?.linked(candidates, current.card);
  if (route) {
    const child = route.path[route.index + 1];
    if (available(child)) return [child];
    if (!child) {
      const choices = route.choices.filter(available);
      if (choices.length) return choices;
    }
  }
  return candidates.filter(available).sort((a, b) => levelFor(a) - levelFor(b)).slice(0, 1);
}

function preparing(card) {
  return card.preparation === 'preparing' || card.agent_guide === 'preparing';
}

function continueWith(next) {
  const fresh = nextOptions().find(card => cardKey(card) === cardKey(next));
  if (!fresh || preparing(fresh)) return refreshQueue();
  const url = safeLocal(fresh.url); if (url) location.replace(url);
}

function updateViewer(ok, poll, partial = false) {
  if (!current) return;
  if (!current.done) {
    if (!moving) controls();
    return;
  }
  if (poll <= current.finishedAt) return;
  const options = ok ? nextOptions() : [];
  const choices = $('nextChoices');
  const focused = choices.contains(document.activeElement) && document.activeElement.dataset.key;
  choices.replaceChildren();
  if (options.length > 1) {
    $('nextReview').hidden = true;
    $('nextTitle').textContent = t('Choose the next review', 'Выбери следующее ревью');
    for (const card of options) {
      const action = ui.button((preparing(card) ? t('Preparing · ', 'Готовится · ') : '') + card.title);
      action.dataset.key = cardKey(card);
      action.disabled = preparing(card);
      action.onclick = () => continueWith(card);
      choices.append(action);
      if (focused === action.dataset.key) action.focus();
    }
    return;
  }
  const [next] = options;
  const waiting = next && preparing(next);
  const label = $('nextTitle');
  const button = $('nextReview');
  const show = !!next && !waiting;
  const first = button.hidden;
  button.hidden = !show;
  if (!next) {
    label.textContent = partial ? t('Some sources are unavailable.', 'Часть источников недоступна.') :
      ok && selectedProject ? t('No more reviews for this project.', 'В этом проекте больше нет ревью.') :
      ok ? t('Queue complete.', 'В очереди больше нет ревью.') :
      t('Refresh the queue in Inbox.', 'Обнови очередь в Inbox.');
    $('leaveReview').focus();
    return;
  }
  label.textContent = (waiting ? t('Preparing · ', 'Готовится · ') :
    next.preparation === 'failed' ? t('Open manually · ', 'Открой вручную · ') : '') + next.title;
  if (waiting) return;
  button.onclick = () => continueWith(next);
  if (first) button.focus();
}

// Runs in the static Inbox before its first poll. Let updateViewer choose and
// focus the next eligible card, including a pinned or project-scoped review.
verdicts.commented = t('Commented', 'Прокомментировано');
if (window.demoResult) {
  const card = window.demoResult;
  current = {card, done:true, finishedAt:pollNumber};
  $('viewerTitle').textContent = card.title;
  $('directReview').hidden = $('viewerBody').hidden = $('nextReview').hidden = true;
  const result = $('continuation');
  result.hidden = false;
  const detail = card.sent ? window.demoReceipt(card.sent) :
    t('Saved in this tab. No agent was contacted.', 'Сохранено в этой вкладке. Агенту ничего не отправлено.');
  $('nextTitle').before(element('p', detail, 'demo-receipt'));
  if (card.asked) {
    passed.add(identity(card));
    result.querySelector('h2').textContent = t('Question saved', 'Вопрос сохранён');
  }
  viewer.showModal();
  startReturnTimer();
}

reload();
