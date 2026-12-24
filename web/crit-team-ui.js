'use strict';

// Shared by the review shell and Inbox. Only the host chooses tags, classes
// and actions. Plugin strings are text, including when they look like markup.
window.crit = window.crit || {};
window.crit.teamUI = (() => {
  function element(tag, text, className) {
    const node = document.createElement(tag);
    if (text != null) node.textContent = text;
    if (className) node.className = className;
    return node;
  }

  function button(label, classes = 'btn btn-sm') {
    const node = element('button', label, classes);
    node.type = 'button';
    return node;
  }

  function badge(count) {
    return element('span', count, 'comments-panel-count-badge');
  }

  function divider(title, count) {
    const heading = element('h3', title, 'crit-story-divider');
    if (count != null) heading.append(badge(count));
    return heading;
  }

  function dialog(label, classes) {
    const modal = element('dialog', null, 'crit-team-dialog ' + classes);
    modal.setAttribute('aria-label', label);
    modal.addEventListener('keydown', event => event.stopPropagation());
    modal.addEventListener('close', () => modal.remove(), {once: true});
    return modal;
  }

  function confirmAction(title, description, label, destructive = false) {
    const modal = dialog(title, 'confirm-dialog');
    const actions = element('div', null, 'confirm-actions-row');
    const cancel = button('Cancel', 'btn');
    const accept = button(label, destructive ? 'btn btn-danger' : 'btn btn-primary');
    cancel.autofocus = true;
    cancel.addEventListener('click', () => modal.close());
    accept.addEventListener('click', () => modal.close('accept'));
    actions.append(cancel, accept);
    modal.append(element('h3', title), element('p', description), actions);
    document.body.append(modal);
    return new Promise(resolve => {
      modal.addEventListener('close', () => resolve(modal.returnValue === 'accept'), {once: true});
      modal.showModal();
    });
  }

  return Object.freeze({element, button, badge, divider, dialog, confirmAction});
})();
