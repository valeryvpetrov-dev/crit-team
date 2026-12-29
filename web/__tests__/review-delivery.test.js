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
    this.dataset = {};
    this.classList = {
      contains: name => this.className?.split(' ').includes(name) || false,
      toggle: (name, value) => {
        const classes = new Set((this.className || '').split(' '));
        if (value) classes.add(name);
        else classes.delete(name);
        this.className = [...classes].join(' ');
      },
    };
  }
  setAttribute(name, value) { this[name] = value; }
  append(...items) {
    for (const item of items) {
      if (!(item instanceof Element)) continue;
      item.remove();
      item.parent = this;
      this.children.push(item);
    }
  }
  prepend(item) { this.append(item); this.children.unshift(this.children.pop()); }
  remove() { if (this.parent) this.parent.children = this.parent.children.filter(c => c !== this); }
  replaceChildren(...items) { this.children = []; this.append(...items); }
  contains(item) { return this.children.includes(item); }
  closest(name) { return this.matches(name) ? this : this.parent?.closest(name); }
  matches(name) { return name.startsWith('.') ? this.classList.contains(name.slice(1)) : this.tag === name; }
  querySelector(name) { return this.querySelectorAll(name)[0]; }
  querySelectorAll(name) { return [...this.walk()].filter(el => el.matches(name)); }
  *walk(visible = false) {
    if (visible && this.hidden) return;
    yield this;
    for (const child of this.children) yield* child.walk(visible);
  }
  focus() {}
}

function fixture({own = false, beforeOpen = async () => true, provider = 'gitlab', deliver, stale = false} = {}) {
  const thread = {thread_id:'d'.repeat(40), url:'https://gitlab.example.org/demo/library/-/merge_requests/7#note_12',
    messages:[{author:'reviewer', body:'Check hours'}], resolvable:true};
  const body = new Element('body');
  const sidebar = new Element('aside');
  const container = new Element('span');
  const card = new Element('div');
  card.className = 'comment-card';
  const actions = new Element('div');
  card.append(actions);
  body.append(container, card, sidebar);
  const ctx = vm.createContext({window:{addEventListener() {}, matchMedia:() => new EventTarget()}, document:{
    getElementById:() => sidebar, createElement:tag => new Element(tag), querySelectorAll:q => body.querySelectorAll(q),
  }});
  for (const file of ['crit-icons.js', 'crit-team-ui.js', '../plugins/review-delivery/plugin.js']) {
    vm.runInContext(fs.readFileSync(path.resolve(__dirname, '..', file), 'utf8'), ctx);
  }
  const calls = [];
  const plugin = ctx.window.CritReviewDelivery.mount({container, own, provider, beforeOpen, panel(open) {
      sidebar.classList.toggle('comments-panel-hidden', !open);
    },
    call: async (operation, data) => {
      calls.push({operation, data:JSON.parse(JSON.stringify(data))});
      if (operation === 'delivery.send') return deliver ? deliver() : {sent:true};
      if (stale && data.edits.line) throw new Error('stale_edit');
      const text = data.edits.line || 'Original';
      return {event:data.event, provider, target:'demo/library !7', account:'reviewer', head:'a'.repeat(40),
        drafts:[{key:'line', label:'hours.go:2', body:text}], confirmation:'token' + calls.length,
        inline:[{path:'hours.go', line:2, body:text}],
        threads:data.threads[thread.thread_id] ? [{context:thread, ...data.threads[thread.thread_id]}] : []};
    }});
  plugin.attachThread(thread, card, actions);
  const find = label => [...body.walk(true)].find(el => el['aria-label'] === label) ||
    [...body.walk(true)].find(el => el.textContent === label);
  const fill = (el, text) => { el.value = text; el.oninput(); };
  return {body, sidebar, calls, plugin, find, fill, reply:card.querySelector('textarea'), thread};
}

