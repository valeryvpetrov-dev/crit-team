import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

const window = {crit:{}};
vm.runInNewContext(readFileSync(new URL('../../plugins/review-sequence/plugin.js', import.meta.url), 'utf8'), {window});
const {linked} = window.crit.reviewSequence;
const first = {id:'one', plugin:'sample', state:'assigned', head:'a'};
const second = {...first, id:'two', head:'b', parent_id:'one', parent_head:'a', has_stack:true};
const third = {...second, id:'three', head:'c', parent_id:'two', parent_head:'b'};

test('a pinned chain is independent of poll order and handles a live review', () => {
  const route = linked([third,first,second], {...second, id:'local', source_id:'two', state:'open'});
  assert.deepEqual(Array.from(route.path, c => c.id), ['one','two','three']);
  assert.equal(route.index, 1);
});

test('reject cycles, stale parents and matching IDs from unrelated sources', () => {
  for (const other of [{...first, plugin:'other'}, {...first, head:'new'}]) {
    assert.equal(linked([second,other],second).index, 0);
  }
  assert.equal(linked([{...second, head:'new'}], second), null);
  const loop = {...first, has_stack:true, parent_id:'two', parent_head:'b'};
  assert.equal(linked([second,loop],loop), null);
});

test('branching chains offer choices without treating siblings as a linear range', () => {
  const fork = {...second,id:'also', head:'d'};
  const route = linked([first,fork,second],first);
  assert.equal(route.path.length, 1);
  assert.equal(route.choices.length, 2);
});

test('an open single review replaces its hidden assignment only at the exact parent revision', () => {
  const local = {...first, id:'session', source_id:'one', state:'open', url:'http://127.0.0.1:8080/'};
  assert.equal(linked([second,local],second).path[0].id, local.id);
  for (const change of [{scope:'delta'}, {scope:'stack'}, {plugin:'another'}, {head:'stale'}, {url:''}]) {
    assert.equal(linked([second,{...local,...change}],second).index, 0);
  }
});
