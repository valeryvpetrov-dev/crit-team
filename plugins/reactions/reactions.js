const {element, button} = window.crit.teamUI;
const local = (en, ru) => navigator.language.startsWith('ru') ? ru : en;
const requests = [
  ['❓', local('Explain why this code is needed', 'Объясни, зачем нужен этот код')],
  ['👎', local('Reconsider this solution and suggest a fix', 'Пересмотри решение и предложи исправление')],
  ['🔍', local('Check project conventions and find similar code', 'Сверь с практиками проекта и найди похожие реализации')],
  ['🔄', local('Suggest alternatives', 'Предложи альтернативы')],
  ['🧹', local('Simplify this code and remove unnecessary parts', 'Упрости код и убери лишнее')],
  ['🧪', local('Add tests for this scenario', 'Покрой этот сценарий тестами')],
  ['🚫', local('Remove this change from the task', 'Убери это изменение из задачи')],
];
const smile = '<svg aria-hidden="true" width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M13 3a9.5 9.5 0 1 0 8 8M8 14a4.5 4.5 0 0 0 7.5 0M8.5 9.5v.5m6-.5v.5M19 1v6m-3-3h6"/></svg>';
let host, active, floating;

export function init(api) {
  host = api;
  window.addEventListener('scroll', hideHover, true);
  window.addEventListener('resize', hideHover);
  document.addEventListener('pointermove', event => {
    if (!floating || floating.contains(event.target)) return;
    const rect = floating.getBoundingClientRect();
    if (event.buttons || event.clientY < rect.top - 4 || event.clientY > rect.bottom + 4 ||
        event.clientX < rect.left - 100) hideHover();
  });
}

function picker(label, choices, choose) {
  const trigger = button(null, 'crit-team-picker');
  trigger.innerHTML = smile;
  trigger.title = label;
  trigger.setAttribute('aria-label', label);
  trigger.setAttribute('aria-haspopup', 'menu');
  trigger.setAttribute('aria-expanded', 'false');
  trigger.onclick = event => {
    event.stopPropagation();
    event.preventDefault();
    const same = active?.trigger === trigger;
    active?.close();
    if (same || !host.canAct()) return;
    const menu = element('div', null, 'crit-team-menu');
    menu.setAttribute('role', 'menu');
    menu.setAttribute('aria-label', label);
    const events = new AbortController();
    const opts = {capture: true, signal: events.signal};
    const observer = new MutationObserver(() => { if (!trigger.isConnected) close(); });
    function close(restore = false) {
      if (events.signal.aborted) return;
      events.abort();
      observer.disconnect();
      menu.remove();
      active = null;
      trigger.setAttribute('aria-expanded', 'false');
      if (restore) trigger.focus({preventScroll:true});
      hideHover();
    }
    const items = choices().map(([symbol, meaning]) => {
      const item = button(null, 'crit-team-menu-item');
      item.setAttribute('role', 'menuitem');
      item.tabIndex = -1;
      const remove = trigger.dataset.selected === symbol;
      item.append(element('span', symbol), element('span', remove ? local('Remove reaction', 'Снять реакцию') : meaning));
      item.onclick = e => {
        e.stopPropagation();
        if (!trigger.isConnected || events.signal.aborted) return;
        close(true);
        choose(remove ? '' : symbol, meaning);
      };
      menu.append(item);
      return item;
    });
    if (!items.length) return;
    document.body.append(menu);
    const rect = trigger.getBoundingClientRect();
    const above = rect.top - 12, below = innerHeight - rect.bottom - 12;
    const up = below < menu.offsetHeight && above > below;
    menu.style.maxHeight = Math.max(0, up ? above : below) + 'px';
    menu.style.left = Math.max(6, Math.min(rect.left, innerWidth - menu.offsetWidth - 6)) + 'px';
    menu.style.top = (up ? rect.top - menu.offsetHeight - 6 : rect.bottom + 6) + 'px';
    active = {trigger, close};
    trigger.setAttribute('aria-expanded', 'true');
    const outside = e => { if (!menu.contains(e.target) && !trigger.contains(e.target)) close(); };
    window.addEventListener('pointerdown', outside, opts);
    window.addEventListener('focusin', outside, opts);
    window.addEventListener('scroll', e => { if (!menu.contains(e.target)) close(); }, opts);
    window.addEventListener('resize', () => close(), opts);
    window.addEventListener('keydown', e => {
      e.stopPropagation();
      if (e.key === 'Tab') return close(true);
      if (e.key === 'Escape') { e.preventDefault(); return close(true); }
      const i = items.indexOf(document.activeElement);
      const next = {ArrowDown:i+1, ArrowUp:i-1, Home:0, End:items.length-1}[e.key];
      if (typeof next !== 'number') return;
      e.preventDefault();
      items[(next + items.length) % items.length].focus();
    }, opts);
    observer.observe(document.body, {subtree:true, childList:true});
    items[0].focus({preventScroll:true});
  };
  return trigger;
}