test('Publication stays in the comments panel, checks restored drafts and preserves text across close', async () => {
  let clean = false;
  const {plugin, find, fill, body} = fixture({beforeOpen:async () => clean});
  const open = find('Review');
  assert.equal(open.disabled, true);
  plugin.ready();
  await open.onclick();
  assert.equal(find('Overall message'), undefined);
  clean = true;
  await open.onclick();
  find('Approve').onclick();
  fill(find('Overall message'), 'Check Sunday');
  find('Close review editor').onclick();
  assert.equal(find('Preview'), undefined);
  assert.equal(plugin.canLeave(), false);
  assert.equal(find('Overall message').value, 'Check Sunday');
  find('Discard draft').onclick();
  find('Discard all').onclick();
  assert.equal(plugin.canLeave(), true);
  assert.equal(body.querySelectorAll('dialog').length, 0);
  await open.onclick();
  assert.equal(find('Comment')['aria-pressed'], 'true');
});

test('GitLab publication invalidates edited previews and sends exactly the checked draft once', async () => {
  const {plugin, find, fill, reply, calls, thread} = fixture();
  plugin.ready();
  fill(reply, 'Checked');
  find('Resolve').onclick();
  await find('Review').onclick();
  assert.equal(find('Send review'), undefined);
  await find('Preview').onclick();
  assert.ok(find('Resolve this discussion'));
  assert.ok(find('Checked'));
  assert.ok(find('Original'));
  find('Back to editing').onclick();
  assert.equal(find('Send review'), undefined);
  fill(find('hours.go:2'), 'Edited');
  await find('Preview').onclick();
  assert.ok(find('Edited'));
  assert.equal(find('Original'), undefined);
  const stale = find('Send review');
  fill(reply, 'Updated');
  assert.equal(find('Send review'), undefined);
  await stale.onclick();
  await find('Preview').onclick();
  const confirm = find('Send review');
  await Promise.all([confirm.onclick(), confirm.onclick()]);
  assert.deepEqual(calls.map(c => c.operation), ['delivery.preview', 'delivery.preview', 'delivery.preview', 'delivery.send']);
  assert.deepEqual(calls[3].data, {...calls[2].data, confirmation:'token3'});
  assert.equal(calls[3].data.edits.line, 'Edited');
  assert.deepEqual(calls[3].data.threads[thread.thread_id], {reply:'Updated', resolve:true});
  assert.equal(find('Send review'), undefined);
  assert.equal(plugin.canLeave(), true);
});

for (const resolve of [false,true]) {
  test('Only the selected discussion action is sent: ' + (resolve ? 'resolve' : 'reply'), async () => {
    const {plugin, find, fill, reply, calls, thread} = fixture();
    plugin.ready();
    if (resolve) find('Resolve').onclick();
    else fill(reply, 'Checked');
    await find('Review').onclick();
    await find('Preview').onclick();
    await find('Send review').onclick();
    const expected = {[thread.thread_id]:{reply:resolve ? '' : 'Checked', resolve}};
    assert.deepEqual(calls.map(c => c.data.threads), [expected, expected]);
  });
}

test('Own reviews only allow Comment, GitHub does not expose GitLab thread actions', async () => {
  const {plugin, find, reply} = fixture({own:true, provider:'github'});
  plugin.ready();
  await find('Review').onclick();
  assert.ok(find('Comment on GitHub'));
  assert.equal(find('Review decision'), undefined);
  assert.equal(find('Approve'), undefined);
  assert.equal(find('Request Changes'), undefined);
  assert.equal(find('Resolve'), undefined);
  assert.equal(reply, undefined);
});

test('An ambiguous response removes send and retains the message', async () => {
  const {plugin, find, fill} = fixture({deliver:() => ({sent:false})});
  plugin.ready();
  await find('Review').onclick();
  fill(find('Overall message'), 'Check Sunday');
  await find('Preview').onclick();
  await find('Send review').onclick();
  assert.equal(find('Send review'), undefined);
  assert.equal(find('Preview'), undefined);
  assert.equal(find('Overall message').value, 'Check Sunday');
});

