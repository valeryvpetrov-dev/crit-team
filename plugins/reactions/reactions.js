export function reaction(vocabulary, actions, comment, path, reply) {
  const labels = Object.entries(vocabulary);
  const target = reply || comment;
  if (!labels.length && !target.reaction) return;
  const select = window.crit.teamUI.element('select', null, 'settings-select crit-team-reaction');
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
