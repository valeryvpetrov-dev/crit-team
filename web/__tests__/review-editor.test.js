'use strict';

const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = name => fs.readFileSync(path.resolve(__dirname, '..', name), 'utf8');
const app = source('app.js');
function hostFunction(name) {
  const match = app.match(new RegExp('^  (?:async )?function ' + name + '\\([^]*?^  }', 'm'));
  assert.ok(match, name);
  return match[0];
}

function setup() {
  const storage = new Map();
  const calls = [];
  class Element extends EventTarget {
    attrs = new Map();
    value = '';
    children = [];
    dataset = {};
    setAttribute(k, v) { this.attrs.set(k,v); }
    removeAttribute(k) { this.attrs.delete(k); }
    appendChild(el) { this.children.push(el); }
    after(el) { this.status = el; }
    remove() { this.removed = true; }
    getClientRects() { return [{}]; }
  }
  const noop = () => {};
  const ctx = vm.createContext({
    uiText: en => en,
    window:{crit:{}}, document:{createElement:() => new Element(), querySelector:() => null},
    localStorage:{
      setItem:(k,v) => storage.set(k,v), getItem:k => storage.get(k), removeItem:k => storage.delete(k),
      get length() { return storage.size; }, key:i => [...storage.keys()][i],
    },
    setTimeout, clearTimeout, console:{error:noop}, CSS:{escape:String},
    session:{session_key:'blue',review_round:1}, activeForms:[], files:[{path:'demo.md',comments:[]}],
    getFileByPath:p => ctx.files.find(f => f.path === p), renderFileByPath:noop,
    showMiniToast:msg => calls.push(msg), attachImageUploads:noop, attachFilePicker:noop,
    attachTemplateUI:noop, agentEnabled:false, enc:encodeURIComponent, reviewComments:[],
    fetch:async url => { calls.push(url); return {ok:false,status:503}; },
  });
  for (const script of ['crit-draft.js','../plugins/review-editor/plugin.js','crit-team.js']) {
    ctx.window.crit.teamUI = {};
    vm.runInContext(source(script), ctx);
  }
  vm.runInContext(['formKey','addForm','saveDraft','clearDraft','restoreDrafts','selectDraftStore',
    'editorAction','bindSubmitCancelKeys','createCommentFormUI','deleteComment','resolveAllAndFinish']
    .map(hostFunction).join('\n') + '\nlet draftMod; selectDraftStore();', ctx);
  return {ctx, editor:ctx.window.CritReviewEditor, storage, calls, Element};
}

test('file edits survive reloads in one review only and disappear on discard', () => {
  const {ctx,storage,calls} = setup();
  const form = {filePath:'demo.md',editingId:'c',startLine:2,endLine:2};
  ctx.files[0].comments.push({id:'c',body:'original'});
  ctx.addForm(form);
  ctx.saveDraft('changed',form);
  ctx.activeForms = [];
  for (const [key, round] of [['blue',2],['green',1],['blue',1]]) {
    ctx.session = {session_key:key,review_round:round};
    ctx.selectDraftStore();
    ctx.restoreDrafts();
    assert.equal(ctx.activeForms.length, key === 'blue' && round === 1 ? 1 : 0);
  }
  const restored = ctx.activeForms[0];
  const wrapper = ctx.createCommentFormUI({formObj:restored,initialBody:'original'});
  assert.equal(wrapper.children[0].children[1].value, 'changed');
  assert.equal(storage.size,1);
  ctx.clearDraft(restored);
  assert.equal(storage.size,0);
  assert.deepEqual(calls,['Draft restored']);
});

test('one explicit submit across click and shortcut, busy feedback and retry after failure', async () => {
  const {ctx,calls} = setup();
  let release;
  const wrapper = ctx.createCommentFormUI({formObj:{formKey:'review:new'},onSubmit:body => {
    calls.push(body);
    return new Promise(resolve => { release = resolve; });
  }});
  const form = wrapper.children[0];
  const [,area,actions] = form.children;
  const button = actions.children[1];
  area.value = 'local';
  area.dispatchEvent(new Event('input'));
  assert.deepEqual(calls,[]);
  button.dispatchEvent(new Event('click'));
  area.dispatchEvent(Object.assign(new Event('keydown'), {key:'Enter',metaKey:true}));
  const redraw = ctx.createCommentFormUI({formObj:{formKey:'review:new'},onSubmit:() => calls.push('duplicate')});
  redraw.children[0].children[2].children[1].dispatchEvent(new Event('click'));
  assert.deepEqual(calls,['local']);
  assert.equal(button.attrs.get('aria-busy'),'true');
  assert.equal(form.inert,true);
  await new Promise(resolve => setTimeout(resolve,450));
  assert.equal(button.status.textContent,'Saving…');
  release(null);
  await new Promise(setImmediate);
  assert.equal(button.status.removed,true);
  assert.equal(button.disabled,false);
  assert.equal(form.inert,false);
  assert.equal(area.value,'local');
  button.dispatchEvent(new Event('click'));
  assert.deepEqual(calls,['local','local']);
  release({});
});

