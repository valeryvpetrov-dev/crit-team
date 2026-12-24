import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

function fixture() {
  const window = {};
  const code = readFileSync(new URL('../../plugins/review-shortcuts/plugin.js', import.meta.url), 'utf8');
  vm.runInNewContext(code, {window, document:{querySelector:() => null}});
  const extension = window.CritReviewShortcuts;
  const story = {
    pages:['first', 'second'], current:-1, seen:i => story.pages[i] === 'done',
    show:i => { story.current = i; }, marks:[], mark:async i => { story.marks.push(i); story.pages[i] = 'done'; },
  };
  const view = {canAct:() => true, story:() => story};
  const key = (key, extra = {}) => extension.handle({key, preventDefault() {}, ...extra}, view);
  return {view, story, key};
}

test('space is idempotent and shift-space moves to the first unread chapter', async () => {
  const {key, story} = fixture();
  key('ArrowRight');
  key(' ');
  key(' ');
  assert.equal(story.pages[0], 'done');
  key(' ', {shiftKey:true});
  await Promise.resolve();
  assert.equal(story.current, 1);
  assert.deepEqual(story.marks, [0]);
  key(' ', {shiftKey:true});
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(story.current, -1);
  assert.equal(key('ArrowRight', {target:{closest:() => true}}), false);
  assert.equal(key('ArrowRight', {ctrlKey:true}), false);
  assert.equal(key('ArrowLeft', {isComposing:true}), false);
});

test('one jump per replacement, skips collapsed files and retains deletions', () => {
  const {key, view} = fixture();
  const diff = {
    files:[{path:'skip', collapsed:true}, {path:'source'}], focus:null,
    hunks:() => [{Lines:[{Type:'del',OldNum:1}, {Type:'add',NewNum:2}, {Type:'ctx'}, {Type:'del',OldNum:3}]}],
    rows:() => [{side:'', line:2}, {side:'old', line:3}], select:target => { diff.focus = target; },
  };
  view.story = () => null;
  view.diff = () => diff;
  key('ArrowDown');
  assert.equal(diff.focus.path, 'source');
  assert.equal(diff.focus.line, 2);
  key('ArrowDown');
  assert.equal(diff.focus.line, 3);
  assert.equal(diff.focus.side, 'old');
  key('ArrowUp');
  assert.equal(diff.focus.line, 2);
});
