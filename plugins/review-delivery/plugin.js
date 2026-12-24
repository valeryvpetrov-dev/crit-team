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
    invalid_path: 'A file path cannot be included safely. Check the local comments.',
    new_preview: 'The preview expired or changed. Check the account, revision and comments again.',
    already_sent: 'You already sent this decision. Use Comment for follow-up notes.',
    busy: 'Another delivery is in progress. Wait for it to finish.',
    note_sent_only: 'GitLab published the note. Approval was skipped. Check the revision and account.',
    approval_uncertain: 'GitLab published the note. Check the approval in GitLab before taking further action.',
    delivery_uncertain: 'Delivery is unconfirmed. Check the original request. Automatic resending is blocked.',
  };

  function showPreview(view, plan) {
    const summary = element('div');
    summary.style.cssText = 'padding:12px;background:var(--crit-editor-bg);border-radius:var(--crit-r-md);overflow-wrap:anywhere';
    summary.append(element('strong', events[plan.event] + ' · ' + plan.target),
      element('div', '@' + plan.account), element('code', plan.head));
    if (plan.body) summary.append(element('pre', plan.body));
    for (const note of plan.inline) {
      const range = (note.start_line ? note.start_line + '–' : '') + note.line;
      summary.append(element('strong', note.path + ':' + range + (note.side === 'LEFT' ? ' (old)' : ' (new)')),
        element('pre', note.body));
    }
    for (const text of summary.querySelectorAll('pre')) {
      text.style.cssText = 'white-space:pre-wrap;overflow-wrap:anywhere;margin:10px 0;font:inherit';
    }
    view.replaceChildren(summary);
    if (plan.message_sent) view.append(element('p', 'Your overall message was sent earlier and will be omitted.'));
    if (plan.skipped) view.append(element('small', 'Excluded comments and replies · ' + plan.skipped));
    if (plan.provider === 'gitlab' && plan.event === 'approve' && plan.body) {
      view.append(element('p', 'GitLab publishes the note first. It stays public if approval fails.'));
    }
    if (plan.provider === 'gitlab' && plan.event === 'request-changes') {
      view.append(element('p', 'GitLab publishes all your drafts with this request. Keep drafts empty until it finishes.'));
    }
  }

  function mount({container, call}) {
    const open = button('Publish review');
    open.setAttribute('aria-haspopup', 'dialog');
    container.append(open);
    open.onclick = () => {
      const modal = dialog('Publish review', 'finish-error-dialog');
      modal.style.cssText = 'width:min(92vw,600px);font-size:14px';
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
        event.hidden = message.hidden = false;
        event.disabled = message.disabled = false;
        status.textContent = '';
        view.replaceChildren();
        actions.replaceChildren(cancel, preview);
      }
      async function perform(confirmation) {
        if (busy) return;
        busy = true;
        const sending = Boolean(confirmation);
        for (const control of [cancel, edit, preview, send, event, message]) control.disabled = true;
        status.textContent = sending ? 'Sending…' : 'Checking the latest revision…';
        try {
          const data = {event: event.value, message: message.value};
          if (sending) data.confirmation = confirmation;
          const result = await call(sending ? 'delivery.send' : 'delivery.preview', data);
          if (sending) {
            if (result?.sent !== true) throw new Error('delivery_uncertain');
            actions.replaceChildren(cancel);
            status.textContent = 'Review sent. Finish the local round separately.';
          } else {
            if (!result?.confirmation || result.event !== data.event) throw new Error('new_preview');
            showPreview(view, result);
            event.hidden = message.hidden = true;
            status.textContent = 'Check the account, revision and exact text before sending.';
            send.onclick = () => perform(result.confirmation);
            actions.replaceChildren(cancel, edit, send);
          }
        } catch (error) {
          reset();
          const code = error?.code || error?.message;
          status.textContent = errors[code] || (sending ? errors.delivery_uncertain : 'Could not prepare the review.');
          if (sending && (!errors[code] || ['delivery_uncertain', 'approval_uncertain'].includes(code))) {
            actions.replaceChildren(cancel);
          }
        } finally {
          busy = false;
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
        element('p', 'Only saved public comments and the message below can be sent. Replies and agent-only notes stay local.'),
        event, message, view, status, actions);
      modal.append(fields);
      reset();
      document.body.append(modal);
      modal.showModal();
    };
  }
  return Object.freeze({mount});
})();