test('replies can be recovered or discarded without posting and do not bypass delivery', async () => {
  const {ctx,editor,calls} = setup();
  const replies = new Map([['thread',{text:'draft'}]]);
  let discard;
  const state = {forms:[],replies,recover:(body,remove) => {assert.equal(body,'draft');discard=remove;}};
  assert.equal(editor.ready(state),false);
  assert.deepEqual(calls,[]);
  discard();
  assert.equal(editor.ready(state),true);
  assert.equal(replies.size,0);
});

test('delivery preview and send are both gated while a save is pending or a draft exists', async () => {
  const {ctx,editor,calls,Element} = setup();
  const state = {forms:[],replies:new Map(),notify:()=>{},focus:()=>{}};
  // Exercise the real team bridge without loading extension modules or opening a tab.
  ctx.fetch = async url => {
    calls.push(url);
    return {ok:true,json:async () => ({})};
  };
  ctx.document.getElementById = () => new Element();
  ctx.window.parent = ctx.window;
  await ctx.window.crit.team.init({canAct:()=>true,editorReady:()=>editor.ready(state)});
  calls.length = 0;
  let release;
  const job = editor.run('reply:x',new Element(),()=>new Promise(resolve => {release=resolve;}));
  await assert.rejects(ctx.window.critExtension('delivery.preview',{}),/Review pending/);
  release();
  await job;
  const field = new Element();
  field.value = 'draft';
  ctx.document.querySelector = () => field;
  await assert.rejects(ctx.window.critExtension('delivery.send',{}),/Review pending/);
  assert.deepEqual(calls,[]);
  field.value = '';
  await ctx.window.critExtension('delivery.preview',{});
  assert.deepEqual(calls,['/api/team/delivery/delivery.preview']);
});

test('failed deletion keeps the thread, failed resolve does not finish the review', async () => {
  const {ctx,calls} = setup();
  ctx.files[0].comments.push({id:'note'});
  ctx.doFinishReview = () => assert.fail('unexpected finish');
  await ctx.deleteComment('note','demo.md');
  assert.equal(ctx.files[0].comments.length,1);
  assert.ok(calls.includes('Failed to delete comment'));
  await ctx.resolveAllAndFinish();
  assert.ok(calls.includes('Could not resolve all comments. Review left open.'));
});

test('when disabled the editor still uses the original Crit store', () => {
  const {ctx,storage} = setup();
  delete ctx.window.CritReviewEditor;
  vm.runInContext('draftMod = window.crit.draft;',ctx);
  ctx.selectDraftStore();
  const form = {filePath:'demo.md',startLine:1,endLine:1};
  ctx.addForm(form);
  ctx.saveDraft('plain',form);
  assert.ok(storage.has('crit-draft-' + form.formKey));
  ctx.clearDraft(form);
  assert.equal(storage.size,0);
});

test('rejecting a write restores the controls without automatic retries', async () => {
  const {editor,Element,calls} = setup();
  const button = new Element();
  await assert.rejects(editor.run('delete:x',button,async () => {
    calls.push('failed');
    throw new Error('offline');
  }),/offline/);
  assert.equal(button.disabled,false);
  assert.equal(button.attrs.has('aria-busy'),false);
  assert.deepEqual(calls,['failed']);
  await editor.run('delete:x',button,() => calls.push('again'));
  assert.deepEqual(calls,['failed','again']);
});

test('switching rounds expires old editor drafts without touching unrelated data', () => {
  const {ctx, storage} = setup();
  const old = {filePath:'demo.md',startLine:1,endLine:1};
  ctx.addForm(old);
  ctx.saveDraft('old',old);
  const [key] = storage.keys();
  storage.set(key,JSON.stringify({savedAt:Date.now()-86401000}));
  storage.set('crit-draft-example','unrelated');
  ctx.session.review_round++;
  ctx.selectDraftStore();
  assert.deepEqual([...storage.keys()],['crit-draft-example']);
});

