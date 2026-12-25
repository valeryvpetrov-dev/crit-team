/* Resolve direct, revision-pinned edges within a single source. A fork in
 * the graph requires a choice. Never invent an order from MR numbers. */
(() => {
  'use strict';
  function linked(cards, current) {
    if (!current.plugin) return null;
    const rows = new Map(cards.filter(c => c.state === 'assigned' && c.plugin === current.plugin).map(c => [c.id, c]));
    const id = current.source_id || current.id;
    const live = rows.get(id);
    if (live && live.head !== current.head) return null;
    const here = live || current;
    const path = [here];
    const seen = new Set([id]);
    const children = parent => [...rows.values()].filter(c => c.parent_id === (parent.source_id || parent.id) &&
      c.parent_head === parent.head && c.has_stack);
    let node = here;
    while (node.parent_id) {
      // Listing suppresses the assigned duplicate of an open single review.
      const parent = rows.get(node.parent_id) || cards.find(c => c.state === 'open' &&
        c.plugin === current.plugin && c.source_id === node.parent_id && c.head === node.parent_head &&
        (!c.scope || c.scope === 'layer') && c.url);
      if (!parent || parent.head !== node.parent_head) break;
      const parentID = parent.source_id || parent.id;
      if (seen.has(parentID)) return null;
      path.unshift(parent);
      seen.add(parentID);
      node = parent;
    }
    const index = path.length - 1;
    let choices = children(here);
    while (choices.length === 1) {
      const child = choices[0];
      if (seen.has(child.id)) return null;
      path.push(child);
      seen.add(child.id);
      choices = children(child);
    }
    if (choices.some(c => seen.has(c.id))) return null;
    return {path, index, choices, live};
  }

  function controls(host, route, scope, select, t) {
    const {path, index, choices, live} = route;
    const ui = window.crit.teamUI;
    function action(label, title, enabled, run) {
      const button = ui.button(label);
      button.title = title;
      button.setAttribute('aria-label', title);
      button.disabled = !enabled;
      button.onclick = run;
      host.append(button);
      return button;
    }
    if (path.length > 1 || choices.length) {
      const prev = path[index - 1];
      const next = path[index + 1];
      action('←', prev?.title || t('Previous step', 'Предыдущий шаг'), !!prev, () => select(prev, 'layer'));
      host.append(ui.badge((index + 1) + ' / ' + path.length));
      action('→', next?.title || t('Next step', 'Следующий шаг'), !!next, () => select(next, 'layer'));
      if (index === path.length - 1) {
        for (const child of choices) action(child.title, child.title, true, () => select(child, 'layer'));
      }
    }
    if (!live || (!live.has_stack && !live.has_delta && scope === 'layer')) return;
    for (const [value, label, available] of [
      ['layer', t('Single change', 'Отдельное ревью'), true],
      ['stack', t('Full stack', 'Вся цепочка'), live.has_stack],
      ['delta', t('Since review', 'С прошлого ревью'), live.has_delta],
    ]) {
      if (!available && value !== scope) continue;
      const button = action(label, label, value !== scope, () => select(live, value));
      button.setAttribute('aria-pressed', String(value === scope));
    }
  }

  window.crit.reviewSequence = {linked, controls};
})();
