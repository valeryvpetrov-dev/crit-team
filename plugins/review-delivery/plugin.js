'use strict';

window.CritReviewDelivery = (() => {
  const {button, element} = window.crit.teamUI;
  const uiText = window.crit.i18n?.t || (en => en);
  const events = {approve: uiText('Approve', 'Одобрить'), comment: uiText('Comment', 'Комментировать'), 'request-changes': uiText('Request Changes', 'Запросить правки')};
  const errors = {
    'Review pending': uiText('Save your edits first.', 'Сначала сохрани правки.'),
    check_gh: 'Check the GitHub CLI account and access to this pull request.',
    check_forgejo: 'Check the Forgejo origin, token and access to this pull request.',
    check_glab: 'Check the GitLab CLI account and access to this merge request.',
    revision_changed: 'Reopen this review from Inbox. The target or revision has changed.',
    wrong_target: 'Open a single pull or merge request from Inbox.',
    own_review: 'Use Comment on your own request.',
    no_new_comments: uiText('Add a message or a new public comment first.', 'Добавь сообщение или публичный комментарий.'),
    message_required: uiText('Add an overall message explaining the requested changes.', 'Опиши нужные правки в общем комментарии.'),
    forgejo_timeout: 'Forgejo checks timed out before sending. Preview again.',
    forgejo_drafts: 'Submit or discard your pending review in Forgejo, then preview again.',
    drafts_present: 'Publish or discard existing drafts in GitLab before requesting changes.',
    quick_action: 'Remove GitLab slash commands before sending.',
    local_attachment: 'Remove local attachment links from public comments and the message before sending.',
    discussion_changed: 'This discussion changed. Reopen the request from Inbox to review the latest replies.',
    partial_delivery: 'GitLab published part of the review. Check the MR before preparing the remaining changes.',
    stale_edit: 'A saved comment changed. Check the changes and preview again.',
    empty_edit: 'A comment is empty. Add text or remove it from the review.',
    duplicate_edit: 'This edit duplicates another comment. Check your changes.',
    invalid_path: 'A file path cannot be included safely. Check the local comments.',
    new_preview: 'The preview expired or changed. Check the account, revision and comments again.',
    reply_sent: 'You already sent this reply. Clear it or change the text before previewing again.',
    already_sent: 'You already sent this decision. Use Comment for follow-up notes.',
    busy: 'Another delivery is in progress. Wait for it to finish.',
    note_sent_only: 'GitLab published your comments. Approval was skipped. Check the revision and account.',
    approval_uncertain: 'GitLab published your comments. Check the approval in GitLab before taking further action.',
    delivery_uncertain: 'Delivery is unconfirmed. Check the original request. Automatic resending is blocked.',
  };

  function threadLabel(thread) {
    const location = thread.path ? thread.path + (thread.line ? ':' + thread.line : '') : 'Discussion';
    const author = thread.messages?.[0]?.author;
    return location + (thread.side === 'old' ? uiText(' (old)', ' (было)') : '') + (author ? ' · @' + author : '') +
      (thread.resolved ? ' · Resolved' : '');
  }

  function editor(label, value = '') {
    const field = element('textarea', null, 'comment-textarea');
    field.setAttribute('aria-label', label);
    field.placeholder = label;
    field.rows = 3;
    field.value = value;
    return field;
  }

  function note(label, text) {
    const card = element('div', null, 'comment-card');
    const header = element('div', label, 'comment-header');
    card.append(header, element('div', text, 'comment-body'));
    return card;
  }

  function showPreview(view, plan) {
    const identity = element('div', plan.target, 'delivery-target');
    const revision = element('code', plan.head);
    identity.append(' · @' + plan.account, revision);
    view.replaceChildren(identity);
    if (plan.body) view.append(note(events[plan.event], plan.body));
    for (const item of plan.inline) {
      const range = (item.start_line ? item.start_line + '–' : '') + item.line;
      view.append(note(item.path + ':' + range + (item.side === 'LEFT' ? uiText(' (old)', ' (было)') : uiText(' (new)', ' (стало)')), item.body));
    }
    for (const action of plan.threads || []) {
      const context = element('details');
      context.append(element('summary', threadLabel(action.context)));
      for (const message of action.context.messages) context.append(note('@' + message.author, message.body));
      view.append(context);
      if (action.reply) view.append(note(plan.provider === 'forgejo' ? uiText('Linked reply in review body', 'Ответ со ссылкой в тексте ревью') : uiText('Your reply', 'Твой ответ'), action.reply));
      if (action.resolve) view.append(element('p', uiText('Resolve this discussion', 'Закрыть обсуждение')));
    }
    if (plan.message_sent) view.append(element('p', uiText('Your message was already sent and will be omitted.', 'Сообщение уже отправлено и не войдёт в ревью.')));
    if (plan.skipped) view.append(element('p', uiText('Excluded comments and replies · ', 'Исключённые комментарии и ответы · ') + plan.skipped));
    if (plan.provider === 'gitlab' && plan.event === 'request-changes') {
      view.append(element('p', uiText('GitLab publishes all your drafts with this request. Keep drafts empty until it finishes.', 'GitLab опубликует все черновики вместе с этим запросом. До окончания отправки не создавай черновиков.')));
    }
  }

  function mount({container, call, panel, provider, own, beforeOpen, decisionBar = false}) {
    const forge = {gitlab:'GitLab', github:'GitHub', forgejo:'Forgejo'}[provider];
    const sidebar = document.getElementById('commentsPanel');
    const narrow = window.matchMedia('(max-width: 1199px)');
    const section = element('section', null, 'crit-delivery');
    section.hidden = true;
    section.id = 'reviewDelivery';
    section.setAttribute('aria-label', uiText('Publish review', 'Отправить ревью'));
    const heading = element('div', null, 'comments-panel-header-row1');
    const title = element('span', null, 'comments-panel-title');
    const close = button('✕', 'comments-panel-close');
    close.setAttribute('aria-label', uiText('Close review editor', 'Закрыть редактор ревью'));
    const back = button('', 'comments-panel-close delivery-back');
    back.innerHTML = window.crit.icons.ICON_CHEVRON;
    back.title = uiText('Back to editing', 'Вернуться к редактированию');
    back.setAttribute('aria-label', back.title);
    const discard = button('', 'delete-btn');
    discard.innerHTML = window.crit.icons.ICON_DELETE;
    discard.title = uiText('Discard draft', 'Удалить черновик');
    discard.setAttribute('aria-label', discard.title);
    const tools = element('div', null, 'comment-actions');
    tools.append(discard, close);
    const caption = element('div', null, 'comments-panel-header-left');
    caption.append(back, title);
    heading.append(caption, tools);
    const body = element('div', null, 'comments-panel-body');
    const compose = element('div', null, 'comment-form');
    const choice = element('div', null, 'comments-filter-toggle delivery-choice');
    choice.setAttribute('role', 'group');
    choice.setAttribute('aria-label', uiText('Review decision', 'Решение по ревью'));
    const message = editor(uiText('Overall message', 'Общий комментарий'));
    const edits = element('div');
    const view = element('div', null, 'delivery-preview');
    view.tabIndex = -1;
    const hint = element('p', uiText('Preview includes saved public comments. Agent notes and local replies stay private.', 'В предпросмотр войдут сохранённые публичные комментарии. Заметки агента и локальные ответы останутся у тебя.'));
    const status = element('div', null, 'delivery-status');
    status.setAttribute('role', 'status');
    const actions = element('div', null, 'comment-form-actions');
    const preview = button(uiText('Preview', 'Предпросмотр'), 'btn btn-sm btn-primary');
    const send = button(uiText('Send review', 'Отправить ревью'), 'btn btn-sm btn-primary');
    const warning = element('span', uiText('If GitLab fails midway, sent items stay public.', 'При сбое GitLab уже отправленные комментарии останутся видны.'), 'delivery-warning');
    compose.append(message, edits);
    const expanded = decisionBar && !own;
    if (!own && !expanded) body.append(choice);
    body.append(compose, hint, view, status, actions);
    section.append(heading, body);

    let decision = 'comment', busy = false, previousPanel = false, checked = null;
    const decisions = new Map(), threads = new Map(), published = new Set();
    const changes = new Map();
    const pending = () => message.value.trim() || threads.size || changes.size;
    function protectDraft(event) {
      if (!pending() && !busy) return;
      event.preventDefault();
      event.returnValue = true;
    }
    window.addEventListener('beforeunload', protectDraft);
    const trigger = expanded ? null : button(uiText('Review', 'Ревью'), 'btn btn-primary');
    const controls = [];
    function addControl(control, value) {
      control.disabled = true;
      control.setAttribute('aria-label', control.textContent);
      control.setAttribute('aria-controls', section.id);
      control.onclick = () => start(value || decision);
      controls.push(control);
      container.append(control);
    }
    if (trigger) addControl(trigger);
    async function start(value) {
      if (busy || controls.some(control => control.disabled)) return;
      if (!section.hidden && (!expanded || decision === value)) return hide(true);
      busy = true;
      try {
        if (!await beforeOpen()) return;
        if (expanded) decision = value;
        open();
      } finally { busy = false; }
    }
    const styles = {approve:'btn-success', comment:'btn-primary', 'request-changes':'btn-danger'};
    for (const [value, label] of Object.entries(own ? {} : events)) {
      const control = button(label, expanded ? 'btn ' + styles[value] : 'toggle-btn');
      decisions.set(value, control);
      if (expanded) {
        control.title = label + uiText(' on ', ' в ') + forge;
        addControl(control, value);
      } else {
        control.onclick = () => {
          if (busy || checked || value === decision) return;
          decision = value;
          reset();
        };
        choice.append(control);
      }
    }

    function place() {
      if (narrow.matches) {
        document.querySelector('.main-layout').before(section);
        panel(false);
      } else {
        sidebar.prepend(section);
        panel(true);
      }
    }
    narrow.addEventListener('change', () => {
      if (!section.hidden) place();
    });
    function update() {
      for (const [value, control] of decisions) {
        if (expanded) {
          control.setAttribute('aria-expanded', String(!section.hidden && decision === value));
          control.classList.toggle('has-draft', Boolean(pending()) && decision === value);
        } else {
          control.classList.toggle('active', decision === value);
          control.setAttribute('aria-pressed', String(decision === value));
        }
      }
      const count = threads.size;
      const discussions = count ? uiText(count + (count === 1 ? ' discussion' : ' discussions'), 'Обсуждения · ' + count) : '';
      title.textContent = (checked || own || expanded ? events[decision] : uiText('Review', 'Ревью')) +
        uiText(' on ', ' в ') + forge + (discussions ? ' · ' + discussions : '');
      back.hidden = !checked;
      tools.hidden = Boolean(checked);
      discard.hidden = !pending();
      if (trigger) {
        trigger.setAttribute('aria-expanded', String(!section.hidden));
        trigger.classList.toggle('has-draft', Boolean(pending()));
        trigger.title = (pending() ? uiText('Continue draft on ', 'Продолжить черновик в ') : uiText('Review on ', 'Ревью в ')) + forge;
      }
    }
    function reset(text = '') {
      checked = null;
      choice.hidden = compose.hidden = hint.hidden = false;
      status.textContent = text;
      view.hidden = true;
      view.replaceChildren();
      actions.replaceChildren(preview);
      update();
    }
    function open() {
      if (section.hidden) {
        previousPanel = !sidebar.classList.contains('comments-panel-hidden');
        section.hidden = false;
        place();
      }
      reset();
      body.scrollTop = 0;
      message.focus();
      if (narrow.matches) section.scrollIntoView({block:'start'});
    }
    function hide(restore) {
      if (busy || section.hidden) return;
      section.hidden = true;
      update();
      if (restore) panel(previousPanel);
      if (restore) (expanded ? decisions.get(decision) : trigger).focus();
    }
    back.onclick = () => {
      if (!checked || busy) return;
      reset();
      body.scrollTop = 0;
      message.focus();
    };
    close.onclick = () => hide(true);
    section.addEventListener('keydown', e => {
      e.stopPropagation();
      if (e.key === 'Escape' && !busy) {
        e.preventDefault();
        if (checked) back.onclick();
        else hide(true);
      }
    });
    message.oninput = update;

    // Pierre recycles annotations. Keep a single draft per discussion, including
    // when the same thread is visible in both the outline and a chapter.
    // Detached Pierre annotations may be mounted again. Track each live
    // form weakly, so a discarded or sent reply cannot reappear on scroll.
    const forms = new Map();
    function* liveForms(id) {
      const refs = forms.get(id);
      for (const ref of refs || []) {
        const form = ref.deref();
        if (!form) { refs.delete(ref); continue; }
        yield form;
      }
    }
    function lockReply(form, locked) {
      form.inert = locked;
      const resolve = form.closest('.comment-card')?.querySelector('.resolve-btn');
      if (resolve) resolve.inert = locked;
    }
    function lockReplies(locked) {
      for (const id of forms.keys()) {
        for (const form of liveForms(id)) lockReply(form, locked);
      }
    }
    function sync(id) {
      const draft = threads.get(id);
      for (const form of liveForms(id)) {
        const field = form.querySelector('textarea');
        const resolve = form.closest('.comment-card')?.querySelector('.resolve-btn');
        if (published.has(id)) {
          form.replaceChildren(element('span', uiText('Sent · Reopen the request to refresh this thread.', 'Отправлено. Открой ревью заново, чтобы обновить обсуждение.')));
          resolve?.remove();
          continue;
        }
        if (field.value !== (draft?.reply || '')) field.value = draft?.reply || '';
        field.rows = field.value || field === document.activeElement ? 3 : 1;
        if (resolve) {
          resolve.classList.toggle('resolve-btn--active', Boolean(draft?.resolve));
          resolve.setAttribute('aria-pressed', String(Boolean(draft?.resolve)));
          resolve.textContent = draft?.resolve ? uiText('Undo resolve', 'Отменить закрытие') : uiText('Resolve', 'Закрыть обсуждение');
        }
      }
    }
    function attachThread(thread, card, controls) {
      const id = thread.thread_id;
      if (!['gitlab', 'forgejo'].includes(provider) || !id || !thread.messages?.length) return;
      const form = element('div', null, 'reply-form delivery-reply');
      form.dataset.thread = id;
      card.append(form);
      if (published.has(id)) {
        form.append(uiText('Sent · Reopen the request to refresh this thread.', 'Отправлено. Открой ревью заново, чтобы обновить обсуждение.'));
        return;
      }
      if (!forms.has(id)) forms.set(id, new Set());
      const refs = forms.get(id);
      for (const ref of refs) if (!ref.deref()) refs.delete(ref);
      refs.add(new WeakRef(form));
      const field = editor(uiText('Reply to ', 'Ответ на ') + threadLabel(thread), threads.get(id)?.reply || '');
      field.className = 'reply-input';
      field.placeholder = provider === 'forgejo' ? uiText('Link a reply in the Forgejo review…', 'Ответ со ссылкой в ревью Forgejo…') : uiText('Reply in GitLab review…', 'Ответ в ревью GitLab…');
      field.rows = field.value ? 3 : 1;
      field.onfocus = () => { field.rows = 3; };
      field.onkeydown = event => event.stopPropagation();
      field.onblur = () => { if (!field.value) field.rows = 1; };
      form.append(field);
      function change(resolve) {
        if (busy) {
          field.value = threads.get(id)?.reply || '';
          return;
        }
        if (field.value.trim() || resolve) threads.set(id, {reply:field.value, resolve});
        else threads.delete(id);
        if (checked) reset('Discussion changed. Preview again before sending.');
        sync(id);
        update();
      }
      field.oninput = () => change(Boolean(threads.get(id)?.resolve));
      if (provider === 'gitlab' && thread.resolvable && !thread.resolved) {
        const active = Boolean(threads.get(id)?.resolve);
        const resolve = button(active ? uiText('Undo resolve', 'Отменить закрытие') : uiText('Resolve', 'Закрыть обсуждение'), 'resolve-btn');
        resolve.title = uiText('Include resolution in your next GitLab review', 'Закрыть обсуждение при отправке ревью в GitLab');
        resolve.classList.toggle('resolve-btn--active', active);
        resolve.setAttribute('aria-pressed', String(active));
        resolve.onclick = () => change(!threads.get(id)?.resolve);
        controls.append(resolve);
      }
      lockReply(form, Boolean(actions.inert));
    }

    function clear(sent) {
      decision = 'comment';
      message.value = '';
      edits.replaceChildren();
      changes.clear();
      for (const id of [...threads.keys()]) {
        if (sent) published.add(id);
        threads.delete(id);
        sync(id);
      }
      reset();
    }
    discard.onclick = () => {
      discard.hidden = true;
      const cancel = button(uiText('Keep editing', 'Вернуться к правкам'));
      const confirm = button(uiText('Discard all', 'Удалить всё'), 'btn btn-sm btn-danger');
      cancel.onclick = () => reset();
      confirm.onclick = () => { clear(false); hide(true); };
      actions.replaceChildren(cancel, confirm);
      status.textContent = uiText('Discard the message, publication edits and all discussion drafts?', 'Удалить сообщение, правки и все черновики ответов?');
      cancel.focus();
    };
    function editDrafts(drafts) {
      edits.replaceChildren();
      if (!drafts?.length) return;
      edits.append(element('p', 'Changes here apply only to this publication.'));
      for (const draft of drafts) {
        const field = editor(draft.label, draft.body);
        field.oninput = () => {
          changes.set(draft.key, field.value);
          update();
        };
        edits.append(element('div', draft.label, 'comment-form-header'), field);
      }
    }
    async function perform(sending) {
      if (busy || (sending && !checked)) return;
      busy = true;
      section.setAttribute('aria-busy', 'true');
      container.inert = choice.inert = compose.inert = actions.inert = heading.inert = true;
      lockReplies(true);
      status.textContent = sending ? uiText('Sending…', 'Отправляю…') : uiText('Checking the latest revision…', 'Проверяю последнюю версию…');
      const data = sending ? {...checked.data, confirmation:checked.plan.confirmation} :
        {event:decision, message:message.value, edits:Object.fromEntries(changes), threads:Object.fromEntries(threads)};
      try {
        const result = await call(sending ? 'delivery.send' : 'delivery.preview', data);
        if (sending) {
          if (result?.sent !== true) throw new Error('delivery_uncertain');
          clear(true);
          choice.hidden = compose.hidden = hint.hidden = true;
          status.textContent = uiText('Review sent. Finish the local round separately.', 'Ревью отправлено. Заверши локальный раунд отдельно.');
          actions.replaceChildren();
        } else {
          if (!result?.confirmation || result.event !== data.event) throw new Error('new_preview');
          showPreview(view, result);
          editDrafts(result.drafts);
          checked = {data, plan:result};
          update();
          choice.hidden = compose.hidden = hint.hidden = true;
          view.hidden = false;
          status.textContent = '';
          actions.replaceChildren(send);
          if (result.provider === 'gitlab' && (result.inline.length || result.threads?.length ||
              (result.event === 'approve' && result.body))) actions.prepend(warning);
        }
      } catch (error) {
        const code = error?.code || error?.message;
        reset(errors[code] || (sending ? errors.delivery_uncertain : 'Could not prepare the review.'));
        if (code === 'stale_edit') {
          const restore = button(uiText('Reset comment edits', 'Сбросить правки комментариев'));
          restore.onclick = () => {
            changes.clear();
            edits.replaceChildren();
            reset('Using the current saved comments. Preview again before sending.');
          };
          actions.prepend(restore);
        }
        if (sending && (!errors[code] || ['delivery_uncertain', 'approval_uncertain', 'partial_delivery', 'note_sent_only'].includes(code))) {
          actions.replaceChildren();
        }
      } finally {
        busy = container.inert = choice.inert = compose.inert = actions.inert = heading.inert = false;
        lockReplies(false);
        section.setAttribute('aria-busy', 'false');
        // The sidebar may have been collapsed by another control mid-send.
        if (sending && !narrow.matches && sidebar.classList.contains('comments-panel-hidden')) panel(true);
        if (checked) view.focus();
        else if (actions.contains(preview)) preview.focus();
        else close.focus();
      }
    }
    preview.onclick = () => perform(false);
    send.onclick = () => perform(true);
    reset();
    return {
      attachThread,
      ready() {
        for (const control of controls) control.disabled = false;
      },
      panelClosed() { if (!narrow.matches) hide(false); },
      showComments() {
        if (section.hidden || narrow.matches) return false;
        hide(false);
        return true;
      },
      canLeave() {
        if (busy) return false;
        if (!pending()) return true;
        open();
        status.textContent = uiText('Preview and send or discard the publication draft before leaving.', 'Перед выходом проверь и отправь черновик или удали его.');
        return false;
      },
    };
  }
  return Object.freeze({mount});
})();