test('One header action opens the decision picker with Comment selected', async () => {
  const {plugin, find, calls, fill} = fixture();
  plugin.ready();
  assert.equal(find('Approve'), undefined);
  assert.equal(find('Request Changes'), undefined);
  await find('Review').onclick();
  assert.equal(find('Comment')['aria-pressed'], 'true');
  find('Approve').onclick();
  assert.equal(find('Approve')['aria-pressed'], 'true');
  assert.equal(calls.length, 0);
  await find('Preview').onclick();
  assert.equal(find('Review decision'), undefined);
  assert.ok(find('Approve on GitLab'));
  assert.equal(calls[0].data.event, 'approve');
  find('Back to editing').onclick();
  find('Request Changes').onclick();
  fill(find('Overall message'), 'Please cover the boundary.');
  assert.equal(find('Send review'), undefined);
  await find('Preview').onclick();
  assert.equal(calls[1].data.event, 'request-changes');
  assert.equal(calls[1].data.message, 'Please cover the boundary.');
});

test('Resetting stale publication edits keeps independent replies and the overall message', async () => {
  const {plugin, find, calls, fill, reply, thread} = fixture({stale:true});
  plugin.ready();
  fill(reply, 'Reply');
  find('Resolve').onclick();
  await find('Review').onclick();
  fill(find('Overall message'), 'Summary');
  await find('Preview').onclick();
  find('Back to editing').onclick();
  fill(find('hours.go:2'), 'Changed');
  await find('Preview').onclick();
  assert.equal(find('Send review'), undefined);
  find('Reset comment edits').onclick();
  await find('Preview').onclick();
  assert.deepEqual(calls[2].data.edits, {});
  assert.equal(calls[2].data.message, 'Summary');
  assert.deepEqual(calls[2].data.threads[thread.thread_id], {reply:'Reply', resolve:true});
  assert.ok(find('Send review'));
});

test('Discard also clears detached replies before a recycled card can resolve the thread', async () => {
  const {plugin, find, fill, reply, body, calls, thread} = fixture();
  plugin.ready();
  fill(reply, 'Discarded');
  const card = reply.closest('.comment-card');
  card.remove();
  await find('Review').onclick();
  find('Discard draft').onclick();
  find('Discard all').onclick();
  body.append(card);
  assert.equal(reply.value, '');
  find('Resolve').onclick();
  await find('Review').onclick();
  await find('Preview').onclick();
  assert.deepEqual(calls[0].data.threads[thread.thread_id], {reply:'', resolve:true});
});

test('Switching panels during a send cannot hide a partial delivery warning', async () => {
  let fail;
  const {plugin, find, sidebar} = fixture({deliver:() => new Promise((_, reject) => { fail = reject; })});
  plugin.ready();
  await find('Review').onclick();
  await find('Preview').onclick();
  const sending = find('Send review').onclick();
  plugin.showComments();
  sidebar.classList.toggle('comments-panel-hidden', true);
  plugin.panelClosed();
  fail(new Error('partial_delivery'));
  await sending;
  assert.equal(sidebar.classList.contains('comments-panel-hidden'), false);
  assert.ok(find('GitLab published part of the review. Check the MR before preparing the remaining changes.'));
  assert.equal(find('Send review'), undefined);
});

test('Preview releases both controls even when Pierre detaches the card before the response', async () => {
  const {plugin, find, reply, body} = fixture();
  plugin.ready();
  await find('Review').onclick();
  const resolve = find('Resolve');
  const card = reply.closest('.comment-card');
  const checking = find('Preview').onclick();
  assert.equal(reply.parent.inert, true);
  assert.equal(resolve.inert, true);
  card.remove();
  await checking;
  body.append(card);
  find('Back to editing').onclick();
  assert.equal(reply.parent.inert, false);
  assert.equal(resolve.inert, false);
});

test('Forgejo previews a linked reply and requires a separate send action', async () => {
  const {plugin, find, fill, reply, calls, thread} = fixture({provider:'forgejo'});
  plugin.ready();
  assert.ok(reply.placeholder.includes('Forgejo'));
  assert.equal(find('Resolve'), undefined);
  fill(reply, 'Add a boundary example.');
  await find('Review').onclick();
  await find('Preview').onclick();
  assert.ok(find('Linked reply in review body'));
  assert.ok(find('Add a boundary example.'));
  assert.deepEqual(calls.map(call => call.operation), ['delivery.preview']);
  await find('Send review').onclick();
  assert.deepEqual(calls[1].data.threads[thread.thread_id], {reply:'Add a boundary example.', resolve:false});
  assert.equal(calls[1].data.confirmation, 'token1');
});
