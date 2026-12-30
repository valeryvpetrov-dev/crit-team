'use strict';

window.crit = window.crit || {};
window.crit.team = (() => {
  let reaction = () => {};
  let discussions = [];
  let delivery, source;
  const bySourcePath = new Map();

  const ui = window.crit.teamUI;
  const uiText = window.crit.i18n?.t || (en => en);
  const {element} = ui;

  let api, plugin, draftHost;
  const pending = new Map();

  function save(key, write) {
    if (!api.canAct() || pending.has(key)) return;
    const result = Promise.resolve().then(write).then(saved => {
      if (saved) api.changed();
      return !!saved;
    }).catch(error => {
      window.dispatchEvent(new CustomEvent('crit-team-error', {detail:error.message}));
      return false;
    }).finally(() => pending.delete(key));
    pending.set(key, result);
    return result;
  }

  const editors = new Map();

  function recoverDraft(body, remove) {
    // The target went away. Keep the text available without posting it elsewhere.
    document.getElementById('teamRecovery')?.remove();
    const recovery = element('section', null, 'comment-form crit-team-recovery');
    recovery.id = 'teamRecovery';
    recovery.setAttribute('aria-label', uiText('Unsent comment', 'Неотправленный комментарий'));
    const text = element('textarea');
    text.value = body;
    text.readOnly = true;
    const actions = element('div', null, 'comment-form-actions');
    const keep = ui.button(uiText('Keep draft', 'Оставить черновик'));
    keep.onclick = () => recovery.remove();
    const discard = ui.button(uiText('Discard draft', 'Удалить черновик'), 'btn btn-sm btn-danger');
    discard.onclick = () => { remove(); recovery.remove(); };
    actions.append(keep, discard);
    recovery.append(element('div', 'Original context changed. Copy your text before discarding it.', 'comment-form-header'), text, actions);
    document.querySelector('.main-layout').before(recovery);
    recovery.scrollIntoView({block:'start'});
    text.select();
  }

  function focusDraft(field) {
    field.closest('.comment-card.collapsed')?.querySelector('.comment-collapse-btn')?.click();
    field.focus();
    window.dispatchEvent(new CustomEvent('crit-team-error', {detail:uiText('Save or discard your draft first.', 'Сначала сохрани или отмени черновик.')}));
  }

  async function drain(publishing = false) {
    if (!publishing && delivery && !delivery.canLeave()) return false;
    while (pending.size) {
      if (!(await Promise.all(pending.values())).every(Boolean)) return false;
    }
    for (const editor of editors.values()) {
      if (!editor.form.getBody().trim()) continue;
      if (!editor.form.el.getClientRects().length) await api.show(editor.pid);
      if (editor.form.el.isConnected) focusDraft(editor.form.getTextarea());
      else recoverDraft(editor.form.getBody(), editor.discard);
      return false;
    }
    for (const edit of draftHost?.replyEdits?.values() || []) {
      if (edit.page && !edit.field.getClientRects().length) await draftHost.show(edit.page);
      if (edit.field.readOnly) {
        window.dispatchEvent(new CustomEvent('crit-team-error', {detail:uiText('Wait for the current save to finish.', 'Дождись сохранения.')}));
      } else if (edit.field.isConnected) focusDraft(edit.field);
      else recoverDraft(edit.field.value, edit.discard);
      return false;
    }
    for (const [id, draft] of draftHost?.replies || []) {
      if (!draft.text.trim() || (!draft.page && window.CritReviewEditor)) continue;
      const target = draft.page ? '.crit-team-notes [data-team-thread' : '.comment-card[data-comment-id';
      const selector = target + '="' + CSS.escape(id) + '"] .reply-textarea';
      if (draft.page && !document.querySelector(selector)?.getClientRects().length) await draftHost.show(draft.page);
      const field = document.querySelector(selector);
      if (field?.getClientRects().length || field?.closest('.comment-card.collapsed')) focusDraft(field);
      else recoverDraft(draft.text, () => {
        if (field) field.value = '';
        draftHost.replies.delete(id);
      });
      return false;
    }
    if (publishing && !window.CritReviewEditor && api?.editing?.()) {
      window.dispatchEvent(new CustomEvent('crit-team-error', {detail:uiText('Save or close the open comment first.', 'Сначала сохрани или закрой комментарий.')}));
      return false;
    }
    return draftHost?.editorReady?.(focusDraft, recoverDraft) ?? true;
  }

  function submit(body, target, textarea) {
    const {filePath, startLine, endLine, side} = target;
    const key = JSON.stringify(['request', filePath, startLine, endLine, side]);
    return save(key, async () => {
      const form = textarea?.closest('.comment-form');
      if (form) form.inert = true;
      try {
        return await api.submit(body, textarea ? {...target, agentOnly:true} : {
          formKey:'quick:' + key, quick:true, agentOnly:true, afterBlockIndex:null, ...target,
        });
      } finally {
        if (form) form.inert = false;
      }
    });
  }

  let inboxReturn = '';
  let viewer;

  function connectViewer(inbox) {
    const origin = new URL(inbox).origin;
    const channel = new MessageChannel();
    viewer = channel.port1;
    viewer.onmessage = async ({data}) => {
      if (data?.type !== 'leave') return;
      const clean = !api.busy() && await drain() && !api.busy();
      const draft = [...document.querySelectorAll('textarea')].find(field =>
        field.getClientRects().length && !field.readOnly && field.value.trim());
      if (draft) focusDraft(draft);
      viewer.postMessage({type:'leave', id:data.id, ok:clean && !draft && !api.editing()});
    };
    window.parent.postMessage('crit-team-viewer', origin, [channel.port2]);
  }
  let workflow = false;

  async function callExtension(operation, data) {
    const activity = operation === 'activity';
    if (!activity && (!api.canAct() || !await drain(true) || !api.canAct())) throw new Error('Review pending');
    const endpoint = activity ? 'activity' : 'delivery/' + operation;
    const response = await fetch('/api/team/' + endpoint, {
      method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(data), keepalive:activity,
    });
    if (!response.ok) {
      const code = (await response.text()).trim();
      throw Object.assign(new Error(code), {code});
    }
    return response.json();
  }

  async function loadExtensions(config) {
    window.critExtension = callExtension;
    for (const name of config.packages || []) {
      try {
        await import('/api/team/extensions/' + encodeURIComponent(name));
        if (name === 'review-delivery') {
          const container = document.createElement('span');
          container.id = 'teamPublish';
          document.getElementById('finishBtn').after(container);
          delivery = window.CritReviewDelivery.mount({container, call:callExtension, panel:api.panel,
            provider:config.provider, own:config.own, beforeOpen:async () =>
              api.canAct() && await drain(true) && api.canAct()});
        }
      } catch {
        console.warn('Could not load a review extension. Check plugin status.');
      }
    }
  }

  // Keep the original controls and shortcut handlers. Only their placement
  // changes when the provider supplies a separate publication action.
  function setupActions(guide) {
    const finish = document.getElementById('finishBtn');
    const chat = document.getElementById('teamChatButton');
    const extra = [];
    if (!guide.hidden) extra.push(guide);
    if (workflow) extra.push(chat);
    if (delivery) extra.push(finish);
    if (!extra.length) return;

    const actions = element('div', null, 'crit-team-actions');
    const primary = delivery ? document.getElementById('teamPublish') : finish;
    primary.before(actions);
    const more = ui.button('⋯', 'theme-toggle');
    more.id = 'teamMore';
    more.title = uiText('More actions', 'Другие действия');
    more.setAttribute('aria-label', more.title);
    const list = element('div', null, 'stack-popover');
    list.id = 'teamActionsMenu';
    list.setAttribute('role', 'group');
    list.setAttribute('aria-label', uiText('Local actions', 'Локальные действия'));
    more.setAttribute('aria-controls', list.id);
    actions.append(primary, more, list);
    for (const control of extra) {
      control.className = 'stack-popover-item';
      list.append(control);
    }
    function toggle(open, focus = false) {
      list.hidden = !open;
      more.setAttribute('aria-expanded', String(open));
      if (focus) more.focus();
    }
    toggle(false);
    more.onclick = () => toggle(list.hidden);
    list.addEventListener('click', event => {
      if (event.target.closest('button')) toggle(false, true);
    }, true);
    actions.addEventListener('keydown', event => {
      if (event.target !== more && !list.contains(event.target)) return;
      if (event.key === 'Escape' && !list.hidden) {
        event.stopPropagation();
        event.preventDefault();
        toggle(false, true);
        return;
      }
      if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
      event.stopPropagation();
      event.preventDefault();
      toggle(true);
      const enabled = extra.filter(item => !item.disabled && !item.hidden);
      if (!enabled.length) return;
      const i = enabled.indexOf(event.target);
      const first = event.key === 'Home' || (i < 0 && event.key === 'ArrowDown');
      const last = event.key === 'End' || (i < 0 && event.key === 'ArrowUp');
      const next = i + (event.key === 'ArrowUp' ? -1 : 1);
      enabled[first ? 0 : last ? enabled.length - 1 : (next + enabled.length) % enabled.length].focus();
    });
    function dismiss(event) {
      if (!list.hidden && !more.contains(event.target) && !list.contains(event.target)) toggle(false);
    }
    document.addEventListener('pointerdown', dismiss, true);
    document.addEventListener('focusin', dismiss);
  }

  function closeQuestions(round) {
    if (!source || round !== api.round()) return;
    source.ask_closed_round = round;
    document.querySelectorAll('[data-team-ask]').forEach(button => button.remove());
  }

  // Another tab can finish this round. Do not navigate this tab or clear its drafts.
  async function syncQuestions() {
    if (!source?.ask_agent && !source?.ask_closed_round) return;
    try {
      const response = await fetch('/api/team/config');
      if (response.ok) {
        const {ask_closed_round:round} = await response.json();
        if (round) closeQuestions(round);
      }
    } catch { /* The daemon also checks the receipt on every request. */ }
  }

  function finished() {
    if (source?.ask_agent || source?.ask_closed_round) closeQuestions(api.round());
    window.dispatchEvent(new Event('crit-team-finished'));
    if (viewer) viewer.postMessage({type:'finished'});
    else if (inboxReturn) location.replace(inboxReturn);
  }

  async function init(callbacks) {
    draftHost = api = callbacks;
    try {
      const ticket = window.parent !== window && new URLSearchParams(location.search).get('frame');
      const response = await fetch('/api/team/config' + (ticket ? '?frame=' + encodeURIComponent(ticket) : ''));
      if (!response.ok) return;
      const config = await response.json();
      workflow = Boolean(config.workflow);
      if (config.minimal) { api = null; return; }
      source = config;
      await loadExtensions(config);
      try {
        const threads = await fetch('/api/team/discussions');
        if (threads.ok) discussions = (await threads.json()) || [];
      } catch {
        // Loss of the linked discussion does not block the review.
      }
      discussions.forEach((thread, index) => {
        if (!thread.messages?.length || thread.notice) return;
        thread.id = 'team-source-' + index;
        if (!bySourcePath.has(thread.path)) bySourcePath.set(thread.path, []);
        bySourcePath.get(thread.path).push(thread);
      });
      for (const warning of discussions.filter(thread => thread.notice)) {
        const alert = element('p', warning.notice, 'crit-team-notice');
        alert.setAttribute('role', 'status');
        const header = document.querySelector('.header');
        header.classList.add('has-team-notice');
        header.appendChild(alert);
      }
      if (config.reactions) {
        try {
          plugin = await import('/api/team/reactions.js');
          plugin.init?.({save, submit, canAct:api.canAct, hash:api.hash, custom:config.custom_reactions});
          reaction = plugin.reaction.bind(null, config.reactions);
        } catch {
          console.warn('Could not load reactions. Run crit-team doctor.');
        }
      }
      const inbox = document.getElementById('teamInboxLink');
      if (config.inbox && window.parent !== window && new URLSearchParams(location.search).has('frame')) {
        connectViewer(config.inbox);
      } else if (config.inbox) {
        inbox.href = config.inbox;
        inbox.addEventListener('click', event => {
          if (delivery && !delivery.canLeave()) event.preventDefault();
        });
        if (new URLSearchParams(location.search).get('from-inbox') === '1' ||
            (document.referrer && new URL(document.referrer).origin === new URL(config.inbox).origin)) {
          inboxReturn = config.inbox;
        }
        inbox.hidden = false;
      }
      const guide = document.getElementById('teamGuideButton');
      guide.hidden = config.can_guide === false;
      setupActions(guide);
      guide.addEventListener('click', async () => {
        guide.disabled = true;
        try {
          if (!await drain()) return;
          const resp = await fetch('/api/team/guide', {method: 'POST'});
          if (resp.status === 204) throw new Error(uiText('No changed hunks to guide.', 'Нет изменений для разбора.'));
          if (!resp.ok) throw new Error((await resp.text()).trim());
          if (!await drain()) return;
          if (location.hash === '#story') location.reload();
          else location.hash = 'story';
        } catch (error) {
          window.dispatchEvent(new CustomEvent('crit-team-error', {detail: error.message}));
        } finally {
          guide.disabled = false;
        }
      });
    } catch {
      // The review UI still works without the team configuration.
    }
  }

  // Drafts stay outside the comment collection until the reviewer accepts.
  const skipped = new Set();
  const accepted = new Set();
  let indexedStory, byId = new Map(), byPath = new Map();
  function indexDrafts() {
    const story = api?.fullDiff() ? api.story() : null;
    if (story === indexedStory) return;
    indexedStory = story;
    byId.clear();
    byPath.clear();
    for (const [index, item] of (story?.prologue?.review_drafts || []).entries()) {
      const draft = {...item, id:'team-proposal-' + index, end_line:item.line,
        key:JSON.stringify([story.base_sha, story.head_sha, story.scope_fingerprint, item.file_hash, item.path, item.side, item.line, item.body])};
      byId.set(draft.id, draft);
      if (!byPath.has(draft.path)) byPath.set(draft.path, []);
      byPath.get(draft.path).push(draft);
    }
  }

  function outstanding(d) {
    if (!indexedStory.head_sha && d.side === 'new' &&
        (!d.file_hash || d.file_hash !== api.hash(d.path))) return false;
    return !accepted.has(d.key) && !api.file(d.path)?.comments?.some(c =>
      c.end_line === d.line && (c.side === 'old') === (d.side === 'old') && c.body === d.body);
  }

  function proposals(path, keys) {
    if (!api) return [];
    indexDrafts();
    return (byPath.get(path) || []).filter(d => !skipped.has(d.key) && outstanding(d) &&
      keys.has(d.line + ':' + (d.side === 'old' ? 'old' : '')));
  }

  function draftCard(path, id) {
    indexDrafts();
    const d = byId.get(id);
    if (!d || d.path !== path || skipped.has(d.key) || !outstanding(d)) return null;
    const {wrapper, card, actions} = api.sourceCard({
      id, body:d.body, start_line:d.line, end_line:d.line,
    }, {
      wrapperClass:'pierre-annotation crit-team-proposal ' +
        (d.side === 'old' ? 'diff-comment-left' : 'diff-comment-right'),
      showLineRef:true,
    });
    wrapper.dataset.proposal = id;
    actions.className = 'crit-team-draft-actions';
    card.querySelector('.comment-header-left').append(element('strong', 'Agent draft'));
    const skip = ui.button(uiText('Skip', 'Пропустить'));
    const accept = ui.button(uiText('Add to review', 'Добавить в ревью'), 'btn btn-sm btn-primary');
    const hash = d.file_hash || api.hash(path);
    skip.onclick = () => {
      if (!api.canAct() || pending.has(d.key)) return;
      skipped.add(d.key);
      api.refresh(path);
    };
    accept.onclick = () => save(d.key, async () => {
      indexDrafts();
      if (byId.get(id) !== d || !outstanding(d)) return false;
      card.inert = true;
      try {
        const saved = await api.submit(d.body, {filePath:path, fileHash:hash, quick:true,
          formKey:'quick:' + id, startLine:d.line, endLine:d.line, side:d.side === 'old' ? 'old' : undefined});
        if (saved) accepted.add(d.key);
        return saved;
      } finally {
        card.inert = false;
      }
    });
    actions.append(skip, accept);
    return wrapper;
  }

  function draftIndex(parent) {
    indexDrafts();
    const items = [...byId.values()].filter(outstanding);
    if (!items.length) return;
    const area = element('section', null, 'crit-team-proposals');
    area.append(ui.divider('Agent drafts', items.length));
    const hidden = items.filter(d => skipped.has(d.key));
    for (const d of items) {
      if (skipped.has(d.key)) continue;
      const link = ui.button(d.path + ':' + d.line + ' · ' + d.side);
      link.title = d.body;
      link.onclick = () => api.jump(d);
      area.append(link);
    }
    if (hidden.length) {
      const restore = ui.button(uiText('Restore skipped · ', 'Вернуть пропущенные · ') + hidden.length);
      restore.onclick = () => {
        hidden.forEach(d => skipped.delete(d.key));
        area.remove();
        draftIndex(parent);
      };
      area.append(restore);
    }
    parent.append(area);
  }

  function renderVisuals(parent, behavior, comparison, screenshots, onComment) {
    const compares = !!comparison;
    const rows = compares ? [comparison] : Array.isArray(behavior) ? behavior : [];
    const panel = element('div', null, compares ? 'crit-visual crit-visual--compare' : 'crit-visual');
    const text = value => typeof value === 'string' && value.trim();
    const isImage = value => typeof value === 'string' &&
      /^data:image\/(?:png|jpeg);base64,[A-Za-z0-9+/]+=*$/.test(value);
    const pair = compares && isImage(screenshots?.before) && isImage(screenshots?.after);
    for (const item of rows) {
      const left = compares ? item?.before : item?.condition;
      const right = compares ? item?.after : item?.result;
      if (!text(left) || !text(right)) continue;
      const row = element('div', null, 'crit-visual__row');
      for (const [i, value] of [left, right].entries()) {
        if (i) {
          const arrow = element('span', '→', 'crit-visual__arrow');
          arrow.setAttribute('aria-hidden', 'true');
          row.appendChild(arrow);
        }
        const side = element('div', null, 'crit-visual__side');
        const label = i ? 'After' : 'Before';
        if (compares) side.appendChild(element('strong', uiText(label, i ? 'Стало' : 'Было'), 'crit-visual__label'));
        side.appendChild(element('span', value, 'crit-visual__text'));
        if (pair) {
          const frame = ui.button('', 'crit-visual__frame');
          frame.setAttribute('aria-label', uiText('Enlarge ' + label.toLowerCase() + ' screenshot', 'Увеличить скриншот ' + (i ? '«Стало»' : '«Было»')));
          frame.setAttribute('aria-expanded', 'false');
          frame.addEventListener('click', () => {
            const expanded = frame.getAttribute('aria-expanded') === 'true';
            row.parentElement.querySelector('.crit-visual__zoom button')?.click();
            if (expanded) return;
            const zoom = element('div', null, 'crit-visual__zoom');
            const close = ui.button(uiText('Close image', 'Закрыть изображение'));
            close.onclick = () => {
              zoom.remove();
              frame.setAttribute('aria-expanded', 'false');
              frame.focus();
            };
            zoom.onkeydown = event => {
              if (event.key !== 'Escape') return;
              event.stopPropagation();
              close.click();
            };
            zoom.append(close, image.cloneNode());
            row.after(zoom);
            frame.setAttribute('aria-expanded', 'true');
            close.focus();
            zoom.scrollIntoView({block:'nearest'});
          });
          const image = element('img', null, 'crit-visual__image');
          image.alt = label + ': ' + value;
          image.src = i ? screenshots.after : screenshots.before;
          frame.appendChild(image);
          const box = screenshots.focus;
          if (Array.isArray(box) && box.length === 4 && box.every(n => Number.isFinite(n) && n >= 0)
              && box[2] && box[3] && box[0] + box[2] <= 100 && box[1] + box[3] <= 100) {
            const focus = element('span', null, 'crit-visual__focus');
            ['left', 'top', 'width', 'height'].forEach((key, j) => { focus.style[key] = box[j] + '%'; });
            frame.appendChild(focus);
          }
          side.appendChild(frame);
          if (onComment) {
            const comment = ui.button(uiText('Comment on ' + label.toLowerCase() + ' screenshot', 'Обсудить скриншот ' + (i ? '«Стало»' : '«Было»')), 'btn btn-sm crit-visual__comment');
            side.appendChild(comment);
            onComment(label, side, comment);
          }
        }
        row.appendChild(side);
      }
      panel.appendChild(row);
    }
    if (panel.childElementCount) parent.appendChild(panel);
  }

  // Server IDs may be reused after a guide is regenerated. Compare the
  // content once per new Story object, including screenshot and hunk changes.
  let editorStory, editorContent, revision = 0;
  function bindEditor(pid, key, label, prefix, side, trigger, reference = pid) {
    if (!api) return;
    const story = api.story();
    if (story !== editorStory) {
      const content = JSON.stringify(story);
      if (content !== editorContent) revision++;
      editorStory = story;
      editorContent = content;
    }
    key = revision + ':' + key;
    const mount = editor => {
      editor.trigger = trigger;
      trigger.hidden = true;
      side.append(editor.form.el);
    };
    if (editors.has(key)) mount(editors.get(key));
    trigger.onclick = () => {
      if (!api.canAct() || editors.has(key)) return;
      const editor = createEditor(pid, key, label, prefix, reference);
      editors.set(key, editor);
      mount(editor);
      editor.form.focus();
    };
  }

  function screenshotRef(pid) {
    const pair = api?.story()?.chapters?.find(chapter => chapter.id === pid)?.screenshots;
    return pair?.revision ? pid + '@' + pair.revision : '';
  }

  function screenshotComment(pid, title, label, side, trigger) {
    const reference = screenshotRef(pid);
    if (!reference) {
      trigger.hidden = true;
      return;
    }
    bindEditor(pid, JSON.stringify([pid, label]), uiText('Screenshot comment', 'Комментарий к скриншоту'),
      label + ' screenshot · ' + title, side, trigger, reference);
  }

  function feedback(parent, pid, title, thread) {
    if (!api) return;
    const overview = pid === 'overview';
    const area = element('section', null, 'crit-team-feedback');
    area.dataset.storyRef = pid;
    area.dataset.screenshotRef = screenshotRef(pid);
    area.dataset.original = thread || '';
    const button = ui.button(overview ? uiText('Comment on overview', 'Обсудить обзор') : uiText('Comment on chapter', 'Обсудить главу'));
    area.append(button, element('div', null, 'crit-team-notes'));
    parent.append(area);
    bindEditor(pid, JSON.stringify([pid]), overview ? uiText('Overview comment', 'Комментарий к обзору') : uiText('Chapter comment', 'Комментарий к главе'),
      (overview ? 'Overview' : 'Chapter') + ' · ' + title, area, button);
  }

  function questionSent() {
    if (source.simulated) {
      window.dispatchEvent(new Event('crit-team-asked'));
      return;
    }
    if (viewer) {
      viewer.postMessage({type:'asked'});
      return;
    }
    if (inboxReturn) {
      location.replace(inboxReturn);
      return;
    }
    // A standalone review has no Inbox frame. Reuse the native Finish receipt.
    const receipt = element('dialog', null, 'waiting-dialog approved crit-team-receipt');
    const header = element('div', null, 'waiting-header');
    const title = uiText('Question sent to the agent', 'Вопрос отправлен агенту');
    const message = element('p');
    receipt.setAttribute('aria-label', title);
    header.append(document.querySelector('#waitingOverlay .success-mark').cloneNode(true),
      element('h3', title), message);
    receipt.append(header);
    document.body.append(receipt);
    receipt.onclose = () => {
      window.crit.shared.clearAutoCloseTimers();
      receipt.remove();
    };
    receipt.showModal();
    window.crit.shared.scheduleAutoClose(3000, message, {title, dismiss:() => receipt.close()});
  }

  function question(actions, comment, path) {
    const last = comment.replies?.at(-1);
    if (!source?.ask_agent && !source?.ask_closed_round) return;
    if (source.ask_closed_round === api.round() || (!comment.agent_only && (path || !comment.story_ref)) || comment.resolved || comment.carried_forward ||
        comment.drifted || comment.live || comment.github_id || comment.gitlab_note_id || last?.agent_answer) return;
    const label = uiText('Ask agent', 'Спросить агента');
    const ask = ui.button(label);
    ask.dataset.teamAsk = "";
    ask.title = uiText('Send this thread to your agent. Keep it out of the published review.',
      'Передать эту ветку агенту и исключить её из публикации.');
    ask.onclick = async event => {
      event.stopPropagation();
      if (pending.has('ask') || !api.canAct() || !await drain() || !api.canAct() || !ask.isConnected) return;
      const round = api.round();
      const turns = api.agentTurns();
      ask.disabled = true;
      ask.textContent = uiText('Asking…', 'Жду ответ…');
      try {
        await save('ask', async () => {
          const response = await fetch('/api/team/ask', {
            method:'POST', headers:{'Content-Type':'application/json'},
            body:JSON.stringify({path, id:comment.id, body:comment.body, last:last?.id || '', round, agent_turns:turns}),
          });
          if (!response.ok) throw Error(response.status === 409
            ? uiText('The thread changed or a question is pending.', 'Ветка изменилась или агент уже отвечает.')
            : uiText('No answer saved. Check agent access and retry.', 'Ответ не сохранён. Проверь доступ агента и повтори.'));
          questionSent();
          return true;
        });
      } finally {
        ask.disabled = false;
        ask.textContent = label;
      }
    };
    actions.before(ask);
  }

  function refreshThreads() {
    if (!api) return;
    for (const area of document.querySelectorAll('#storyPane .crit-team-feedback')) {
      const notes = area.querySelector('.crit-team-notes');
      const comments = api.comments().filter(c => c.id === area.dataset.original ||
        (!c.carried_forward && (c.story_ref === area.dataset.storyRef ||
          (area.dataset.screenshotRef && c.story_ref === area.dataset.screenshotRef))));
      const signature = JSON.stringify(comments);
      if (notes.signature === signature) continue;
      notes.signature = signature;
      notes.replaceChildren();
      for (const comment of comments) {
        const card = api.thread(comment);
        card.dataset.teamThread = comment.id;
        const draft = api.replies.get(comment.id);
        if (draft?.form && draft.page === area.dataset.storyRef) {
          card.querySelector('.reply-form')?.replaceWith(draft.form);
        }
        // Reattach the original editor with its uploads and pending save.
        for (const reply of card.querySelectorAll('[data-reply-id]')) {
          const edit = api.replyEdits.get(reply.dataset.replyId);
          if (!edit || edit.page !== area.dataset.storyRef) continue;
          reply.querySelector('.reply-body').replaceWith(edit.field);
          reply.append(edit.actions);
        }
        notes.append(card);
      }
    }
  }

  function createEditor(pid, key, label, prefix, reference) {
    let saving = false;
    function close() {
      const {trigger} = editors.get(key);
      editors.delete(key);
      form.destroy();
      trigger.hidden = false;
      trigger.focus();
    }
    const form = window.crit.commentForm.createForm({
      submitLabel: uiText('Add comment', 'Добавить комментарий'),
      onInput(body) {
        const pending = window.crit.shared.hasPendingImage(body);
        const submit = form.el.querySelector('.comment-form-actions .btn-primary');
        submit.disabled = pending;
        submit.textContent = pending ? uiText('Uploading image…', 'Загружаю изображение…') : uiText('Add comment', 'Добавить комментарий');
      },
      // Route the cancel button and Escape through the same themed prompt.
      confirmDiscard: () => true,
      async onCancel() {
        if (saving) return;
        if (form.getBody().trim() && !await ui.confirmAction(uiText('Discard comment?', 'Удалить комментарий?'),
          uiText('Your comment has not been saved.', 'Комментарий ещё не сохранён.'), uiText('Discard', 'Удалить'), true)) return;
        close();
      },
      async onSubmit(body) {
        // Ctrl/Cmd+Enter can submit without clicking the disabled button.
        if (saving || window.crit.shared.hasPendingImage(body)) return;
        saving = true;
        form.el.inert = true;
        try {
          if (await save(key, () => api.review(prefix + '\n\n' + body, reference))) close();
        } finally {
          saving = false;
          form.el.inert = false;
          if (form.el.isConnected) form.focus();
        }
      },
    });
    form.getTextarea().setAttribute('aria-label', label);
    return {pid, form, discard: close};
  }

  function anchored(thread, keys) {
    return thread.line > 0 && ['old', 'new'].includes(thread.side) &&
      keys.has(thread.line + ':' + (thread.side === 'old' ? 'old' : ''));
  }

  function currentSource() {
    return source?.source_head && source.source_base && api.sourceScope(source.source_base, source.source_head);
  }

  function sourceAnnotations(path, keys, hideResolved) {
    if (!bySourcePath.has(path) || !currentSource()) return [];
    return bySourcePath.get(path).filter(t => (!hideResolved || !t.resolved) && anchored(t, keys))
      .map(t => ({id:t.id, end_line:t.line, side:t.side}));
  }

  function sourceThread(id, pid, inline = true) {
    const index = Number(id.slice('team-source-'.length));
    const thread = discussions[index];
    if (!thread || thread.id !== id) return null;
    const first = thread.messages[0];
    const location = thread.path ? thread.path + (thread.line ? ':' + thread.line : '') : uiText('General', 'Общее');
    const comment = {id, author:first.author, body:first.body, resolved:thread.resolved,
      start_line:thread.line, end_line:thread.line};
    const {wrapper, card, actions} = api.sourceCard(comment, {
      wrapperClass:'crit-team-thread' + (inline ? ' pierre-annotation diff-comment-' +
        (thread.side === 'old' ? 'left' : 'right') : ''),
      collapseDefault:thread.resolved || pid === 'overview',
      showLineRef:inline,
    });
    const meta = card.querySelector('.comment-header-left');
    const provider = {gitlab:'GitLab', github:'GitHub', forgejo:'Forgejo'}[source.provider];
    if (!inline) meta.append(element('span', location, 'comment-line-ref'));
    const badge = element('a', provider || uiText('Source', 'Источник'), 'forge-badge ' + (provider ? source.provider + '-badge' : ''));
    try {
      const url = new URL(thread.url);
      const loopback = source.provider === 'forgejo' && url.protocol === 'http:' &&
        (url.hostname === '[::1]' || url.hostname.startsWith('127.') && /^127\.\d+\.\d+\.\d+$/.test(url.hostname));
      if ((url.protocol === 'https:' || loopback) && !url.username && !url.password) {
        badge.href = url.href;
        badge.target = '_blank';
        badge.rel = 'noopener noreferrer';
        badge.title = uiText('Open original discussion', 'Открыть исходное обсуждение');
      }
    } catch { /* A provider can omit the link. */ }
    meta.append(badge);
    if (thread.resolved) meta.append(element('span', uiText('Resolved', 'Решено'), 'comment-line-ref'));
    function ask(target, n) {
      const address = uiText('Discussion ', 'Обсуждение ') + (index + 1) + ' · ' + location + uiText(' · message ', ' · сообщение ') + (n + 1);
      plugin?.discussion?.(target, body => save('source:' + address, () =>
        api.review(address + '\n\n' + body, pid, true)));
    }
    ask(actions, 0);
    if (thread.messages.length > 1) {
      const replies = element('div', null, 'comment-replies');
      thread.messages.slice(1).forEach((note, i) => {
        const reply = element('div', null, 'comment-reply');
        const header = element('div', null, 'reply-header');
        const controls = element('div', null, 'reply-actions');
        ask(controls, i + 1);
        header.append(element('span', '@' + (note.author || 'unknown'), 'comment-author-badge'), controls);
        reply.append(header, element('div', note.body, 'reply-body'));
        replies.append(reply);
      });
      card.append(replies);
    }
    delivery?.attachThread(thread, card, actions);
    return wrapper;
  }

  function renderDiscussions(parent, paths, pid) {
    const keys = new Map();
    const threads = discussions.filter(thread => {
      if (!thread.id || (paths && !paths.has(thread.path))) return false;
      // The overview is also the index for old, missing and collapsed hunks.
      if (pid === 'overview' || !thread.path || !currentSource()) return true;
      if (!keys.has(thread.path)) keys.set(thread.path, api.sourceKeys(thread.path, Boolean(pid)));
      return !anchored(thread, keys.get(thread.path));
    });
    if (!threads.length) return;
    const container = element('section', null, 'crit-team-discussions');
    container.appendChild(ui.divider(uiText('Source discussions', 'Обсуждения в репозитории'), threads.length));
    for (const thread of threads) container.append(sourceThread(thread.id, pid, false));
    parent.append(container);
  }

  // Rebuild only the source list. Local comment editors must retain focus and drafts.
  function refreshSourceDiscussions() {
    if (!discussions.length) return;
    const section = document.getElementById('reviewConversation');
    if (!section) return;
    section.querySelector('.crit-team-discussions')?.remove();
    const header = section.querySelector('.review-conversation-header');
    if (header) renderDiscussions({append: node => header.before(node)}, null, null);
  }

  function guideProgress(parent, pages, progress, show) {
    if (!pages.length || !document.body.classList.contains('crit-team-enabled')) return;
    const markable = pages.map(page => ({page, ...progress(page)})).filter(item => item.total > 0);
    if (!markable.length) return;
    const remaining = markable.filter(item => item.done < item.total);
    const done = markable.length - remaining.length;
    const bar = element('div', null, 'crit-guide-progress');
    const meter = element('progress');
    meter.setAttribute('aria-label', uiText('Review progress', 'Ход ревью'));
    meter.max = markable.length;
    meter.value = done;
    if (remaining.length) {
      const start = ui.button(done || remaining[0].done ? uiText('Continue review', 'Продолжить ревью') : uiText('Start review', 'Начать ревью'), 'btn btn-primary');
      start.addEventListener('click', () => show(remaining[0].page));
      bar.appendChild(start);
    }
    bar.append(meter, element('span', done + uiText(' of ', ' из ') + markable.length + uiText(' sections reviewed', ' разделов просмотрено')));
    parent.appendChild(bar);
  }

  return {init, drain, finished, syncQuestions, ready:() => delivery?.ready(), hasDelivery:() => Boolean(delivery),
    panelClosed:() => delivery?.panelClosed(), showComments:() => delivery?.showComments(),
    sourceThread, sourceAnnotations, workflow:() => workflow, feedback, question, refreshThreads, draftCard, proposals, draftIndex, request:(...args) => plugin?.request?.(...args),
    hover:(...args) => plugin?.hover?.(...args), reaction: (...args) => reaction(...args), renderVisuals, screenshotComment, renderDiscussions, refreshSourceDiscussions, guideProgress};
})();