test('a collapsed thread opens for editing, and discarding a hidden reply clears its field', () => {
  const {ctx, editor, Element} = setup();
  const replies = new Map([['thread',{text:'reply'}]]);
  const area = new Element();
  area.value = 'reply';
  let collapsed = true;
  area.isConnected = true;
  area.closest = () => collapsed;
  area.getClientRects = () => [];
  ctx.document.querySelector = s => s.endsWith('.reply-textarea') ? area : null;
  let focused;
  const state = {forms:[],replies,focus:el => { focused=el; },recover:(_,discard)=>discard()};
  assert.equal(editor.ready(state),false);
  assert.equal(focused,area);
  assert.equal(replies.size,1);
  collapsed = false;
  assert.equal(editor.ready(state),false);
  assert.equal(area.value,'');
  assert.equal(replies.size,0);
});

test('a filtered draft survives reload, blocks Finish and publication, then remounts on All', async () => {
  const {ctx, editor, Element, calls} = setup();
  const form = {filePath:'demo.md',startLine:2,endLine:2};
  ctx.addForm(form);
  ctx.saveDraft('check Sunday',form);
  ctx.activeForms = [];
  const file = ctx.files.pop();
  ctx.restoreDrafts();
  assert.equal(ctx.activeForms.length,1);
  let recovered;
  assert.equal(editor.ready({forms:ctx.activeForms,field:()=>null,recover:text=>{recovered=text;}}),false);
  assert.equal(recovered,'check Sunday');
  ctx.files.push(file);
  const area = ctx.createCommentFormUI({formObj:ctx.activeForms[0]}).children[0].children[1];
  assert.equal(area.value,'check Sunday');
  let focused = 0;
  Object.assign(ctx,{
    formTextarea:()=>area, activeReplyForms:new Map(), cancelComment:()=>{}, cancelReviewCommentForm:()=>{},
    CustomEvent:Event, finishDedup:{},
  });
  area.focus = () => { focused++; };
  area.closest = () => null;
  ctx.window.dispatchEvent = () => {};
  ctx.window.crit.shared = {runFinishReview:()=>calls.push('finish')};
  ctx.window.parent = ctx.window;
  ctx.document.getElementById = () => new Element();
  ctx.fetch = async url => { calls.push(url); return {ok:true,json:async()=>({})}; };
  const init = app.slice(app.indexOf('await window.crit.team.init({'));
  const bridge = init.slice(init.indexOf('editorReady:'),init.indexOf('editing:'));
  await ctx.window.crit.team.init(vm.runInContext('({canAct:()=>true,' + bridge + '})',ctx));
  calls.length = 0;
  vm.runInContext(hostFunction('doFinishReview'),ctx);
  await ctx.doFinishReview();
  await assert.rejects(ctx.window.critExtension('delivery.preview',{}),/Review pending/);
  assert.equal(focused,2);
  assert.deepEqual(calls,[]);
  ctx.activeForms = [];
  await ctx.doFinishReview();
  assert.deepEqual(calls,['finish']);
});

test('both view switches keep an unfinished file comment until an explicit decision', () => {
  const {ctx,calls} = setup();
  const model = {filePath:'demo.md', scope:'file', draftBody:'keep me'};
  ctx.addForm(model);
  ctx.formTextarea = () => null;
  ctx.pierreView = null;
  vm.runInContext(['getFormsForFile','removeForm','prepareViewSwitch'].map(hostFunction).join('\n'),ctx);
  assert.equal(app.split('if (!prepareViewSwitch(file.path)) return;').length-1,2);
  assert.equal(ctx.prepareViewSwitch(model.filePath),false);
  assert.equal(ctx.activeForms[0],model);
  assert.match(calls[0],/Save or discard/);
  model.draftBody = '';
  assert.equal(ctx.prepareViewSwitch(model.filePath),true);
  assert.equal(ctx.activeForms.length,0);
});

test('discard clears the virtualized reply and Edit remounts detached controls', () => {
  const {ctx,editor,Element} = setup();
  const area = new Element();
  area.value = 'draft';
  area.getClientRects = () => [];
  const replies = new Map([['note',{text:'draft'}]]);
  assert.equal(editor.ready({forms:[],replies,cachedReply:id=>id === 'note' ? area : null,
    recover:(text,discard)=>discard()}),false);
  assert.equal(area.value,'');
  assert.equal(replies.size,0);

  const actions = new Element();
  area.value = 'unsaved edit';
  let focused = false;
  area.focus = () => { focused = true; };
  ctx.storyReplyEdits = new Map([['reply',{field:area,actions}]]);
  vm.runInContext(hostFunction('editReply'),ctx);
  const card = new Element();
  card.querySelector = () => ({replaceWith:field=>card.appendChild(field)});
  ctx.editReply('note','reply','',card);
  assert.deepEqual(card.children,[area,actions]);
  assert.equal(area.value,'unsaved edit');
  assert.ok(focused);
});