export function reaction(vocabulary, actions, comment, path, reply) {
  if (!host) {
    // Older hosts can still use the standard message reaction endpoint.
    host = {custom:true, canAct:() => true, save:(_, write) => write().catch(error =>
      window.dispatchEvent(new CustomEvent('crit-team-error', {detail:error.message})))};
  }
  const target = reply || comment;
  const labels = host.custom || vocabulary['✍️'] !== 'Rewrite in my style' ? Object.entries(vocabulary) :
    [['✍️', local('Rewrite in my style', 'Перепиши в моём стиле')]];
  if (!labels.length && !target.reaction) return;
  const key = JSON.stringify([path || '', comment.id, reply?.id]);
  const label = reply ? local('Reaction to reply', 'Реакция на ответ') : local('Reaction to comment', 'Реакция на комментарий');
  const choices = () => target.reaction && !labels.some(([symbol]) => symbol === target.reaction)
    ? [[target.reaction, ''], ...labels] : labels;
  const trigger = picker(label, choices, symbol => host.save(key, async () => {
    const response = await fetch('/api/team/reaction', {
      method:'PUT', headers:{'Content-Type':'application/json'},
      body: JSON.stringify({path: path || '', id: comment.id, reply_id: reply?.id, reaction: symbol}),
    });
    if (!response.ok) throw new Error(local('Could not save reaction.', 'Не удалось сохранить реакцию.'));
    const saved = (await response.json()).reaction;
    target.reaction = saved;
    // The same thread may be visible in the diff and the comments panel.
    for (const other of document.querySelectorAll('button.crit-team-reaction')) {
      if (other.dataset.key === key) other.updateReaction(saved);
    }
    return true;
  }));
  trigger.classList.add('crit-team-reaction');
  trigger.dataset.key = key;
  trigger.updateReaction = value => {
    target.reaction = value || '';
    trigger.dataset.selected = target.reaction;
    if (value) trigger.textContent = value;
    else trigger.innerHTML = smile;
    trigger.setAttribute('aria-label', value ? label + ' · ' + value : label);
    if (!labels.length && !value) trigger.remove();
  };
  trigger.updateReaction(target.reaction);
  actions.prepend(trigger);
}

export function request(parent, target, textarea) {
  const label = target.scope === 'file' ? local('Request on file', 'Просьба по файлу') :
    local('Request on selected lines', 'Просьба по строкам');
  const trigger = picker(label, () => requests, (symbol, meaning) => {
    const details = textarea?.value.trim();
    if (details && window.crit.shared.hasPendingImage(details)) {
      window.dispatchEvent(new CustomEvent('crit-team-error', {detail:local('Wait for the upload.', 'Дождись загрузки файла.')}));
      return;
    }
    host.submit(symbol + ' ' + meaning + (details ? '\n\n' + details : ''), target, textarea);
  });
  trigger.classList.add('crit-team-request');
  parent.append(trigger);
  return trigger;
}

function hideHover() {
  if (floating && active?.trigger !== floating) {
    floating.remove();
    floating = null;
  }
}

export function hover(props, filePath) {
  if (active) return;
  hideHover();
  const e = props.event;
  if (!host.canAct() || !filePath || !props.lineNumber || e.buttons || e.pointerType !== 'mouse') return;
  const gutter = props.numberElement || e.composedPath().find(node => node.hasAttribute?.('data-column-number'));
  if (!gutter) return;
  const box = gutter.getBoundingClientRect();
  floating = request(document.body, {filePath, startLine:props.lineNumber, endLine:props.lineNumber,
    side:props.annotationSide === 'deletions' ? 'old' : undefined, fileHash:host.hash(filePath)});
  floating.classList.add('crit-team-hover');
  floating.style.left = Math.max(0, Math.min(box.right + 18, innerWidth - floating.offsetWidth - 4)) + 'px';
  floating.style.top = Math.max(0, Math.min(box.top, innerHeight - floating.offsetHeight)) + 'px';
}

export function discussion(parent, send) {
  const title = local('Ask the agent about this message', 'Попросить агента об этом сообщении');
  const choices = [['✍️', local('Draft a reply in my style', 'Подготовь ответ в моём стиле')], ...requests];
  parent.append(picker(title, () => choices, (symbol, meaning) => send(symbol + ' ' + meaning)));
}
