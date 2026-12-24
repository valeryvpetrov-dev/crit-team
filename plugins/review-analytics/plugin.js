/* The host enables this sampler for analytics, estimation, or both. */
(() => {
  'use strict';
  let running = false;
  function start() {
    if (running) return;
    running = true;
    let last = performance.now();
    let activeUntil = last + 60_000;
    let elapsed = 0;
    const lifetime = new AbortController();
    let focused = document.hasFocus() && !document.hidden;

    function sample(flush) {
      const now = performance.now();
      // Discard suspended intervals (sleep, frozen tabs and long scheduler gaps).
      if (focused && now - last <= 5_000) {
        elapsed += Math.max(0, Math.min(now, activeUntil) - last);
      }
      last = now;
      focused = document.hasFocus() && !document.hidden;
      if (elapsed < (flush ? 1_000 : 15_000)) return;
      const seconds = Math.min(30, Math.floor(elapsed / 1_000));
      elapsed -= seconds * 1_000;
      window.critExtension('activity', {seconds}).catch(() => {});
    }

    const resume = () => {
      sample(false);
      activeUntil = last + 60_000;
    };
    for (const event of ['pointerdown', 'keydown', 'wheel', 'touchmove', 'focus']) {
      window.addEventListener(event, resume, {passive: true, signal: lifetime.signal});
    }
    for (const event of ['blur', 'pagehide', 'visibilitychange']) {
      window.addEventListener(event, () => sample(true), {capture: true, signal: lifetime.signal});
    }
    const timer = window.setInterval(() => sample(false), 1_000);
    window.addEventListener('crit-team-finished', () => {
      running = false;
      lifetime.abort();
      window.clearInterval(timer);
      sample(true);
    }, {once: true});
  }
  window.addEventListener('crit-team-round-started', start);
  start();
})();