test('discarding a detached reply edit restores the original body and removes Save', async () => {
  const {ctx,Element} = setup();
  delete ctx.window.CritReviewEditor;
  const reply = new Element();
  const body = new Element();
  body.textContent = 'Original';
  let current = body;
  body.replaceWith = node => { current=node; };
  reply.querySelector = () => body;
  reply.closest = () => null;
  Element.prototype.focus = () => {};
  Element.prototype.select = () => {};
  Element.prototype.replaceWith = node => { current=node; };
  const edits = new Map();
  ctx.storyReplyEdits = edits;
  ctx.refreshAfterReplyChange = () => {};
  vm.runInContext(hostFunction('editReply'),ctx);
  ctx.editReply('thread','reply','file',reply);
  const edit = edits.get('reply');
  edit.field.value = 'Unsaved';
  assert.equal(current,edit.field);
  let discard;
  ctx.window.crit.teamUI = {
    element:()=>new Element(),

    button:()=>{ discard=new Element(); return discard; },
  };
  Element.prototype.append = function(...children) { this.children.push(...children); };
  Element.prototype.scrollIntoView = () => {};
  ctx.document.getElementById = () => null;
  ctx.document.querySelector = () => ({before() {}});
  ctx.window.parent = ctx.window;
  vm.runInContext(source('crit-team.js'),ctx);
  await ctx.window.crit.team.init({replyEdits:edits});
  assert.equal(await ctx.window.crit.team.drain(),false);
  discard.onclick();
  assert.equal(current,body);
  assert.equal(edit.actions.removed,true);
  assert.equal(edits.size,0);
  assert.equal(await ctx.window.crit.team.drain(),true);
});

test('editing survives a redraw before the debounce timer fires', () => {
  const {ctx} = setup();
  ctx.debouncedSaveDraft = () => {};
  const formObj = {filePath:'demo.md',editingId:'note',startLine:2,endLine:2};
  ctx.addForm(formObj);
  const render = () => ctx.createCommentFormUI({formObj,initialBody:'Original'}).children[0].children[1];
  const area = render();
  area.value = 'Updated';
  area.dispatchEvent(new Event('input'));
  assert.equal(render().value,'Updated');
});

test('Inline source threads require both revisions and follow the current rendering mode', () => {
  const file = {viewMode:'diff', diffHunks:[{Lines:[{Type:'add', NewNum:4}]}]};
  const ctx = vm.createContext({file, getFileByPath:() => file, currentFileDataScope:() => 'all',
    diffCommit:null, session:{base_ref:'base',focus:{head_sha:'head'}}});
  for (const fn of ['pierreIsDocumentView', 'pierreIsFileView', 'renderedDiffLineKeys']) {
    vm.runInContext(hostFunction(fn), ctx);
  }
  const api = vm.runInContext('({' + app.slice(app.indexOf('sourceKeys: (path'), app.indexOf('sourceCard: (comment')) + '})', ctx);
  assert.equal(api.sourceScope('base', 'head'), true);
  assert.equal(api.sourceScope('other', 'head'), false);
  assert.equal(api.sourceScope('base', 'other'), false);
  file.fileType = 'markdown';
  assert.ok(api.sourceKeys('readme.md', false).has('4:'));
  file.viewMode = 'document';
  assert.equal(api.sourceKeys('readme.md', false).size, 0);
  assert.ok(api.sourceKeys('readme.md', true).has('4:'));
});
test('a regular reply blocks navigation without the editor plugin, even in minimal mode', async () => {
  for (const minimal of [false,true]) {
    const {ctx,Element} = setup();
    delete ctx.window.CritReviewEditor;
    const replies = new Map([['note',{text:'Unsaved reply'}]]);
    const area = new Element();
    let focused = false;
    area.focus = () => { focused = true; };
    area.closest = () => null;
    ctx.document.querySelector = selector => selector.includes('data-comment-id') ? area : null;
    ctx.window.parent = ctx.window;
    ctx.window.dispatchEvent = () => {};
    ctx.CustomEvent = class {};
    ctx.CSS = {escape:id=>id};
    ctx.fetch = async () => ({ok:true,json:async()=>({minimal})});
    ctx.window.crit.teamUI = {element:()=>new Element()};
    vm.runInContext(source('crit-team.js'),ctx);
    await ctx.window.crit.team.init({replies});
    assert.equal(await ctx.window.crit.team.drain(),false);
    assert.ok(focused);
    replies.clear();
    assert.equal(await ctx.window.crit.team.drain(),true);
  }
});

