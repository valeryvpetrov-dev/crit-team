// Only the two Markdown files bundled with this build are served here.
(function () {
  const article = document.querySelector('.plugin-doc article');
  const md = window.markdownit({ html: false }).disable('image');
  article.replaceChildren(window.DOMPurify.sanitize(md.render(article.textContent), { RETURN_DOM_FRAGMENT: true }));
  document.title = article.querySelector('h1').textContent + ' · Crit Team';
  if (!navigator.clipboard) return;
  for (const code of article.querySelectorAll('pre > code.language-sh')) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'btn btn-sm';
    button.textContent = 'Копировать';
    button.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(code.textContent.trimEnd());
        button.textContent = 'Скопировано';
      } catch {
        button.textContent = 'Скопируй вручную';
      }
    });
    code.before(button);
  }
})();
