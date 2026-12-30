'use strict';

// The plugin chooses bindings and groups contiguous edits. Crit retains
// ownership of rendering, scrolling virtual lists and storing viewed state.
window.CritReviewShortcuts = (() => {
  const regions = new WeakMap();
  let selected;

  function changes(hunks) {
    const rows = [];
    for (const hunk of hunks) {
      let run;
      for (const row of hunk.Lines || []) {
        if (row.Type !== 'add' && row.Type !== 'del') {
          run = null;
          continue;
        }
        if (!run) {
          run = {line:row.OldNum, side:'old'};
          rows.push(run);
        }
        if (row.Type === 'add' && run.side === 'old') Object.assign(run, {line:row.NewNum, side:''});
      }
    }
    return rows;
  }

  function register(container, hunks) {
    regions.set(container, changes(hunks || []).map(row => ({container, row})));
  }

  function chapterChange(view, direction) {
    const visible = document.querySelectorAll('#storyPane .crit-story-file-group[open] .pierre-story-diff');
    const targets = Array.from(visible).flatMap(container => regions.get(container) || []);
    if (!targets.length) return false;
    const i = targets.indexOf(selected);
    const next = i >= 0 ? targets[i + direction] : targets[direction > 0 ? 0 : targets.length - 1];
    if (!next) return true;
    if (selected) view.storyDiff(selected.container)?.setSelectedLines(null);
    selected = next;
    const {container, row} = next;
    view.mounted(() => {
      if (selected !== next || !container.isConnected) return true;
      const line = window.crit.pierreDOM.pierreLineElement(container, row.line, row.side);
      if (!line) return false;
      const side = row.side === 'old' ? 'deletions' : 'additions';
      view.storyDiff(container)?.setSelectedLines({start:row.line, end:row.line, side, endSide:side});
      line.scrollIntoView({block:'center', behavior:'instant'});
      return true;
    });
    return true;
  }

  async function diffChange(view, direction, diff) {
    const {focus, files, renderer} = diff;
    const at = focus ? files.findIndex(file => file.path === focus.path) : -1;
    const from = at < 0 ? (direction > 0 ? 0 : files.length - 1) : at;
    for (let i = from; i >= 0 && i < files.length; i += direction) {
      let file = files[i];
      if (file.collapsed || file.orphaned) continue;
      if (file.lazy) {
        const path = file.path;
        await renderer.ensureLoaded(path);
        const live = view.diff();
        if (!view.canAct() || view.story() || live?.renderer !== renderer || live.focus !== focus || live.files[i]?.path !== path) return;
        file = live.files[i];
      }
      if (file.lazy || file.collapsed) continue;
      const stops = changes(diff.hunks(file));
      if (direction < 0) stops.reverse();
      if (i === at) {
        const pos = new Map(diff.rows(file).map((row, n) => [row.side + ':' + row.line, n]));
        const current = pos.get(focus.side + ':' + focus.line);
        if (current !== undefined) {
          const index = stops.findIndex(row => (pos.get(row.side + ':' + row.line) - current) * direction > 0);
          if (index < 0) continue;
          stops.splice(0, index);
        }
      }
      if (stops.length) {
        diff.select({path:file.path, ...stops[0]});
        return;
      }
    }
  }

  function handle(event, view) {
    if (event.defaultPrevented || event.isComposing || event.altKey || event.metaKey ||
        event.ctrlKey || !view.canAct() || window.getSelection?.()?.isCollapsed === false ||
        document.querySelector('dialog[open], [aria-modal="true"].active') ||
        event.target?.closest?.('input, textarea, select, button, a[href], [contenteditable="true"], [role="textbox"]')) return false;
    const key = event.key;
    if (event.shiftKey && key !== ' ') return false;
    const story = view.story();
    if (key === 'ArrowDown' || key === 'ArrowUp') {
      const direction = key === 'ArrowDown' ? 1 : -1;
      if (story) {
        if (!chapterChange(view, direction)) return false;
      } else {
        const diff = view.diff();
        if (!diff) return false;
        diffChange(view, direction, diff).catch(() => console.warn('Could not load a changed block'));
      }
      event.preventDefault();
      return true;
    }
    if (!story || ![' ', 'ArrowLeft', 'ArrowRight'].includes(key)) return false;
    const {pages, current, show, mark, seen} = story;
    if (key === ' ' && current < 0 && !event.shiftKey) return false;
    event.preventDefault();
    if (key !== ' ') {
      const next = current + (key === 'ArrowRight' ? 1 : -1);
      show(next >= 0 && next < pages.length ? next : -1);
    } else if (!event.repeat) {
      const done = current < 0 || seen(current) ? Promise.resolve() : mark(current);
      if (event.shiftKey) done.then(() => {
        const live = view.story();
        if (view.canAct() && live?.pages === pages && live.current === current) show(pages.findIndex((_, i) => !seen(i)));
      });
    }
    return true;
  }
  return {register, handle};
})();
