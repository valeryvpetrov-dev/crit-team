// Real protected snapshots, a local two-step source, no forge credentials.
import assert from 'node:assert/strict';
import {execFile, spawn} from 'node:child_process';
import {once} from 'node:events';
import {mkdir, mkdtemp, rm, writeFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {promisify} from 'node:util';
import {chromium} from '../e2e/node_modules/playwright/index.mjs';

const root = await mkdtemp(join(tmpdir(), 'sequence-'));
const env = {HOME:root, PATH:process.env.PATH, GIT_CONFIG_NOSYSTEM:'1'};
const binary = resolve(process.env.CRIT_TEAM_BINARY || 'dist/crit-team');
const command = (cmd, ...args) => promisify(execFile)(cmd, args, {cwd:root, env, timeout:30000}).then(r => r.stdout.trim());
const team = (...args) => command(binary, ...args);
const git = (...args) => command('git', ...args);
let child, browser, page;
try {
  const repository = root;
  await git('init', '-b', 'main');
  await git('config', 'user.name', 'Test');
  await git('config', 'user.email', 'test@example.invalid');
  const commits = [];
  for (const hour of [9,10,11,12]) {
    await writeFile(join(root, 'hours.py'), 'opens = ' + hour + '\n');
    await git('add', 'hours.py');
    await git('commit', '-m', 'Set opening hour to ' + hour);
    commits.push(await git('rev-parse', 'HEAD'));
  }
  const [base, parent, previous, head] = commits;
  const first = {project:'Library', id:'first', head:parent, title:'!1 Set weekday hours'};
  const second = {project:'Library', id:'second', head, title:'!2 Add weekend hours', parent_id:first.id, parent_head:parent, has_stack:true, has_delta:true};
  const other = {project:'Library Annex', id:'other', head:previous, title:'!3 Urgent change', priority:3};
  const source = join(root, 'sample.cjs');
  await writeFile(source, `
    const input = JSON.parse(require('node:fs').readFileSync(0,'utf8'));
    const cards = ${JSON.stringify([first,second,other])};
    if (!input.data.size_hints) {
      delete cards[1].parent_id;
      delete cards[1].parent_head;
    }
    const targets = ${JSON.stringify({
      first:{repository, base, head:parent, title:first.title},
      other:{repository, project:other.project, base, head:previous, title:other.title},
      second:{repository, base:parent, head, full_base:base, previous, previous_base:parent, title:second.title},
    })};
    const data = input.operation === 'reviews.list' ? cards : targets[input.data.id];
    process.stdout.write(JSON.stringify({version:1,id:input.id,data}));
  `);
  const config = join(root, '.config', 'crit-team');
  await mkdir(config, {recursive:true});
  await writeFile(join(config, 'team.json'), JSON.stringify({sources:['sample'], plugins:{
    sample:{program:process.execPath, args:[source], queue_hints:true, include_scope:true, operations:['reviews.list','reviews.open']},
  }}));
  await team('plugins','enable','inbox','--embed','--refresh','2');
  await team('plugins','enable','review-sequence');
  await team('plugins','enable','review-preloader');
  await team('doctor');
  child = spawn(binary, ['inbox','--port','0'], {env, cwd:root});
  const [out] = await Promise.race([once(child.stdout,'data'), once(child,'exit').then(() => {throw Error('Inbox stopped');})]);
  const start = new URL(String(out).trim());
  browser = await chromium.launch({executablePath:process.env.CRIT_TEAM_BROWSER || undefined});
  page = await browser.newPage({locale:'en-US',viewport:{width:1250,height:752}});
  page.setDefaultTimeout(20000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/*', route => {
    const host = new URL(route.request().url()).hostname;
    return /^(127\.0\.0\.1|review-[a-f0-9]{24}\.localhost)$/.test(host) ? route.continue() : route.abort();
  });
  // Hold a real card in the preparation state until the test releases it.
  let preparing = true, fork = false, missing = false, questionState;
  await page.route('**/api/reviews', async route => {
    const response = await route.fetch();
    const json = await response.json();
    if (missing) json.reviews = json.reviews.filter(card => card.project === other.project);
    const pending = json.reviews.find(c => c.id === first.id);
    if (pending && questionState) {
      pending.round = 1;
      if (questionState === 'pending') pending.agent_job = 'pending';
      else pending.agent_turns = 1;
    }
    const item = json.reviews.find(c => c.id === second.id);
    if (item && preparing) item.preparation = 'preparing';
    if (item && fork) json.reviews.push({...item, id:'sibling', title:'!4 Alternate hours', preparation:''});
    if (item) json.reviews.push({...item, id:'foreign', title:'!5 Annex', project:other.project, preparation:''});
    json.reviews.push({...other, state:'finished', id:'archived', title:'Archived annex', verdict:'approved'});
    json.errors = ['documents: unavailable'];
    await route.fulfill({response, json});
  });
  await page.goto(start.href);
  await page.waitForSelector('#others .primary');
  const picker = page.getByRole('combobox', {name:'Project'});
  assert.equal(await page.locator('#others .primary').first().textContent(), other.title);
  // The source labels the list only. The project must survive opening and Finish.
  await picker.click();
  const menu = page.getByRole('listbox', {name:'Project'});
  await menu.waitFor();
  const highlighted = async project => {
    assert.ok(await picker.evaluate(el => el === document.activeElement));
    const option = menu.locator('[role=option]').filter({has:page.getByText(project, {exact:true})});
    assert.equal(await picker.getAttribute('aria-activedescendant'), await option.getAttribute('id'));
  };
  await picker.press('End');
  await highlighted(other.project);
  await picker.press('Home');
  await picker.pressSequentially('Library A');
  await highlighted(other.project);
  await picker.press('Escape');
  assert.equal(await menu.isVisible(), false);
  assert.equal(await picker.getAttribute('value'), '');
  await picker.click();
  await menu.getByText(first.project, {exact:true}).click();
  assert.equal(await picker.getAttribute('aria-expanded'), 'false');
  // Change a count while another project is highlighted in the open list.
  await picker.press('ArrowDown');
  await highlighted(other.project);
  const libraryCount = menu.locator('[role=option]').filter({
    has:page.getByText(first.project, {exact:true}),
  }).locator('.comments-panel-count-badge');
  fork = true;
  await libraryCount.filter({hasText:/^3$/}).waitFor();
  await highlighted(other.project);
  await picker.press('Enter');
  assert.equal(await picker.getAttribute('value'), other.project);
  fork = false;
  await picker.press('ArrowUp');
  await libraryCount.filter({hasText:/^2$/}).waitFor();
  await highlighted(first.project);
  await picker.press('Enter');
  assert.equal(await picker.getAttribute('value'), first.project);
  assert.equal(await page.locator('#others .primary').count(), 2);
  assert.equal(await page.locator('#count').textContent(), '2');
  await page.reload();
  await page.waitForSelector('#others .primary');
  assert.equal(await picker.getAttribute('value'), first.project);
  assert.equal(await page.locator('#others .primary').count(), 2);
  assert.equal(page.url().includes('Library'), false);
  await page.locator('#toggleSearch').click();
  await page.locator('#search').fill('weekday');
  assert.equal(await page.locator('#count').textContent(), '1');
  await page.locator('#search').press('Escape');
  assert.equal(await picker.getAttribute('value'), first.project);
  missing = true;
  await page.locator('#refresh').click();
  await page.locator('#empty').waitFor();
  assert.equal(await picker.getAttribute('value'), first.project);
  assert.equal(await page.locator('#others .primary').count(), 0);
  missing = false;
  await page.locator('#refresh').click();
  await page.waitForSelector('#others .primary');
  const firstCard = page.locator('#others li').filter({hasText:first.title});
  await firstCard.waitFor();
  questionState = 'pending';
  await page.locator('#refresh').click();
  await firstCard.waitFor({state:'detached'});
  assert.equal(await page.locator('#count').textContent(), '1');
  questionState = 'ready';
  await page.locator('#refresh').click();
  await firstCard.getByText('Round 2', {exact:true}).waitFor();
  assert.equal(await page.locator('#count').textContent(), '2');
  questionState = undefined;
  const frame = page.frameLocator('#viewer iframe');
  const ready = async expected => {
    await frame.locator('#finishBtn').waitFor();
    assert.equal(new URL(page.url()).origin, start.origin);
    const info = await frame.locator('body').evaluate(async () => (await fetch('/api/team/card')).json());
    assert.equal(info.base, expected);
    await page.waitForFunction(() => document.getElementById('viewerStatus').textContent === '');
  };
  await page.getByText(first.title, {exact:true}).first().click();
  await ready(base);
  assert.equal(await page.locator('#ranges button').last().isEnabled(), true);
  // A linked child from a different project must not appear in the viewer.
  assert.equal(await page.locator('#ranges').getByText('!5 Annex').count(), 0);
  fork = true;
  const saved = page.waitForResponse(r => r.url().endsWith('/api/finish'));
  await frame.getByRole('button', {name:'Approve', exact:true}).click();
  const confirm = frame.locator('#noChangesSendAnyway');
  if (await Promise.race([saved.then(() => false),confirm.waitFor({timeout:4000}).then(() => true, () => false)])) await confirm.click();
  assert.equal((await saved).status(),200);
  await page.locator('#nextChoices button').getByText('!4 Alternate hours').waitFor();
  assert.equal(await page.locator('#nextChoices button').count(), 2);
  assert.equal(await page.locator('#nextReview').isVisible(), false);
  fork = false;
  await page.locator('#nextTitle').getByText('Preparing · ' + second.title).waitFor();
  assert.equal(await page.locator('#nextReview').isVisible(), false);
  assert.equal(await page.locator('#directReview').isVisible(), false);
  preparing = false;
  await page.locator('#nextReview:focus').waitFor();
  assert.equal(await page.locator('#nextTitle').textContent(), second.title);
  await page.keyboard.press('Enter');
  await page.locator('#viewerTitle').getByText(second.title, {exact:true}).waitFor();
  await ready(parent);
  // The host must not discard an active editor during a range change.
  await frame.locator('body').evaluate(body => {
    const field = document.createElement('textarea');
    field.id = 'test-draft';
    field.value = 'Draft';
    body.prepend(field);
  });
  await page.getByRole('button',{name:'Full stack', exact:true}).click();
  await page.getByText('Save or discard your draft before leaving.', {exact:true}).waitFor();
  assert.equal(await frame.locator('#test-draft').inputValue(), 'Draft');
  await frame.locator('#test-draft').evaluate(node => node.remove());
  // A stale or unrelated window must not be able to complete a review.
  await page.evaluate(() => window.postMessage('crit-team-viewer', window.origin));
  assert.equal(await page.locator('#continuation').isVisible(), false);
  for (const [label, expected] of [['Full stack',base],['Since review',previous],['Single change',parent]]) {
    const range = page.getByRole('button',{name:label,exact:true});
    await range.click();
    await page.locator('#ranges button[aria-pressed=true]').getByText(label,{exact:true}).waitFor();
    await ready(expected);
  }
  await page.locator('#leaveReview').click();
  await page.locator('#viewer').waitFor({state:'hidden'});
  assert.equal(await picker.getAttribute('value'), first.project);
  const history = page.locator('#history');
  assert.equal(await history.getByText(first.title, {exact:true}).count(), 1);
  assert.equal(await history.getByText('Archived annex').count(), 0);
  await picker.press('Enter');
  await picker.press('Home');
  await picker.press('Enter');
  assert.equal(await picker.getAttribute('value'), '');
  assert.equal(await history.getByText('Archived annex').count(), 1);
  await page.getByText(other.title, {exact:true}).first().waitFor();
  // Hold the answer indefinitely. Only the acknowledgement crosses the
  // wire in this viewer test. The daemon test covers the actual command.
  // The protected *.localhost origin is resolved by Chromium, not Node.
  await page.addInitScript(() => {
    if (window.parent === window) return;
    const original = window.fetch.bind(window);
    window.fetch = async (...args) => {
      const response = await original(...args);
      if (!response.ok || new URL(response.url || location.href).pathname !== '/api/team/config') return response;
      return Response.json({...await response.json(), ask_agent:true});
    };
  });
  await page.route('**/api/team/ask', route => route.fulfill({status:202}));
  await page.getByText(other.title, {exact:true}).first().click();
  await ready(base);
  const review = await frame.locator('body').evaluate(async body => {
    const card = await (await fetch('/api/team/card')).json();
    const question = await (await fetch('/api/comments', {method:'POST',
      headers:{'Content-Type':'application/json'},
      body:JSON.stringify({body:'Why these hours?',story_ref:'overview'})})).json();
    const actions = document.createElement('span');
    body.querySelector('#finishBtn').before(actions);
    window.crit.team.question(actions,question,'');
    return card.id;
  });
  const key = JSON.parse(await team('workflow','start','--session',review)).key;
  await frame.getByRole('button',{name:'Ask agent',exact:true}).first().click();
  await page.locator('#continuation').getByText('Question sent to the agent').waitFor();
  await page.locator('#continuation [role=timer]').waitFor();
  await page.locator('#nextReview:focus').waitFor({timeout:3000});
  await page.keyboard.press('Enter');
  await page.locator('#viewerTitle').getByText(second.title, {exact:true}).waitFor();
  await ready(parent);
  assert.equal(JSON.parse(await team('workflow','wait',key,'--wait','20ms')).status,'waiting');
  assert.deepEqual(errors, []);
  console.log('Embedded Finish, preparation, Enter and three scopes passed.');
} finally {
  await page?.unrouteAll({behavior:'wait'});
  await browser?.close();
  if (child && child.exitCode === null && child.signalCode === null) {
    const stopped = once(child, 'exit');
    child.kill('SIGINT');
    await stopped;
  }
  await team('stop', '--all').catch(() => {});
  await rm(root,{recursive:true,force:true});
}