test('a general comment or edit blocks navigation in the minimal profile', async () => {
  const {ctx,Element} = setup();
  delete ctx.window.CritReviewEditor;
  ctx.window.parent = ctx.window;
  ctx.fetch = async () => ({ok:true,json:async()=>({minimal:true})});
  const field = new Element();
  let focused = 0;
  field.focus = () => { focused++; };
  field.closest = () => null;
  ctx.window.dispatchEvent = () => {};
  ctx.CustomEvent = class {};
  ctx.document.querySelector = selector => selector.startsWith('#reviewConversation') ? field : null;
  const init = app.slice(app.indexOf('await window.crit.team.init({'));
  const bridge = init.slice(init.indexOf('editorReady:'),init.indexOf('editing:'));
  await ctx.window.crit.team.init(vm.runInContext('({' + bridge + '})',ctx));
  field.value = 'Draft';
  assert.equal(await ctx.window.crit.team.drain(),false);
  assert.equal(field.value,'Draft');
  field.value = '';
  assert.equal(await ctx.window.crit.team.drain(),true);
  ctx.activeForms = [{formKey:'line'}];
  ctx.formTextarea = () => field;
  field.value = 'Unsaved line';
  assert.equal(await ctx.window.crit.team.drain(),false);
  assert.equal(focused,2);
});

test('a background reply preserves another review edit without the editor plugin', () => {
  const {ctx,Element} = setup();
  delete ctx.window.CritReviewEditor;
  const section = new Element();
  section.classList = {toggle() {}};
  section.querySelector = () => null;
  ctx.document.getElementById = () => section;
  const edit = {value:'Still typing'};
  let restored;
  Object.assign(ctx,{
    reviewCommentEditingId:'mine', reviewCommentFormActive:true,
    reviewComments:[{id:'mine',body:'Original'}, {id:'other',replies:[{body:'Answer'}]}],
    formTextarea:key => key === 'review:mine' ? edit : null,
    focusedCommitCtl:()=>null, isReviewConversationCollapsed:()=>false, buildCommitContextCard:()=>null,
    ICON_CHEVRON_DOWN:'', ICON_REVIEW_CONVERSATION:'',
    createReviewConversationCard:()=>new Element(),
    createReviewCommentEditor:(comment,text)=>{ restored = text ?? comment.body; return new Element(); },
  });
  ctx.window.crit.team = {refreshThreads() {}, renderDiscussions() {}};
  vm.runInContext(hostFunction('renderReviewConversation'),ctx);
  for (const text of ['Still typing','']) {
    edit.value = text;
    ctx.renderReviewConversation();
    assert.equal(restored,text);
  }
});

test('Finish hides Ask in both tabs and a late receipt cannot disable a new round', async () => {
  const {ctx,Element} = setup();
  const buttons = [];
  let round = 1;
  let closed;
  ctx.window.parent = ctx.window;
  ctx.window.crit.teamUI = {button:()=>new Element()};
  ctx.window.dispatchEvent = () => {};
  ctx.Event = Event;
  ctx.document.getElementById = () => new Element();
  ctx.document.querySelectorAll = () => buttons;
  ctx.fetch = async url => ({ok:true,json:async()=>url === '/api/team/config'
    ? {ask_agent:!closed,ask_closed_round:closed,can_guide:false} : []});
  vm.runInContext(source('crit-team.js'),ctx);
  const team = ctx.window.crit.team;
  await team.init({round:()=>round});
  const render = () => team.question({before:b=>buttons.push(b)},{story_ref:'overview',replies:[]},'');
  render();
  assert.equal(buttons.length,1);
  closed = 1;
  await team.syncQuestions();
  assert.ok(buttons[0].removed);
  render();
  assert.equal(buttons.length,1);
  round++;
  render();
  await team.syncQuestions();
  assert.equal(buttons.length,2);
  assert.ok(!buttons[1].removed);
  team.finished();
  assert.ok(buttons[1].removed);
  render();
  assert.equal(buttons.length,2);
});
