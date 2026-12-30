'use strict';

window.CritReviewEditor = (() => {
  const working = new Set();

  // A shortcut and a button can hit the same action, even across a redraw.
  // Never queue a second write or retry an ambiguous network failure.
  async function run(key, button, perform, form) {
    if (working.has(key) || button?.disabled || form?.inert) return;
    working.add(key);
    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    if (button) {
      button.disabled = true;
      button.setAttribute('aria-busy', 'true');
      button.after(status);
    }
    if (form) form.inert = true;
    const timer = setTimeout(() => { status.textContent = 'Saving…'; }, 400);
    try {
      return await perform();
    } finally {
      clearTimeout(timer);
      working.delete(key);
      status.remove();
      if (button) {
        button.disabled = false;
        button.removeAttribute('aria-busy');
      }
      if (form) form.inert = false;
    }
  }

  // Crit owns autosave, debounce, expiry and restoration. Keep its default
  // namespace separate so disabling the plugin cannot import another round.
  function drafts(session, store) {
    // A round is never restored into a different round. Prune expired
    // entries across our own namespaces as the old one may never reopen.
    try {
      for (let i = localStorage.length - 1; i >= 0; --i) {
        const key = localStorage.key(i);
        if (!key?.startsWith('crit-editor-[')) continue;
        try {
          const saved = JSON.parse(localStorage.getItem(key))?.savedAt;
          if (Number.isFinite(saved) && Date.now() - saved > 86400000) localStorage.removeItem(key);
        } catch { /* Leave unrecognised records alone. */ }
      }
    } catch { /* The host warns when draft storage is unavailable. */ }
    const identity = session.session_key || [session.cwd, session.mode, session.branch,
      session.base_ref, session.mode === 'git' ? null : session.files?.map(file => file.path)];
    return store.scoped('crit-editor-' + JSON.stringify([identity, session.review_round]) + ':');
  }

  function canSwitch(forms, field, notify) {
    for (const form of forms) {
      const area = field(form.formKey);
      if (!(area?.value ?? form.draftBody ?? '').trim() && !working.has('comment:' + form.formKey)) continue;
      area?.focus();
      notify('Save or discard your draft before changing the view.');
      return false;
    }
    return true;
  }

  function ready({forms, field, replies, cachedReply, focus, recover, cancel, cancelReview, notify}) {
    if (working.size) {
      notify('Wait for the current save to finish.');
      return false;
    }
    for (const form of forms) {
      const area = field(form.formKey);
      const body = area?.value ?? form.draftBody ?? '';
      if (!body.trim()) continue;
      if (area?.getClientRects().length) focus(area);
      else recover(body, () => cancel(form));
      return false;
    }
    const general = document.querySelector('#reviewConversation .comment-form textarea');
    if (general?.value.trim()) {
      if (general.getClientRects().length) focus(general);
      else recover(general.value, cancelReview);
      return false;
    }
    for (const [id, draft] of replies) {
      if (draft.page || !draft.text.trim()) continue;
      const selector = '.comment-card[data-comment-id="' + CSS.escape(id) + '"] .reply-textarea';
      const area = document.querySelector(selector) || cachedReply?.(id);
      if (area?.getClientRects().length || (area?.isConnected && area.closest('.comment-card.collapsed'))) focus(area);
      else recover(draft.text, () => {
        if (area) area.value = '';
        replies.delete(id);
      });
      return false;
    }
    return true;
  }

  return {run, drafts, ready, canSwitch};
})();
