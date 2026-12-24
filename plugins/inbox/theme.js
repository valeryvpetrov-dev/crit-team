// Apply the same palette as Crit before first paint. Re-read shared preferences
// when another tab changes them, without overwriting any review settings.
(function () {
  function sync() {
    window.crit.themePalette.applySaved();
    let width;
    try {
      const match = document.cookie.match(/(?:^|;\s*)crit-settings=([^;]*)/);
      if (match) width = JSON.parse(decodeURIComponent(match[1]))?.width;
    } catch { /* Invalid preferences fall back to Crit's standard width. */ }
    document.documentElement.dataset.width = ['compact', 'wide'].includes(width) ? width : 'default';
  }
  sync();
  window.addEventListener('focus', sync);
  window.addEventListener('pageshow', sync);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) sync(); });
})();
