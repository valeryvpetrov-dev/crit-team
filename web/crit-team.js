'use strict';

window.crit = window.crit || {};
window.crit.team = (() => {
  let vocabulary = {};
  let discussions = [];

  const ui = window.crit.teamUI;
  const {element} = ui;

  async function init() {
    try {
      const response = await fetch('/api/team/config');
      if (!response.ok) return;
      const config = await response.json();
      try {
        const threads = await fetch('/api/team/discussions');
        if (threads.ok) discussions = (await threads.json()) || [];
      } catch {
        // Loss of the linked discussion does not block the review.
      }
      for (const warning of discussions.filter(thread => thread.notice)) {
        const alert = element('p', warning.notice, 'crit-team-notice');
        alert.setAttribute('role', 'status');
        const header = document.querySelector('.header');
        header.classList.add('has-team-notice');
        header.appendChild(alert);
      }
      vocabulary = config.reactions || {};
      const inbox = document.getElementById('teamInboxLink');
      inbox.href = config.inbox;
      inbox.hidden = false;
      const guide = document.getElementById('teamGuideButton');
      guide.hidden = config.can_guide === false;
      guide.addEventListener('click', async () => {
        guide.disabled = true;
        try {
          const resp = await fetch('/api/team/guide', {method: 'POST'});
          if (resp.status === 204) throw new Error('No changed hunks to guide.');
          if (!resp.ok) throw new Error((await resp.text()).trim());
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

  function reaction(actions, comment, path, reply) {
    const labels = Object.entries(vocabulary);
    const target = reply || comment;
    if (!labels.length && !target.reaction) return;
    const select = element('select', null, 'settings-select crit-team-reaction');
    select.setAttribute('aria-label', reply ? 'Reaction to reply' : 'Reaction to comment');
    select.appendChild(new Option('React', ''));
    for (const [symbol, label] of labels) select.appendChild(new Option(symbol + ' ' + label, symbol));
    if (target.reaction && !Object.hasOwn(vocabulary, target.reaction)) {
      select.appendChild(new Option(target.reaction, target.reaction));
    }
    select.value = target.reaction || '';
    select.addEventListener('click', event => event.stopPropagation());
    select.addEventListener('change', async () => {
      select.disabled = true;
      try {
        const response = await fetch('/api/team/reaction', {
          method: 'PUT',
          headers: {'Content-Type': 'application/json'},
          body: JSON.stringify({path: path || '', id: comment.id, reply_id: reply?.id, reaction: select.value}),
        });
        if (!response.ok) throw new Error('Could not save reaction.');
        target.reaction = (await response.json()).reaction;
      } catch (error) {
        select.value = target.reaction || '';
        window.dispatchEvent(new CustomEvent('crit-team-error', {detail: error.message}));
      } finally {
        select.disabled = false;
      }
    });
    actions.prepend(select);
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
        if (compares) side.appendChild(element('strong', label, 'crit-visual__label'));
        side.appendChild(element('span', value, 'crit-visual__text'));
        if (pair) {
          const frame = ui.button('', 'crit-visual__frame');
          frame.setAttribute('aria-label', 'Enlarge ' + label.toLowerCase() + ' screenshot');
          frame.addEventListener('click', () => {
            const dialog = ui.dialog(image.alt, 'crit-visual__dialog');
            const close = ui.button('Close image');
            close.addEventListener('click', () => dialog.close());
            dialog.append(close, image.cloneNode());
            document.body.appendChild(dialog);
            dialog.showModal();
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
            const comment = ui.button('Comment on ' + label.toLowerCase() + ' screenshot', 'btn btn-sm crit-visual__comment');
            comment.addEventListener('click', () => onComment(label, side, comment));
            side.appendChild(comment);
          }
        }
        row.appendChild(side);
      }
      panel.appendChild(row);
    }
    if (panel.childElementCount) parent.appendChild(panel);
  }

  function screenshotComment(side, trigger, save) {
    if (side.querySelector('.comment-form')) return;
    let saving = false;
    function close() {
      form.destroy();
      trigger.hidden = false;
      trigger.focus();
    }
    const form = window.crit.commentForm.createForm({
      submitLabel: 'Add comment',
      onInput(body) {
        const pending = window.crit.shared.hasPendingImage(body);
        const submit = form.el.querySelector('.comment-form-actions .btn-primary');
        submit.disabled = pending;
        submit.textContent = pending ? 'Uploading image…' : 'Add comment';
      },
      // Route the cancel button and Escape through the same themed prompt.
      confirmDiscard: () => true,
      async onCancel() {
        if (saving) return;
        if (form.getBody().trim() && !await ui.confirmAction('Discard comment?',
          'Your screenshot comment has not been saved.', 'Discard', true)) return;
        close();
      },
      async onSubmit(body) {
        // Ctrl/Cmd+Enter can submit without clicking the disabled button.
        if (saving || window.crit.shared.hasPendingImage(body)) return;
        saving = true;
        form.el.inert = true;
        try {
          if (await save(body)) close();
        } finally {
          saving = false;
          form.el.inert = false;
          if (form.el.isConnected) form.focus();
        }
      },
    });
    form.getTextarea().setAttribute('aria-label', 'Screenshot comment');
    trigger.hidden = true;
    side.append(form.el);
    form.focus();
  }

  function renderDiscussions(parent, paths) {
    const threads = discussions.filter(thread => !thread.notice && (!paths || paths.has(thread.path)));
    if (!threads.length) return;
    const container = element('section', null, 'crit-team-discussions');
    container.appendChild(ui.divider('Source discussions', threads.length));
    for (const discussion of threads) {
      const thread = element('details', null, 'crit-team-thread');
      const location = discussion.path ?
        discussion.path + (discussion.line ? ':' + discussion.line : '') : 'General discussion';
      const status = discussion.resolved ? 'Resolved' : 'Discussion';
      thread.appendChild(element('summary', location + ' · ' + status));
      for (const message of discussion.messages || []) {
        const line = element('div', null, 'comment-body crit-team-thread__message');
        if (message.author) line.appendChild(element('strong', message.author));
        line.appendChild(element('p', message.body));
        thread.appendChild(line);
      }
      try {
        const url = new URL(discussion.url);
        if (url.protocol === 'https:' && !url.username && !url.password) {
          const link = element('a', 'Open original discussion');
          link.href = url.href;
          link.target = '_blank';
          link.rel = 'noopener noreferrer';
          thread.appendChild(link);
        }
      } catch {
        // The provider may leave a working discussion URL out.
      }
      container.appendChild(thread);
    }
    parent.appendChild(container);
  }

  function guideProgress(parent, pages, progress, show) {
    if (!pages.length || !document.body.classList.contains('crit-team-enabled')) return;
    const markable = pages.map(page => ({page, ...progress(page)})).filter(item => item.total > 0);
    if (!markable.length) return;
    const remaining = markable.filter(item => item.done < item.total);
    const done = markable.length - remaining.length;
    const bar = element('div', null, 'crit-guide-progress');
    const meter = element('progress');
    meter.setAttribute('aria-label', 'Review progress');
    meter.max = markable.length;
    meter.value = done;
    if (remaining.length) {
      const start = ui.button(done || remaining[0].done ? 'Continue review' : 'Start review', 'btn btn-primary');
      start.addEventListener('click', () => show(remaining[0].page));
      bar.appendChild(start);
    }
    bar.append(meter, element('span', done + ' of ' + markable.length + ' sections reviewed'));
    parent.appendChild(bar);
  }

  return {init, reaction, renderVisuals, screenshotComment, renderDiscussions, guideProgress};
})();
