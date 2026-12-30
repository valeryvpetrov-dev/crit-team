(() => {
  'use strict';
  const cases = window.demoCases;
  const ref = new URL(location.href);
  const review = ref.pathname.endsWith('/review.html');
  const current = cases.find(c => c.id === ref.searchParams.get('case')) || cases[0];
  const prefix = 'crit-playground-v1:';
  let store;
  try {
    store = window.sessionStorage;
    store.setItem(prefix + 'probe','1');
    store.removeItem(prefix + 'probe');
  } catch {
    // Don't let the normal UI try its local API when site storage is blocked.
    window.fetch = async () => new Response(null, {status:503});
    document.addEventListener('DOMContentLoaded', event => {
      event.stopImmediatePropagation();
      const message = document.createElement('p');
      message.setAttribute('role','alert');
      message.textContent = 'This demo needs tab storage. Allow site data for this page and reload, or try another browser.';
      document.body.replaceChildren(message);
    }, {capture:true});
    return;
  }
  let resetting = false;
  window.addEventListener('beforeunload', e => {
    if (resetting) e.stopImmediatePropagation();
  }, true);
  // Scope native pins and drafts to this tab, without touching unrelated data.
  const scoped = {
    getItem:key => store.getItem(prefix + key),
    setItem:(key, value) => { if (!resetting) store.setItem(prefix + key, value); },
    removeItem:key => store.removeItem(prefix + key),
    key:i => Object.keys(store).filter(k => k.startsWith(prefix))[i]?.slice(prefix.length) ?? null,
    get length() { return Object.keys(store).filter(k => k.startsWith(prefix)).length; },
  };
  Object.defineProperty(window, 'localStorage', {value:scoped});
  Object.defineProperty(window, 'sessionStorage', {value:scoped});
  // The installed UI stores preferences in cookies. Keep them out of Pages requests.
  Object.defineProperty(document, 'cookie', {
    get:() => scoped.getItem('preferences') || '',
    set:value => {
      // Template edits and UI preferences use separate cookie names.
      const pair = value.split(';')[0];
      const name = pair.split('=')[0];
      const others = (scoped.getItem('preferences') || '').split('; ')
        .filter(item => item && item.split('=')[0] !== name);
      scoped.setItem('preferences', [...others, pair].join('; '));
    },
  });
  const read = key => JSON.parse(localStorage.getItem(key) || '{}');
  window.addEventListener('pageshow', event => {
    if (event.persisted) {
      // A stale page in the back/forward cache must never replay old drafts.
      resetting = true;
      location.reload();
    }
  });
  const save = (key, value) => localStorage.setItem(key, JSON.stringify(value));
  const options = read('plugins');
  const inbox = new URL('./', location.href).href;
  const link = c => new URL('review.html?case=' + c.id + (options.guide === false ? '' : '#story'), inbox).href;
  window.demoReviewLink = value => cases.some(c => link(c) === value) ? value : '';
  const pluginNames = {
    guide:['Guided Review', 'Обзор по главам'],
    visuals:['Visual comparisons', 'Сравнение изображений'],
    reactions:['Reactions', 'Реакции'],
    questions:['Ask agent (simulated)', 'Спросить агента (демо)'],
    delivery:['Review delivery', 'Отправка ревью'],
    shortcuts:['Review shortcuts', 'Горячие клавиши'],
  };
  const state = read(current.id);
  const fresh = !state.comments;
  const comments = state.comments ??= [];
  const files = state.files ??= {};
  const persist = () => save(current.id, state);
  const stamp = () => new Date().toISOString();
  const head = c => (['e759de18','ce8754ca','d006dc19','af42a88d'][cases.indexOf(c)]).repeat(5);
  const base = '31415926'.repeat(5);
  const hint = document.createElement('span');
  const text = (en, ru) => window.crit.i18n.t(en, ru);
  window.demoReceipt = decision => {
    const ru = {Approve:'Одобрено', Comment:'Комментарий', 'Request Changes':'Запрошены правки'};
    return text('Simulated · ' + decision + ' · Nothing sent',
      'Демо · ' + (ru[decision] || decision) + ' · Ничего не отправлено');
  };
  const notice = () => {
    hint.textContent = review && state.sent ? window.demoReceipt(state.sent) :
      text('Sample data · Nothing is sent', 'Примеры · Ничего не отправляется');
  };
  // The result is a one-use handoff to the same tab, never a URL parameter.
  if (!review) {
    const id = scoped.getItem('completed');
    scoped.removeItem('completed');
    const item = cases.find(c => c.id === id);
    const saved = item && read(id);
    const asked = scoped.getItem('asked');
    scoped.removeItem('asked');
    if (item && asked === id) window.demoResult = {...card(item), asked:true};
    else if (saved?.finished) window.demoResult = {...card(item), sent:saved.sent};
  }
  function complete(verdict) {
    state.finished = verdict;
    persist();
    scoped.setItem('completed', current.id);
  }
  if (review) window.addEventListener('crit-team-asked', () => {
    scoped.setItem('completed',current.id);
    scoped.setItem('asked',current.id);
    location.replace(inbox);
  });
  if (review) window.addEventListener('crit-team-finished', () => location.replace(inbox));
  function scenarioLabel(c, turns) {
    const round = (c.round || 1) + turns;
    return c.platform + (round > 1 ? text(' · Round ', ' · Раунд ') + round : '');
  }

  function toolbar() {
    const bar = document.createElement('nav');
    bar.className = 'demo-bar';
    bar.setAttribute('aria-label','Demo');
    bar.innerHTML = '<strong>Demo</strong><select aria-label="Scenario"></select>' +
      '<details><summary class="btn btn-sm">Plugins</summary><div class="demo-options"></div></details>' +
      '<button class="btn btn-sm" type="button">Reset</button>' +
      '<a class="btn btn-sm" href="https://github.com/valeryvpetrov-dev/crit-team#install-from-source" target="_blank" rel="noopener noreferrer">Install Crit Team ↗</a>';
    const select = bar.querySelector('select');
    if (window.crit.i18n.language === 'ru') {
      bar.querySelector('strong').textContent = 'Демо';
      bar.setAttribute('aria-label', 'Демо');
      select.setAttribute('aria-label', 'Сценарий');
      bar.querySelector('summary').textContent = 'Плагины';
      bar.querySelector('button').textContent = 'Сбросить';
      bar.querySelector('a').textContent = 'Установить Crit Team ↗';
    }
    select.add(new Option('Inbox',''));
    for (const c of cases) select.add(new Option(scenarioLabel(c, read(c.id).agent_turns || 0),c.id));
    select.value = review ? current.id : '';
    select.onchange = async () => {
      const chosen = cases.find(c => c.id === select.value);
      select.value = review ? current.id : '';
      if (review && !await window.crit.team.drain()) return;
      location.assign(chosen ? link(chosen) : inbox);
    };
    bar.querySelector('button').onclick = () => {
      if (!confirm(text('Reset all four examples, including your comments and plugin choices?', 'Сбросить все четыре примера, включая комментарии и выбор плагинов?'))) return;
      // A confirmed reset discards drafts. Skip both the native autosave and
      // the separate delivery confirmation for this navigation only.
      const language = window.crit.i18n.language;
      resetting = true;
      for (const key of Object.keys(store)) {
        if (key.startsWith(prefix)) store.removeItem(key);
      }
      // A language preference belongs to the tab, not a fictional review.
      store.setItem(prefix + 'preferences', 'crit-settings=' + encodeURIComponent(JSON.stringify({language})));
      location.replace(inbox);
    };
    const menu = bar.querySelector('details');
    const form = document.createElement('form');
    for (const [key,label] of Object.entries(pluginNames)) {
      const item = document.createElement('label');
      const box = document.createElement('input');
      box.type = 'checkbox';
      box.checked = options[key] !== false;
      box.name = key;
      item.append(box, text(...label));
      form.append(item);
    }
    const apply = document.createElement('button');
    apply.className = 'btn btn-sm btn-primary';
    apply.textContent = text('Apply', 'Применить');
    form.append(apply);
    form.onsubmit = async e => {
      e.preventDefault();
      menu.open = false;
      if (review && !await window.crit.team.drain()) {
        for (const key of Object.keys(pluginNames)) form.elements[key].checked = options[key] !== false;
        return;
      }
      for (const key of Object.keys(pluginNames)) options[key] = form.elements[key].checked;
      save('plugins', options);
      if (review) history.replaceState(null, '', link(current));
      location.reload();
    };
    menu.querySelector('.demo-options').append(form);
    const fitMenu = () => {
      if (!menu.open) return;
      const panel = form.parentElement;
      const room = innerHeight - panel.getBoundingClientRect().top - 8;
      panel.style.maxHeight = Math.max(70,room) + 'px';
    };
    menu.addEventListener('toggle',fitMenu);
    window.addEventListener('resize',fitMenu);
    document.addEventListener('click', e => { if (!menu.contains(e.target)) menu.open = false; });
    menu.onkeydown = e => {
      if (e.key === 'Escape') { menu.open = false; menu.querySelector('summary').focus(); }
    };
    notice();
    bar.querySelector('a').before(hint);
    document.querySelector('.header').prepend(bar);
  }
  document.addEventListener('DOMContentLoaded', toolbar);

  function card(c) {
    const item = read(c.id);
    return {id:c.id, pin_key:c.id, generation:1, title:c.title, project:c.project, kind:c.platform,
      head:head(c), round:c.round || 1, agent_turns:item.agent_turns || 0, url:link(c), plugin:c.provider, own:c.own,
      state:item.finished ? 'finished' : c.own ? 'open' : 'assigned', verdict:item.finished,
      followup:c.round ? 'revision' : '', priority:c.round ? 3 : 2, estimate_minutes:c.minutes};
  }
  // Generate illustrative before/after cards from the same fictional copy as the diff.
  function illustration(after) {
    const [brand,title,original,updated] = current.shot;
    const canvas = document.createElement('canvas');
    canvas.width = 720;
    canvas.height = 256;
    const ctx = canvas.getContext('2d');
    ctx.fillStyle = '#eef4fa';
    ctx.fillRect(0,0,720,256);
    ctx.fillStyle = '#16405d';
    ctx.font = '600 23px system-ui';
    ctx.fillText(brand,36,51);
    ctx.fillStyle = '#fff';
    ctx.beginPath();
    ctx.roundRect(24,78,672,150,20);
    ctx.fill();
    ctx.fillStyle = '#162c3c';
    ctx.font = '600 29px system-ui';
    ctx.fillText(c.id === 'web' && !after ? 'Untitled note' : title,52,138);
    ctx.font = '500 23px system-ui';
    ctx.fillStyle = after ? '#077156' : '#586777';
    ctx.fillText(after ? updated : original,52,186);
    return canvas.toDataURL();
  }
  const split = text => text ? text.split('\n') : [];
  function change(path, first, before, after, end) {
    const lines = [];
    let old = 0, next = 0;
    function append(text, type) {
      for (const content of split(text)) lines.push({Content:content, Type:type,
        OldNum:type === 'add' ? 0 : ++old, NewNum:type === 'del' ? 0 : ++next});
    }
    append(first,'context');
    append(before,'del');
    append(after,'add');
    append(end,'context');
    const hunk = {OldStart:1, OldCount:old, NewStart:1, NewCount:next, Lines:lines,
      Header:'@@ -1,' + old + ' +1,' + next + ' @@'};
    const meta = {path, status:'modified', file_type:'code', additions:split(after).length,
      deletions:split(before).length, comment_count:files[path]?.length || 0};
    return {meta, hunk, content:[first,after,end].filter(Boolean).join('\n') + '\n'};
  }
  const c = current;
  const changes = [change(c.path,c.first,c.before,c.after,c.last),
    change(c.test,c.setup,c.testBefore,c.testAfter,c.end)];
  const story = {version:1, base_sha:base, head_sha:head(c),
    prologue:{title:c.title, overview:c.goal, key_changes:[c.chapter,'Check the regression test'], risks:[c.risk]},
    chapters:changes.map(({meta},i) => ({
      id:'chapter-' + (i+1), title:i ? 'Check the regression test' : c.chapter,
      summary:i ? c.risk : c.explanation, hunk_refs:[{file_path:meta.path, old_start:1}],
      comparison:!i && options.visuals !== false ? {before:c.from,after:c.to} : undefined,
      screenshots:!i && c.shot && options.visuals !== false ?
        {before:illustration(false), after:illustration(true)} : undefined,
    }))};
  const session = {mode:'git', vcs_name:'git', branch:'example/' + c.id, base_ref:base, base_branch_name:'main',
    review_round:c.round || 1, agent_turns:state.agent_turns || 0, available_scopes:['all'], files:changes.map(x => x.meta),
    review_comments:comments, cwd:c.project, repo_name:c.project, session_key:'demo-' + c.id,
    focus:{kind:'range', base_sha:base, head_sha:head(c), diff_scope:'layer', label:c.round ? 'Since round 1' : 'main'},
    story:options.guide === false ? undefined : story};
  const packages = ['review-editor'];
  if (options.delivery !== false && c.provider) packages.push('review-delivery');
  if (options.shortcuts !== false) packages.push('review-shortcuts');
  const team = {simulated:true, ask_agent:!state.finished && options.questions !== false, can_guide:false, inbox, provider:c.provider || '', workflow:false, own:!!c.own,
    packages, custom_reactions:true, source_base:base, source_head:head(c), reactions:options.reactions === false ? null :
      {'👍':'Helpful feedback','🔍':'Check the code','🧪':'Cover with tests','❓':'Explain further'}};
  const ok = data => Response.json(data);
  const missing = () => new Response('Unavailable in this demo', {status:404});
  const all = () => [...comments,...Object.values(files).flat()];
  function created(body) {
    return {...body,review_round:session.review_round,agent_turns:session.agent_turns,id:crypto.randomUUID(),author:'You',created_at:stamp(),replies:[]};
  }
  function mutation(data) {
    persist();
    return ok(data);
  }
  const discussions = [{thread_id:'example',resolvable:true,path:c.path,line:2,side:'new',messages:[
        {author:'Reviewer',body:c.question},...(c.round ? [{author:'Author',body:'Fixed the boundary and added a test.'}] : [])]}];
  if (fresh && c.id === 'api') {
    const earlier = (body, answer) => ({
      ...created({body}), review_round:1, carried_forward:true, agent_only:true, resolved:true, scope:'review',
      replies:[{...created({body:answer}), review_round:1, agent_answer:true, author:'Demo agent'}],
    });
    const opening = earlier('When do bookings open?', 'Bookings start at 10:00.');
    const closing = earlier('Can I book at closing time?', 'Yes, 16:00 is included.');
    closing.resolved = false;
    closing.replies.push({...created({body:'No. The last whole hour is 15:00.'}),
      author:'Demo agent',agent_answer:true,change_reason:'booking/hours.py now checks hour < 16 instead of hour <= 16.'});
    comments.push(opening, closing);
  }

  function delivery(data) {
    const body = data.message?.trim() || '';
    const notes = comments.filter(n => !n.agent_only && !n.resolved).map(n => n.body);
    if (data.event === 'request-changes' && !body) return new Response('message_required',{status:409});
    const drafts = [];
    const inline = [];
    for (const [path, list] of Object.entries(files)) {
      for (const note of list) {
        if (note.agent_only || note.resolved) continue;
        const line = note.end_line || note.start_line;
        const text = data.edits[note.id] ?? note.body;
        drafts.push({key:note.id,label:line ? path + ':' + line : path,body:text});
        if (line) inline.push({path,body:text,line,start_line:note.start_line !== line ? note.start_line : undefined,
          side:note.side === 'old' ? 'LEFT' : 'RIGHT'});
        else notes.push(path + ' · ' + text);
      }
    }
    const threads = Object.entries(data.threads).map(([id,action]) => ({
      ...action, context:discussions.find(t => t.thread_id === id),
    })).filter(t => t.context);
    if (!body && !inline.length && !notes.length && !threads.length && data.event !== 'approve') {
      return new Response('no_new_comments',{status:409});
    }
    return ok({event:data.event,threads,body:[body,...notes].filter(Boolean).join('\n\n'),
      confirmation:'simulation',provider:c.provider,head:head(c).slice(0,8),account:'demo',
      target:'Simulation only · ' + c.project,inline,drafts});
  }
  // There is deliberately no network fallback, including for unexpected methods.
  window.fetch = async (input, init = {}) => {
    const url = new URL(input.url || input, location.href);
    if (url.origin !== location.origin || !url.pathname.startsWith('/api/')) return missing();
    const route = url.pathname.slice(5);
    const method = init.method || 'GET';
    const body = typeof init.body === 'string' ? JSON.parse(init.body) : {};
    const path = url.searchParams.get('path');
    const file = changes.find(x => x.meta.path === path);
    switch (route) {
      case 'reviews': return ok({reviews:cases.map(card),refresh:30,errors:[]});
      case 'session': return ok(session);
      case 'story': return ok(session.story || null);
      case 'config': return ok({team_enabled:true,author:'You', integrations:[], version:'0.25.1-team.24',agent_name:'Demo'});
      case 'team/config': return ok(team);
      case 'team/discussions': return ok(discussions);
      case 'file': return file ? ok({...file.meta,content:file.content}) : missing();
      case 'file/diff': return file ? ok({hunks:[file.hunk]}) : missing();
      case 'files/comments': return ok(files);
      case 'comments':
      case 'file/comments': {
        if (route !== 'comments' && !file) return missing();
        const list = file ? files[path] ??= [] : comments;
        if (method === 'GET') return ok(list);
        const note = created(file ? body : {...body,scope:'review'});
        list.push(note);
        return mutation(note);
      }
      case 'team/ask': {
        const note = (body.path ? files[body.path] : comments)?.find(item => item.id === body.id);
        const last = note?.replies.at(-1);
        if (state.finished || !team.ask_agent || method !== 'POST' || !note || (!note.agent_only && (body.path || !note.story_ref)) || note.resolved || note.carried_forward ||
            note.body !== body.body || body.round !== session.review_round || body.agent_turns !== session.agent_turns || last?.agent_answer ||
            (last?.id || '') !== body.last) return missing();
        state.agent_turns = ++session.agent_turns;
        document.querySelector('.demo-bar select').selectedOptions[0].text = scenarioLabel(c, state.agent_turns);
        note.agent_only = true;
        note.replies.push({...created({body:c.explanation + ' ' + c.risk}),agent_answer:true,author:'Demo agent'});
        return mutation(note);
      }
      case 'team/reaction': {
        const note = all().find(x => x.id === body.id);
        const target = body.reply_id ? note?.replies.find(r => r.id === body.reply_id) : note;
        if (!target) return missing();
        target.reaction = body.reaction;
        return mutation({reaction:target.reaction});
      }
      case 'team/delivery/delivery.preview': return delivery(body);
      case 'team/delivery/delivery.send': {
        const outcomes = {approve:['Approve','approved'], comment:['Comment','commented'],
          'request-changes':['Request Changes','changes_requested']};
        if (body.confirmation !== 'simulation' || !Object.hasOwn(outcomes,body.event)) return missing();
        const [label,verdict] = outcomes[body.event];
        state.sent = label;
        complete(verdict);
        // Let the plugin clear its draft before the browser checks beforeunload.
        setTimeout(() => location.replace(inbox), 0);
        return ok({sent:true});
      }
      case 'finish': {
        const approved = !all().some(x => !x.resolved);
        delete state.sent;
        complete(approved ? 'approved' : 'changes_requested');
        return ok({approved, prompt:'Demo complete. No feedback was sent.'});
      }
      case 'code-fonts': case 'commits': return ok([]);
      case 'team/activity': return ok({});
    }
    const match = route.match(/^(?:review-)?comment\/([^/]+)(?:\/(resolve|replies)(?:\/([^/]+))?)?$/);
    if (match) {
      const [,id,action,reply] = match;
      const list = file ? files[path] || [] : comments;
      const note = list.find(x => x.id === id);
      if (!note) return missing();
      if (action === 'resolve') {
        note.resolved = body.resolved ?? !note.resolved;
        return mutation(note);
      }
      if ((!file || note.agent_only) && note.resolved && note.replies.length) return missing();
      if (action === 'replies' && !reply) {
        note.replies.push(created(body));
        return mutation(note);
      }
      const entries = reply ? note.replies : list;
      const entry = entries.find(x => x.id === (reply || id));
      if (!entry) return missing();
      if (method === 'DELETE') entries.splice(entries.indexOf(entry),1);
      else entry.body = body.body;
      return mutation(entry);
    }
    return missing();
  };
  // No local daemon or server events exist on the static site.
  window.EventSource = class extends EventTarget {
    readyState = 1;
    close() { this.readyState = 2; }
  };
})();
