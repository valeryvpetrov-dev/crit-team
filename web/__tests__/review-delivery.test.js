'use strict';

const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

class Element extends EventTarget {
  constructor(tag) {
    super();
    this.tag = tag;
    this.value = '';
    this.children = [];
    this.style = {};
  }
  setAttribute(name, value) { this[name] = value; }
  append(...items) { this.children.push(...items); }
  prepend(...items) { this.children.unshift(...items); }
  replaceChildren(...items) { this.children = items; }
  contains(item) { return this.children.includes(item); }
  querySelectorAll(tag) { return [...this.visible()].filter(el => el.tag === tag); }
  *visible() {
    if (this.hidden) return;
    yield this;
    for (const child of this.children) if (child instanceof Element) yield* child.visible();
  }
  showModal() {}
  focus() {}
}

test('GitLab publication requires a new preview after an edit and shows the chosen discussion', async () => {
  const thread = {thread_id:'d'.repeat(40), url:'https://gitlab.example.org/demo/library/-/merge_requests/7#note_12',
    messages:[{author:'reviewer', body:'Check hours'}], resolvable:true};
  const body = new Element('body');
  const ctx = vm.createContext({window:{}, document:{body, createElement:tag => new Element(tag)},
    fetch:async () => ({json:async () => [thread]})});
  for (const file of ['crit-team-ui.js', '../plugins/review-delivery/plugin.js']) {
    vm.runInContext(fs.readFileSync(path.resolve(__dirname, '..', file), 'utf8'), ctx);
  }
  const calls = [];
  ctx.window.CritReviewDelivery.mount({container:body, call:async (operation, data) => {
    calls.push({operation, data});
    if (operation === 'delivery.send') return {sent:true};
    const text = data.edits.line || 'Original';
    return {event:'comment', provider:'gitlab', target:'demo/library !7', account:'reviewer', head:'a'.repeat(40),
      drafts:[{key:'line', label:'hours.go:2', body:text}], confirmation:'token' + calls.length,
      inline:[{path:'hours.go', line:2, body:text}], threads:[{context:thread, ...data.threads[thread.thread_id]}]};
  }});
  const find = label => [...body.visible()].find(el => el.textContent === label || el.placeholder === label);
  find('Publish review').onclick();
  await new Promise(resolve => setImmediate(resolve));
  body.querySelectorAll('select')[0].value = 'comment';
  find('Reply to Discussion · note_12').value = 'Checked';
  body.querySelectorAll('input')[0].checked = true;
  assert.equal(find('Confirm and send'), undefined);
  await find('Preview').onclick();
  assert.ok(find('Resolve this discussion'));
  assert.ok(find('Checked'));
  assert.ok(find('Original'));
  find('Edit').onclick();
  assert.equal(find('Confirm and send'), undefined);
  const field = body.querySelectorAll('textarea').find(el => el.placeholder === 'hours.go:2');
  field.value = 'Edited';
  field.oninput();
  await find('Preview').onclick();
  assert.ok(find('Edited'));
  assert.equal(find('Original'), undefined);
  await find('Confirm and send').onclick();
  assert.deepEqual(calls.map(c => c.operation), ['delivery.preview', 'delivery.preview', 'delivery.send']);
  assert.equal(calls[2].data.confirmation, 'token2');
  assert.equal(calls[2].data.edits.line, 'Edited');
  assert.equal(calls[2].data.threads[thread.thread_id].resolve, true);
  assert.equal(find('Confirm and send'), undefined);
});

for (const resolve of [false,true]) {
  test('GitLab sends only the selected discussion action: ' + (resolve ? 'resolve' : 'reply'), async () => {
    const thread = {thread_id:'d'.repeat(40), url:'https://gitlab.example.org/demo/library/-/merge_requests/7#note_12',
      messages:[{author:'reviewer', body:'Check hours'}], resolvable:true};
    const body = new Element('body');
    const ctx = vm.createContext({window:{}, document:{body, createElement:tag => new Element(tag)},
      fetch:async () => ({json:async () => [thread]})});
    for (const file of ['crit-team-ui.js', '../plugins/review-delivery/plugin.js']) {
      vm.runInContext(fs.readFileSync(path.resolve(__dirname, '..', file), 'utf8'), ctx);
    }
    const calls = [];
    ctx.window.CritReviewDelivery.mount({container:body, call:async (op, data) => {
      calls.push([op, JSON.parse(JSON.stringify(data.threads))]);
      if (op === 'delivery.send') return {sent:true};
      return {event:'comment', provider:'gitlab', target:'demo/library !7', account:'reviewer', head:'a'.repeat(40),
        inline:[], confirmation:'token', threads:[{context:thread, ...data.threads[thread.thread_id]}]};
    }});
    const find = label => [...body.visible()].find(el => el.textContent === label || el.placeholder === label);
    find('Publish review').onclick();
    await new Promise(setImmediate);
    body.querySelectorAll('select')[0].value = 'comment';
    const reply = resolve ? '' : 'Checked';
    find('Reply to Discussion · note_12').value = reply;
    body.querySelectorAll('input')[0].checked = resolve;
    await find('Preview').onclick();
    await find('Confirm and send').onclick();
    const expected = {[thread.thread_id]:{reply,resolve}};
    assert.deepEqual(calls, [['delivery.preview',expected], ['delivery.send',expected]]);
  });
}

test('pending drafts block opening the delivery editor before collecting a reply', async () => {
  const body = new Element('body');
  const ctx = vm.createContext({window:{}, document:{body, createElement:tag => new Element(tag)},
    fetch:async () => ({json:async () => []})});
  for (const file of ['crit-team-ui.js', '../plugins/review-delivery/plugin.js']) {
    vm.runInContext(fs.readFileSync(path.resolve(__dirname, '..', file), 'utf8'), ctx);
  }
  let clean = false;
  ctx.window.CritReviewDelivery.mount({container:body,beforeOpen:async()=>clean});
  const open = body.children[0];
  await open.onclick();
  assert.equal(body.querySelectorAll('dialog').length,0);
  assert.equal(open.disabled,false);
  clean = true;
  await open.onclick();
  assert.equal(body.querySelectorAll('dialog').length,1);
});
