// Runs in the static Inbox before its first poll. Let updateViewer choose and
// focus the next eligible card, including a pinned or project-scoped review.
verdicts.commented = t('Commented', 'Прокомментировано');
if (window.demoResult) {
  const card = window.demoResult;
  current = {card, done:true, finishedAt:pollNumber};
  $('viewerTitle').textContent = card.title;
  $('directReview').hidden = $('viewerBody').hidden = $('nextReview').hidden = true;
  const result = $('continuation');
  result.hidden = false;
  const detail = card.sent ? window.demoReceipt(card.sent) :
    t('Saved in this tab. No agent was contacted.', 'Сохранено в этой вкладке. Агенту ничего не отправлено.');
  $('nextTitle').before(element('p', detail, 'demo-receipt'));
  if (card.asked) {
    passed.add(identity(card));
    result.querySelector('h2').textContent = t('Question saved', 'Вопрос сохранён');
  }
  viewer.showModal();
  startReturnTimer();
}
