'use strict';

window.CritReviewDelivery = (() => {
  const {button, dialog, element} = window.crit.teamUI;
  const events = {comment: 'Comment', approve: 'Approve', 'request-changes': 'Request Changes'};
  const errors = {
    'Review pending': 'Close this dialog and finish saving your edits first.',
    check_gh: 'Check the GitHub CLI account and access to this pull request.',
    check_glab: 'Check the GitLab CLI account and access to this merge request.',
    revision_changed: 'Reopen this review from Inbox. The target or revision has changed.',
    wrong_target: 'Open a single pull or merge request from Inbox.',
    own_review: 'Use Comment on your own request.',
    no_new_comments: 'Add a message or a new public comment first.',
    message_required: 'Add an overall message explaining the requested changes.',
    drafts_present: 'Publish or discard existing drafts in GitLab before requesting changes.',
    quick_action: 'Remove GitLab slash commands before sending.',
    local_attachment: 'Remove local attachment links from public comments and the message before sending.',
    discussion_changed: 'This discussion changed. Reopen the MR from Inbox to review the latest replies.',
    partial_delivery: 'GitLab published part of the review. Check the MR before preparing the remaining changes.',
    stale_edit: 'A saved comment changed. Close this dialog and preview again.',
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
    return location + ' · ' + thread.url.split('#').pop() + (thread.resolved ? ' · Resolved' : '');
  }

  function editor(label, value = '') {
    const field = element('textarea', null, 'comment-textarea');
    field.setAttribute('aria-label', label);
    field.placeholder = label;
    field.rows = 3;
    field.value = value;
    return field;
  }

  function discussionFields(container, threads) {
    for (const thread of threads || []) {
      if (!thread.thread_id || !thread.messages?.length) continue;
      const details = element('details');
      const title = threadLabel(thread);
      const first = thread.messages[0];
      const summary = element('summary', title + ' · @' + first.author + ' · ' + first.body.slice(0, 100));
      summary.style.cssText = 'cursor:pointer;padding:8px 0';
      details.append(summary);
      for (const note of thread.messages) {
        const text = element('div', '@' + note.author + ' · ' + note.body);
        text.style.cssText = 'white-space:pre-wrap;margin:8px 0';
        details.append(text);
      }
      const reply = editor('Reply to ' + title);
      const resolve = element('input');
      resolve.type = 'checkbox';
      details.append(reply);
      if (thread.resolvable && !thread.resolved) {
        const label = element('label');
        label.append(resolve, ' Resolve this discussion');
        details.append(label);
      }
      container.controls.set(thread.thread_id, {reply, resolve});
      container.append(details);
    }
    if (container.controls.size) container.prepend(element('strong', 'GitLab discussions'));
  }

  function commentFields(container, drafts, edits) {
    container.replaceChildren();
    if (!drafts?.length) return;
    container.append(element('p', 'Edits here affect this publication only. Preview again after editing.'));
    for (const draft of drafts) {
      const field = editor(draft.label, draft.body);
      field.oninput = () => { edits[draft.key] = field.value; };
      container.append(element('strong', draft.label), field);
    }
  }

  function showPreview(view, plan) {
    const summary = element('div');
    summary.style.cssText = 'padding:12px;background:var(--crit-editor-bg);border-radius:var(--crit-r-md);overflow-wrap:anywhere';
    const revision = element('code', plan.head);
    revision.style.cssText = 'display:block;margin:4px 0 12px;white-space:normal';
    summary.append(element('strong', events[plan.event] + ' · ' + plan.target),
      element('div', '@' + plan.account), revision);
    if (plan.body) summary.append(element('pre', plan.body));
    for (const note of plan.inline) {
      const range = (note.start_line ? note.start_line + '–' : '') + note.line;
      summary.append(element('strong', note.path + ':' + range + (note.side === 'LEFT' ? ' (old)' : ' (new)')),
        element('pre', note.body));
    }
    for (const action of plan.threads || []) {
      summary.append(element('strong', threadLabel(action.context)));
      for (const note of action.context.messages) {
        summary.append(element('pre', '@' + note.author + ' · ' + note.body));
      }
      if (action.reply) summary.append(element('strong', 'Your reply'), element('pre', action.reply));
      if (action.resolve) summary.append(element('strong', 'Resolve this discussion'));
    }
    for (const text of summary.querySelectorAll('pre')) {
      text.style.cssText = 'white-space:pre-wrap;overflow-wrap:anywhere;margin:10px 0;font:inherit';
    }
    view.replaceChildren(summary);
    if (plan.message_sent) view.append(element('p', 'Your overall message was sent earlier and will be omitted.'));
    if (plan.skipped) view.append(element('small', 'Excluded comments and replies · ' + plan.skipped));
    if (plan.provider === 'gitlab' && (plan.inline.length || plan.threads?.length || (plan.event === 'approve' && plan.body))) {
      view.append(element('p', 'GitLab performs each action separately. Earlier changes stay public if a later step fails.'));
    }
    if (plan.provider === 'gitlab' && plan.event === 'request-changes') {
      view.append(element('p', 'GitLab publishes all your drafts with this request. Keep drafts empty until it finishes.'));
    }
  }

  function mount({container, call, beforeOpen}) {
    const open = button('Publish review');
    open.setAttribute('aria-haspopup', 'dialog');
    container.append(open);
    open.onclick = async () => {
      // Deal with pending review edits before collecting publication-only text.
      if (open.disabled) return;
      if (beforeOpen) {
        open.disabled = true;
        try {
          if (!await beforeOpen()) return;
        } finally {
          open.disabled = false;
        }
      }
      const modal = dialog('Publish review', 'finish-error-dialog');
      modal.style.cssText = 'width:min(92vw,600px);font-size:14px;max-height:88vh;overflow:auto;overflow-wrap:anywhere';
      const fields = element('div');
      fields.style.cssText = 'display:grid;grid-template-columns:minmax(0,1fr);gap:12px';
      const event = element('select', null, 'btn');
      event.setAttribute('aria-label', 'Review decision');
      for (const [value, label] of Object.entries(events)) {
        const option = element('option', label);
        option.value = value;
        event.append(option);
      }
      const message = element('textarea', null, 'comment-textarea');
      message.rows = 3;
      message.placeholder = 'Overall message';
      message.setAttribute('aria-label', message.placeholder);
      const comments = element('div');
      const discussions = element('div');
      discussions.controls = new Map();
      const edits = {};
      fetch('/api/team/discussions', {cache:'no-store'}).then(response => response.json())
        .then(rows => discussionFields(discussions, rows))
        .catch(() => { discussions.textContent = 'Discussion details unavailable.'; });
      const view = element('div');
      view.tabIndex = -1;
      const status = element('p');
      status.setAttribute('role', 'status');
      const actions = element('div', null, 'confirm-actions-row');
      actions.style.justifyContent = 'flex-end';
      const cancel = button('Close', 'btn');
      const preview = button('Preview', 'btn btn-primary');
      const send = button('Confirm and send', 'btn btn-primary');
      const edit = button('Edit', 'btn');
      let busy = false;
      function reset() {
        event.hidden = message.hidden = comments.hidden = discussions.hidden = false;
        event.disabled = message.disabled = false;
        status.textContent = '';
        view.replaceChildren();
        actions.replaceChildren(cancel, preview);
      }
      async function perform(confirmation) {
        if (busy) return;
        busy = comments.inert = discussions.inert = true;
        const sending = Boolean(confirmation);
        for (const control of [cancel, edit, preview, send, event, message]) control.disabled = true;
        status.textContent = sending ? 'Sending…' : 'Checking the latest revision…';
        try {
          const threads = {};
          for (const [id, {reply, resolve}] of discussions.controls) {
            if (reply.value.trim() || resolve.checked) threads[id] = {reply:reply.value, resolve:resolve.checked};
          }
          const data = {event: event.value, message: message.value, edits:{...edits}, threads};
          if (sending) data.confirmation = confirmation;
          const result = await call(sending ? 'delivery.send' : 'delivery.preview', data);
          if (sending) {
            if (result?.sent !== true) throw new Error('delivery_uncertain');
            actions.replaceChildren(cancel);
            status.textContent = 'Review sent. Finish the local round separately.';
          } else {
            if (!result?.confirmation || result.event !== data.event) throw new Error('new_preview');
            showPreview(view, result);
            commentFields(comments, result.drafts, edits);
            event.hidden = message.hidden = comments.hidden = discussions.hidden = true;
            status.textContent = 'Check the account, revision and exact text before sending.';
            send.onclick = () => perform(result.confirmation);
            actions.replaceChildren(cancel, edit, send);
          }
        } catch (error) {
          reset();
          const code = error?.code || error?.message;
          status.textContent = errors[code] || (sending ? errors.delivery_uncertain : 'Could not prepare the review.');
          if (sending && (!errors[code] || ['delivery_uncertain', 'approval_uncertain', 'partial_delivery', 'note_sent_only'].includes(code))) {
            actions.replaceChildren(cancel);
          }
        } finally {
          busy = comments.inert = discussions.inert = false;
          for (const control of [cancel, edit, preview, send]) control.disabled = false;
          if (actions.contains(send)) view.focus();
          else if (actions.contains(preview)) preview.focus();
          else cancel.focus();
        }
      }
      modal.oncancel = e => { if (busy) e.preventDefault(); };
      cancel.onclick = () => modal.close();
      preview.onclick = () => perform();
      edit.onclick = () => { reset(); message.focus(); };
      fields.append(element('h3', 'Publish review'),
        element('p', 'Preview saved public comments and your message. Local replies and agent-only notes stay private.'),
        event, message, comments, discussions, view, status, actions);
      modal.append(fields);
      reset();
      document.body.append(modal);
      modal.showModal();
    };
  }
  return Object.freeze({mount});
})();
