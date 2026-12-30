import assert from 'node:assert/strict';
import {execFile, spawn} from 'node:child_process';
import {once} from 'node:events';
import {cp, mkdir, mkdtemp, readdir, readFile, realpath, rm, writeFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {promisify} from 'node:util';
import {chromium} from '../e2e/node_modules/playwright/index.mjs';

const exec = promisify(execFile);
const temp = await mkdtemp(join(tmpdir(), 'crit-team-smoke-'));
const project = join(temp, 'project');
const home = join(temp, 'home');
const state = join(temp, 'state');
const config = join(temp, 'config');
const binary = resolve(process.env.CRIT_TEAM_BINARY || 'dist/crit-team');
const env = {PATH: process.env.PATH, HOME: home, XDG_STATE_HOME: state, XDG_CONFIG_HOME: config, GIT_CONFIG_NOSYSTEM: '1'};
const processes = [];
let browser;
let inboxURL;
let inboxAuthorization;

function start(args, cwd = project) {
  const proc = spawn(binary, args, {cwd, env, stdio: ['ignore', 'pipe', 'pipe']});
  const result = once(proc, 'exit');
  result.catch(() => {});
  processes.push({proc, result});
  return proc;
}

async function run(args) {
  return (await exec(binary, args, {cwd: project, env, timeout: 65_000})).stdout.trim();
}

async function git(...args) {
  return (await exec('git', args, {cwd: project, env})).stdout.trim();
}

function waitOutput(stream, regex) {
  return new Promise((resolve, reject) => {
    let output = '';
    const timeout = setTimeout(() => reject(Error('Timed out waiting for command output: ' + output)), 15_000);
    stream.on('data', chunk => {
      output += chunk;
      const match = output.match(regex);
      if (match) {
        clearTimeout(timeout);
        resolve(match[0]);
      }
    });
    stream.once('end', () => { clearTimeout(timeout); reject(Error('Command closed: ' + output)); });
  });
}

async function waitCard(kind) {
  for (let i = 0; i < 80; i++) {
    const data = await (await fetch(inboxURL + 'api/reviews', {headers: {Authorization: inboxAuthorization}})).json();
    const card = data.reviews.find(kind);
    if (card) return card;
    await new Promise(done => setTimeout(done, 150));
  }
  throw Error('Review card did not appear');
}

function resultArgs(card) {
  return ['team', 'result', '--session', card.id, '--generation', card.generation, '--round', String(card.round)];
}

function continueArgs(receipt) {
  const [bin, ...args] = receipt.result.next_command.split(' ');
  assert.equal(bin, 'crit-team');
  return [...args, '--no-open'];
}

async function finish(page, url, card, needsFeedback = false) {
  await page.goto(url);
  const receiptArgs = resultArgs(card);
  await assert.rejects(run(receiptArgs));
  const inboxLink = page.locator('#teamInboxLink');
  await inboxLink.waitFor();
  assert.equal(await inboxLink.getAttribute('href'), inboxURL);
  const action = page.getByRole('button', {name: needsFeedback ? 'Finish Review' : 'Approve', exact: true});
  await action.waitFor();
  const finished = page.waitForResponse(response => response.url().endsWith('/api/finish'), {timeout: 15_000});
  await action.click();
  const confirmation = page.locator('#noChangesSendAnyway');
  const secondStep = confirmation.waitFor({state: 'visible', timeout: 3500}).then(() => true, () => false);
  if (await Promise.race([finished.then(() => false), secondStep])) await confirmation.click();
  const response = await finished;
  assert.equal(response.status(), 200, await response.text());
  return JSON.parse(await run(receiptArgs));
}

try {
  await mkdir(project);
  await mkdir(home);
  const bin = join(temp, 'bin');
  await mkdir(bin);
  env.PATH = bin + ':' + env.PATH;
  const forgeCalls = join(temp, 'forge.log');
  env.CRIT_TEAM_FORGE_LOG = forgeCalls;
  for (const command of ['gh','glab']) {
    await writeFile(join(bin, command), '#!/bin/sh\nprintf "%s\\n" "$*" >> "$CRIT_TEAM_FORGE_LOG"\nexit 1\n', {mode: 0o700});
  }
  await mkdir(join(config, 'crit'), {recursive: true});
  await writeFile(join(config, 'crit', 'config.json'), '{"author":"Upstream Canary"}');
  const resolvedConfig = JSON.parse(await run(['config']));
  assert.notEqual(resolvedConfig.author, 'Upstream Canary');
  await mkdir(join(project, '.crit', 'hooks'), {recursive: true});
  env.CRIT_TEAM_TEST_OLD_HOOK = join(temp, 'old-hook-ran');
  env.CRIT_TEAM_TEST_OWN_HOOK = join(temp, 'team-hook-ran');
  await writeFile(join(project, '.crit', 'hooks', 'on_finish_approved.sh'),
    '#!/bin/sh\ntouch "$CRIT_TEAM_TEST_OLD_HOOK"\n', {mode: 0o700});
  await mkdir(join(config, 'crit-team', 'hooks'), {recursive: true});
  await writeFile(join(config, 'crit-team', 'hooks', 'on_finish_approved.sh'),
    '#!/bin/sh\ntouch "$CRIT_TEAM_TEST_OWN_HOOK"\n', {mode: 0o700});
  const provider = join(temp, 'source.cjs');
  const sourceCard = join(temp, 'source.json');
  await writeFile(sourceCard, '{}');
  await writeFile(provider, `
    const fs = require('node:fs');
    const req = JSON.parse(fs.readFileSync(0,'utf8'));
    if (process.argv[3]) fs.appendFileSync(process.argv[3], 'x');
    const target = JSON.parse(fs.readFileSync(process.argv[2],'utf8'));
    const card = {id:'sample-review', title:'Library schedule review', head:target.head, has_stack:true};
    const data = req.operation === 'reviews.list' ? (target.head ? [card] : []) : target;
    process.stdout.write(JSON.stringify({version:1,id:req.id,data}));
  `);
  await mkdir(join(config, 'crit-team'), {recursive: true});
  await writeFile(join(config, 'crit-team', 'team.json'), JSON.stringify({
    sources:['sample'],
    plugins:{sample:{program:process.execPath, args:[provider, sourceCard], operations:['reviews.list','reviews.open']}},
  }));
  await writeFile(join(project, 'plan.md'), '# Library opening hours\n\nThe library opens on Saturday.\n');
  assert.match(await run(['doctor']), /catalog available/);
  assert.match(await run(['plugins', 'check']), /OK github/);
  await run(['plugins', 'enable', 'finish-board']);
  assert.match(await run(['plugins', 'status']), /inbox · bundled/);
  await run(['plugins', 'disable', 'inbox']);
  await assert.rejects(run(['inbox', '--port', '0']), /plugins enable inbox/);
  // Load both UI packages from a trusted checkout, using the same binary.
  for (const name of ['reactions','inbox']) {
    await cp(resolve('plugins', name), join(project, 'plugins', name), {recursive:true});
  }
  const localInbox = join(project, 'plugins', 'inbox', 'index.html');
  await writeFile(localInbox, (await readFile(localInbox, 'utf8')).replace('Crit Team Inbox', 'Sample Inbox'));
  const reactionScript = join(project, 'plugins', 'reactions', 'reactions.js');
  await writeFile(reactionScript, (await readFile(reactionScript, 'utf8')) + '\n// Choose reaction');
  await run(['plugins', 'enable', '--local', 'reactions', '--labels', '{"👍":"Useful"}']);
  await run(['plugins', 'enable', '--local', 'inbox', '--refresh', '20']);
  assert.match(await run(['plugins', 'status']), /reactions · installed/);
  await run(['doctor']);
  browser = await chromium.launch({executablePath: process.env.CRIT_TEAM_BROWSER || undefined});
  const context = await browser.newContext({locale: 'en-US'});
  const page = await context.newPage();
  const errors = [];
  const waitSnapshot = (fromInbox = true) => page.waitForURL(url =>
    /^review-[a-f0-9]{24}\.localhost$/.test(url.hostname) && url.pathname === '/' &&
    url.search === (fromInbox ? '?from-inbox=1' : ''));
  page.on('pageerror', error => errors.push(error.message));
  await context.route(/^https?:\/\//, route => {
    const host = new URL(route.request().url()).hostname;
    return ['127.0.0.1', 'localhost'].includes(host) || /^review-[a-f0-9]{24}\.localhost$/.test(host)
      ? route.continue() : route.abort();
  });
  // Legacy audio opt-in survives upgrades. Explicit disable keeps desktop alerts.
  const profile = join(config, 'crit-team', 'team.json');
  const originalProfile = await readFile(profile, 'utf8');
  await writeFile(profile, JSON.stringify({...JSON.parse(originalProfile), browser_notifications:true}));
  for (const enabled of [true, false]) {
    if (!enabled) await run(['plugins', 'disable', 'sound']);
    const legacy = start(['inbox', '--port', '0']);
    const link = await waitOutput(legacy.stdout, /http:\/\/127\.0\.0\.1:[0-9]+\/#key=[a-zA-Z0-9_-]{43}/);
    const tab = await context.newPage();
    await tab.addInitScript(() => {
      window.tones = 0;
      window.alerts = 0;
      window.Notification = class {
        static permission = 'granted';
        static async requestPermission() { return 'granted'; }
        constructor() { window.alerts++; }
      };
      window.AudioContext = class {
        state = 'running';
        currentTime = 0;
        resume() {}
        createGain() {return {gain:{setValueAtTime(){}, exponentialRampToValueAtTime(){}},connect(){}};}
        createOscillator() {return {frequency:{},connect:x=>x,start(){window.tones++;},stop(){}};}
      };
    });
    let updated = false;
    await tab.route('**/api/reviews', async route => {
      const response = await route.fetch();
      const data = await response.json();
      data.reviews = updated ? [{id:'item',title:'New document',kind:'Document',state:'assigned',plugin:'sample'}] : [];
      await route.fulfill({response, json:data});
    });
    await tab.goto(link);
    await tab.locator('#notifications').click();
    updated = true;
    await tab.locator('#refresh').click();
    await tab.getByText('New document', {exact:true}).waitFor();
    assert.deepEqual(await tab.evaluate(() => [window.alerts, window.tones]), [1, enabled ? 1 : 0]);
    await tab.close();
    legacy.kill('SIGINT');
    await processes.find(entry => entry.proc === legacy).result;
  }
  await writeFile(profile, originalProfile);
  const inbox = start(['inbox', '--port', '0']);
  const inboxLink = await waitOutput(inbox.stdout, /http:\/\/127\.0\.0\.1:[0-9]+\/#key=[a-zA-Z0-9_-]{43}/);
  const inboxLocation = new URL(inboxLink);
  inboxAuthorization = 'Bearer ' + inboxLocation.hash.slice('#key='.length);
  inboxLocation.hash = '';
  inboxURL = inboxLocation.href;
  assert.equal((await fetch(inboxURL + 'api/reviews')).status, 401);
  const sharedUI = () => page.evaluate(() => ({
    css: Array.from(document.styleSheets, sheet => sheet.href && new URL(sheet.href).pathname)
      .filter(path => ['/theme.css','/crit-palette.css','/style.css','/crit-team.css'].includes(path)),
    components: typeof window.crit?.teamUI?.divider === 'function',
  }));
  const noticePath = join(config, 'crit-team', 'available-update.json');
  const current = (await run(['--version'])).split('\n')[0].split(' ')[1];
  await writeFile(noticePath, JSON.stringify({current, version:'0.25.1-team.99',notes:'Search <details> safely.'}));
  await page.goto(inboxLink);
  assert.equal(await page.title(), 'Sample Inbox');
  await page.locator('#teamUpdate summary').click();
  await page.getByText('Search <details> safely.', {exact:true}).waitFor();
  assert.equal(await page.locator('#teamUpdate code').textContent(), 'crit-team update');
  await writeFile(noticePath, JSON.stringify({current, version:'0.25.1-team.99',notes:'Mirror',local:true}));
  await page.locator('#refresh').click();
  await page.locator('#teamUpdate code').filter({hasText:'--source'}).waitFor();
  await page.route('**/api/reviews', route => route.fulfill({status:401, body:''}), {times:1});
  await page.locator('#refresh').click();
  await page.locator('#teamUpdate').waitFor({state:'hidden'});
  await page.getByText('Open the private Inbox URL printed in your terminal.', {exact:true}).waitFor();
  await rm(noticePath);
  await page.goto('about:blank');
  await page.goto(inboxLink);
  await page.locator('#teamUpdate').waitFor({state:'hidden'});
  const inboxUI = await sharedUI();
  assert.deepEqual(inboxUI, {css:['/theme.css','/crit-palette.css','/style.css','/crit-team.css'], components:true});
  await page.waitForFunction(() => document.documentElement.dataset.critPalette);
  assert.equal(await page.locator('.header-logo').count(), 1);
  const palette = await fetch(inboxURL + 'pierre/palettes.js', {headers: {'Accept-Encoding':'identity'}});
  assert.equal(palette.status, 200);
  assert.equal(palette.headers.get('content-encoding'), null);
  await palette.text();
  assert.equal((await fetch(inboxURL + 'app.js')).status, 404);
  assert.equal((await fetch(inboxURL + 'crit-team.js')).status, 404);
  const theme = async (value, mode) => {
    await page.evaluate(settings => {
      document.cookie = 'crit-settings=' + encodeURIComponent(JSON.stringify(settings)) + ';path=/';
      window.dispatchEvent(new Event('focus'));
    }, value);
    assert.equal(await page.locator('html').getAttribute('data-crit-mode'), mode);
  };
  await theme({theme:'dark', width:'compact'}, 'dark');
  assert.equal(await page.locator('html').getAttribute('data-width'), 'compact');
  const dark = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
  await theme({theme:'light'}, 'light');
  assert.notEqual(await page.evaluate(() => getComputedStyle(document.body).backgroundColor), dark);
  await page.evaluate(() => { document.cookie = 'crit-settings=;max-age=0;path=/'; });
  await page.getByText('crit-team review --no-open plan.md', {exact: true}).waitFor();
  await page.getByText('Connect plugins', {exact: true}).click();
  const docs = await context.newPage();
  docs.on('pageerror', error => errors.push(error.message));
  const pluginNav = page.locator('#plugins nav');
  await docs.goto(new URL(await pluginNav.getByText('Plugin catalog').getAttribute('href'), inboxURL).href);
  await docs.getByRole('heading', {name:'Crit Team plugin catalog'}).waitFor();
  assert.equal(await docs.locator('html').getAttribute('lang'), 'en');
  for (const name of ['inbox','sound','reactions','github','gitlab','forgejo','documents','file-guide','finish-board']) {
    await docs.locator('pre code').filter({hasText:'crit-team plugins enable ' + name}).first().waitFor();
  }
  await context.grantPermissions(['clipboard-read','clipboard-write'], {origin:new URL(inboxURL).origin});
  const copyButton = docs.locator('pre').first().getByRole('button');
  await docs.getByRole('button', {name:'Copy', exact:true}).first().click();
  await docs.getByText('Copied', {exact:true}).waitFor();
  assert.equal(await docs.evaluate(() => navigator.clipboard.readText()), 'crit-team plugins list\ncrit-team plugins status');
  await context.clearPermissions();
  await docs.setViewportSize({width:360,height:720});
  await docs.evaluate(() => {
    Object.defineProperty(navigator.clipboard, 'writeText', {
      configurable:true,
      value:() => Promise.reject(new DOMException('Denied', 'NotAllowedError'))
    });
  });
  await copyButton.click();
  await docs.getByRole('button', {name:'Copy manually', exact:true}).waitFor();
  assert.ok(await docs.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  for (const [label, heading] of [['require isolation', 'Executable plugin isolation'], ['forgejo', 'Forgejo']]) {
    await docs.getByRole('link', {name:label,exact:true}).click();
    await docs.getByRole('heading', {name:heading,exact:true}).waitFor();
    await docs.getByRole('link', {name:'Plugin catalog',exact:true}).click();
    await docs.getByRole('heading', {name:'Crit Team plugin catalog'}).waitFor();
  }
  await docs.getByRole('link', {name:'Create a plugin',exact:true}).click();
  assert.equal(new URL(docs.url()).pathname, await pluginNav.getByText('Create a plugin').getAttribute('href'));
  await docs.getByRole('heading', {name:'Create a Crit Team plugin'}).waitFor();
  assert.equal(await docs.locator('html').getAttribute('lang'), 'en');
  await docs.locator('pre code').filter({hasText:'crit-team plugins new my-guide'}).waitFor();
  assert.ok(await docs.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await docs.getByText('← Inbox').click();
  await docs.getByText('Connect plugins', {exact:true}).waitFor();
  await docs.close();
  await page.getByText('--watch 17', {exact: true}).waitFor();
  await page.setViewportSize({width: 360, height: 720});
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
  await page.setViewportSize({width: 1280, height: 720});
  const document = start(['review', '--no-open', 'plan.md']);
  await waitOutput(document.stderr, /Started crit daemon/);
  const doc = await waitCard(card => card.title === 'plan.md');
  // Only a new CLI process sees the probe. The running Inbox keeps its original source.
  const sourceProbe = join(temp, 'list-probe');
  const probedProfile = JSON.parse(originalProfile);
  probedProfile.plugins.sample.args.push(sourceProbe);
  await writeFile(profile, JSON.stringify(probedProfile));
  await run(['team','list']);
  assert.equal(await readFile(sourceProbe,'utf8'),'x');
  const docRound = JSON.parse(await run(['team','current','--session',doc.id]));
  assert.deepEqual(docRound,{id:doc.id,generation:doc.generation,round:doc.round,base:doc.base || '',head:doc.head || '',state:'open'});
  await assert.rejects(run(['team','current','--session','../unknown']));
  assert.equal(await readFile(sourceProbe,'utf8'),'x');
  await writeFile(profile, originalProfile);
  await page.reload();
  await page.getByRole('link', {name: 'plan.md', exact:true}).waitFor();
  await page.locator('#mine .pin').click();
  await page.reload();
  await page.locator('#mine .rank[data-level="0"]').waitFor();
  const pinnedTab = await context.newPage();
  await pinnedTab.goto(inboxURL);
  await pinnedTab.locator('#mine .rank[data-level="0"]').waitFor();
  await pinnedTab.locator('#mine .pin').click();
  await pinnedTab.close();
  await page.locator('#mine .rank[data-level="5"]').waitFor();
  await page.keyboard.press('j');
  assert.equal(await page.locator(':focus').innerText(), 'plan.md');
  const secondTab = await context.newPage();
  await secondTab.goto(doc.url);
  await secondTab.locator('#teamInboxLink').click();
  await secondTab.getByRole('link', {name: 'plan.md', exact:true}).waitFor();
  await secondTab.close();
  const docReceipt = await finish(page, doc.url, doc);
  assert.equal(docReceipt.result.approved, true);
  assert.equal(docReceipt.round, doc.round);
  assert.match(docReceipt.result.next_command, /^crit-team --session /);
  await readFile(env.CRIT_TEAM_TEST_OWN_HOOK);
  await assert.rejects(readFile(env.CRIT_TEAM_TEST_OLD_HOOK));
  assert.equal((await processes.find(({proc}) => proc === document).result)[0], 0);
  const board = join(config, 'crit-team', 'catalog', 'finish-board', 'data', 'decisions.md');
  for (let n = 0; n < 60 && !(await readFile(board, 'utf8').catch(() => '')); n++) {
    await new Promise(done => setTimeout(done, 100));
  }
  const readyEvent = async card => {
    const eventDir = join(board, '..');
    for (let n = 0; n < 60; n++) {
      for (const file of (await readdir(eventDir)).filter(name => name.startsWith('ready-'))) {
        const event = JSON.parse(await readFile(join(eventDir, file), 'utf8'));
        if (event.card.id === card.id && event.card.generation === card.generation && event.card.round === card.round) {
          assert.equal(event.kind,'review.ready');
          return event;
        }
      }
      await new Promise(done => setTimeout(done, 100));
    }
    throw Error('Missing ready event for the requested round');
  };
  const decisions = await readFile(board, 'utf8');
  assert.match(decisions, /approved/);
  assert.ok(decisions.includes('round ' + docReceipt.round + '  plan.md'));
  const afterApproval = start(continueArgs(docReceipt));
  const approvedNextRound = await waitCard(card => card.id === doc.id && card.round === doc.round + 1);
  assert.notEqual(approvedNextRound.generation, doc.generation);
  await run(['stop', '--all']);
  await processes.find(({proc}) => proc === afterApproval).result;

  await writeFile(join(bin, 'answer-review'), '#!/bin/sh\ncat >/dev/null\necho "Example private answer."\n', {mode:0o700});
  await writeFile(join(config, 'crit-team', 'config.json'), JSON.stringify({ignore_patterns:['ignored.log'],agent_cmd:'answer-review'}));
  await git('init', '-q', '--initial-branch=main');
  await git('config', 'user.name', 'Example Author');
  await git('config', 'user.email', 'author@example.invalid');
  await git('add', 'plan.md');
  await git('commit', '-qm', 'Add library hours');
  const base = await git('rev-parse', 'HEAD');
  await writeFile(join(project, 'plan.md'), '# Library opening hours\n\nThe library opens on Sunday.\n');
  await writeFile(join(project,'ignored.log'), 'Local log');
  await git('add', 'ignored.log');
  await git('commit', '-qam', 'Move opening to Sunday');
  await run(['privacy','allow','.']);
  const head = await git('rev-parse', 'HEAD');
  const url = await run(['team', 'open', '--repo', project, '--base', base, '--head', head]);
  const first = await waitCard(card => card.head === head);
  const before = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR1sAAAAASUVORK5CYII=';
  const after = await page.evaluate(() => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 2;
    return canvas.toDataURL('image/png');
  });
  assert.notEqual(before, after);
  const author = ['team','guide','--session',first.id];
  const draft = JSON.parse(await run([...author,'--export']));
  assert.ok(draft.context.diff.includes('Sunday'));
  const story = draft.story;
  const draftFile = join(temp,'guide.json');
  const apply = [...author,'--apply',draftFile];
  await writeFile(draftFile, JSON.stringify({revision:draft.revision,story:{}}));
  await assert.rejects(run(apply), /prologue/);
  const proposal = {path:'plan.md', side:'new', line:3, body:'Check Sunday hours on holidays.'};
  story.prologue.review_drafts = [{...proposal, line:777}];
  await writeFile(draftFile, JSON.stringify({revision:draft.revision,story}));
  await assert.rejects(run(apply), /review_drafts/);
  const invalidStory = await fetch(first.url + '/api/story', {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({story}),
  });
  assert.equal(invalidStory.status, 422);
  assert.match(invalidStory.headers.get('x-story-ingest-error'), /review_drafts/);
  story.prologue.review_drafts = [proposal];
  story.prologue.diagram = 'flowchart LR\n  A[Check] --> B[Open]';
  story.chapters[0].comparison = {before: 'Saturday', after: 'Sunday'};
  story.chapters[0].screenshots = {before, after, focus: [10, 10, 50, 50]};
  story.chapters.push({id:'visual', title:'Screens only', hunk_refs:[],
    comparison:story.chapters[0].comparison, screenshots:story.chapters[0].screenshots});
  await writeFile(draftFile, JSON.stringify({revision:draft.revision,story}));
  await run(apply);
  await assert.rejects(run(apply), /Export a fresh draft/);
  const updated = JSON.parse(await run([...author,'--export']));
  assert.notEqual(updated.revision, draft.revision);
  assert.equal(updated.story.chapters[0].comparison.after, 'Sunday');
  await writeFile(draftFile, JSON.stringify(updated));
  await run(apply);
  const repeated = JSON.parse(await run([...author,'--export']));
  assert.equal(repeated.story.support.filter(group => group.reason === 'ignored').length, 1);
  assert.equal(repeated.story.support[0].hunk_refs.length, 1);
  await page.goto(url);
  await page.getByRole('button', {name: /Documentation · plan.md/}).first().waitFor();
  assert.deepEqual(await sharedUI(), inboxUI);
  const reviewSize = page.viewportSize();
  for (const width of [375, 768, 900, 1100, 1280]) {
    await page.setViewportSize({width, height:800});
    const finishButton = page.locator('#finishBtn');
    await finishButton.click({trial:true});
    assert.ok(await finishButton.evaluate(button => {
      const rect = button.getBoundingClientRect();
      return rect.width > 0 && rect.height > 0 && rect.left >= 0 && rect.right <= innerWidth &&
        rect.top >= 0 && rect.bottom <= innerHeight;
    }), 'Finish remains reachable at width ' + width);
  }
  await page.setViewportSize(reviewSize);
  await page.locator('.crit-story-prologue .crit-render svg').first().waitFor();
  await page.getByRole('button', {name:'Start review', exact:true}).waitFor();
  await page.getByRole('button', {name:'Comment on overview'}).click();
  const overviewDraft = page.getByRole('textbox', {name:'Overview comment'});
  await overviewDraft.fill('Keep this overview.');
  await page.locator('#teamMore').click();
  await page.locator('#teamGuideButton').click();
  await page.getByText('Save or discard your draft first.', {exact:true}).first().waitFor();
  assert.equal(await overviewDraft.inputValue(), 'Keep this overview.');
  await overviewDraft.fill('');
  await overviewDraft.press('Escape');
  await overviewDraft.waitFor({state:'detached'});
  await page.keyboard.press('Shift+J');
  await page.getByText('Saturday', {exact: true}).first().waitFor();
  await page.getByRole('img', {name: 'Before: Saturday'}).waitFor();
  await page.waitForFunction(() => document.querySelector('.crit-visual__image')?.naturalWidth > 0);
  const group = page.locator('.crit-story-file-group').first();
  const suggestion = group.locator('.crit-team-proposal').filter({hasText:proposal.body});
  await suggestion.waitFor({timeout:5000});
  // Switching the base can keep the same path, side and line number.
  const changedBase = await context.newPage();
  await changedBase.route('**/api/session*', async route => {
    const response = await route.fetch();
    const data = await response.json();
    await route.fulfill({response, json:{...data, base_ref:head}});
  });
  await changedBase.goto(page.url());
  await changedBase.locator('.crit-story-file-group code[data-additions]').first().waitFor();
  assert.equal(await changedBase.locator('.crit-team-proposal').count(), 0);
  await changedBase.unroute('**/api/session*');
  await changedBase.reload();
  await changedBase.locator('.crit-team-proposal').first().waitFor({timeout:5000});
  await changedBase.close();

  // A reimport can reuse chapter IDs even when the picture and title change.
  await page.getByRole('button', {name:'Comment on before screenshot'}).click();
  const priorDraft = page.getByRole('textbox', {name:'Screenshot comment'});
  await priorDraft.fill('Saved on the original picture.');
  const picturePost = page.waitForResponse(r => r.url().endsWith('/api/comments') && r.request().method() === 'POST');
  await priorDraft.press('Control+Enter');
  const pictureComment = await (await picturePost).json();
  const attachedNote = page.locator('.crit-team-notes [data-team-thread="' + pictureComment.id + '"]');
  await attachedNote.waitFor({timeout:5000});
  await page.getByRole('button', {name:'Comment on before screenshot'}).click();
  await priorDraft.fill('Keep the original screenshot note.');
  const revised = repeated.story.chapters[0];
  const previousLine = {...proposal, side:'old', body:'Check Saturday hours.'};
  repeated.story.prologue.review_drafts.push(previousLine);
  revised.title = 'Revised library hours';
  revised.screenshots = {before:after, after:before};
  await writeFile(draftFile, JSON.stringify(repeated));
  await run(apply);
  await page.getByText(revised.title, {exact:true}).first().waitFor({state:'attached', timeout:7000});
  await page.locator('#finishBtn').click();
  const unsent = page.getByRole('region', {name:'Unsent comment'});
  await unsent.waitFor({timeout:5000});
  assert.equal(await unsent.locator('textarea').inputValue(), 'Keep the original screenshot note.');
  await unsent.getByRole('button', {name:'Discard draft'}).click();
  assert.equal(await attachedNote.count(), 0);
  const retained = await (await fetch(first.url + '/api/comments')).json();
  assert.ok(retained.some(c => c.id === pictureComment.id && c.body.includes('Saved on the original picture.')));
  assert.ok((await fetch(first.url + '/api/review-comment/' + pictureComment.id, {method:'DELETE'})).ok);
  await page.getByRole('button', {name:'Comment on before screenshot'}).click();
  assert.equal(await priorDraft.inputValue(), '');
  await priorDraft.press('Escape');
  await priorDraft.waitFor({state:'detached'});
  await suggestion.getByRole('button', {name:'Skip'}).click({timeout:5000});
  await suggestion.waitFor({state:'detached'});
  await page.locator('[data-story-target="overview"]').first().click();
  await page.getByRole('button', {name:/Restore skipped/}).click();
  await page.getByRole('button', {name:'plan.md:3 · new'}).click();
  const savedComment = () => page.waitForResponse(r => r.url().includes('/api/file/comments?') && r.request().method() === 'POST');
  const narrow = await browser.newPage({locale:'ru-RU', viewport:{width:375, height:680}});
  await narrow.goto(page.url());
  await narrow.getByRole('button', {name:'Request on file'}).first().waitFor({timeout:6000});
  assert.equal(await narrow.locator('html').getAttribute('lang'), 'en');
  await narrow.locator('#settingsToggle').click();
  await narrow.locator('#settingsLanguage select').selectOption('ru');
  await narrow.locator('html[lang=ru]').waitFor();
  await narrow.evaluate(() => document.fonts.ready);
  await narrow.getByRole('button', {name:'Просьба по файлу'}).first().scrollIntoViewIfNeeded();
  await narrow.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  await narrow.getByRole('button', {name:'Просьба по файлу'}).first().click({timeout:6000});
  const localized = narrow.locator('.crit-team-menu');
  await localized.getByText('Покрой этот сценарий тестами').waitFor();
  assert.ok(await localized.evaluate(el => {
    const rect = el.getBoundingClientRect();
    return rect.left >= 0 && rect.top >= 0 && rect.right <= innerWidth && rect.bottom <= innerHeight;
  }));
  await narrow.keyboard.press('Escape');
  await narrow.close();
  const translated = await context.newPage();
  await translated.goto(inboxURL);
  await translated.locator('html[lang=ru] .crit-language').selectOption('en');
  await translated.locator('html[lang=en] .crit-language').waitFor();
  await translated.close();
  const accepted = savedComment();
  await suggestion.getByRole('button', {name:'Add to review'}).click();
  const acceptedComment = await (await accepted).json();
  assert.equal(acceptedComment.body, proposal.body);
  assert.equal(acceptedComment.agent_only, undefined);
  const oldProposal = group.locator('.crit-team-proposal').filter({hasText:previousLine.body});
  const oldSaved = savedComment();
  await oldProposal.getByRole('button', {name:'Add to review'}).click();
  const originalLine = await (await oldSaved).json();
  assert.equal(originalLine.body, previousLine.body);
  assert.equal(originalLine.side, 'old');
  assert.equal(originalLine.start_line, 3);
  assert.equal(originalLine.end_line, 3);
  await suggestion.waitFor({state:'detached'});
  const menu = page.locator('.crit-team-menu');
  const trigger = group.locator('summary .crit-team-request').first();
  await trigger.click();
  assert.equal(await menu.getByRole('menuitem').count(), 7);
  await page.keyboard.press('ArrowUp');
  assert.match(await menu.locator(':focus').innerText(), /Remove this change/);
  await page.keyboard.press('Home');
  await page.keyboard.press('Escape');
  assert.ok(await trigger.evaluate(el => el === document.activeElement));
  await trigger.click();
  const requested = savedComment();
  await menu.getByText('Suggest alternatives').click();
  const fileRequest = await (await requested).json();
  assert.equal(fileRequest.scope, 'file');
  assert.equal(fileRequest.agent_only, true);
  const question = group.locator('.file-comments').getByRole('button',{name:'Ask agent',exact:true});
  // The actual command cannot reply until the tab which asked has closed.
  await writeFile(join(bin, 'answer-review'), '#!/bin/sh\ncat >/dev/null\nwhile [ ! -f "$HOME/release-answer" ]; do sleep .05; done\necho "Example private answer."\n', {mode:0o700});
  const sender = await context.newPage();
  await sender.goto(url);
  await sender.locator('#commentCount').click();
  const answering = sender.waitForResponse(r => r.url().endsWith('/api/team/ask'));
  await sender.locator('#commentsPanelBody').getByRole('button',{name:'Ask agent',exact:true}).click();
  assert.equal((await answering).status(),202);
  const askReceipt = sender.getByRole('dialog',{name:'Question sent to the agent'});
  await askReceipt.getByRole('timer').waitFor({timeout:2000});
  assert.equal(await sender.locator('#headerNotify').textContent(),'');
  await sender.close();
  await writeFile(join(home, 'release-answer'), '1');
  await page.bringToFront();
  await group.locator('.file-comments').getByText('Example private answer.').first().waitFor();
  assert.equal(await question.count(),0);
  assert.equal(await page.locator('#headerNotify').textContent(),'Round #2');
  const mirror = await context.newPage();
  await mirror.goto(url);
  await mirror.locator('#commentsPanelBody .comment-reply').filter({hasText:'Example private answer.'}).getByText('R2').waitFor({timeout:5000});
  await mirror.close();
  const fileReaction = group.locator('.file-comments .crit-team-reaction').first();
  const savedReaction = () => page.waitForResponse(r => r.url().endsWith('/api/team/reaction'));
  await page.route('**/api/team/reaction', route => route.fulfill({status:503}), {times:1});
  await fileReaction.click();
  const failed = savedReaction();
  await menu.getByText('Useful').click();
  assert.equal((await failed).status(), 503);
  await page.getByText('Could not save reaction.', {exact:true}).first().waitFor();
  assert.equal(await fileReaction.getAttribute('data-selected'), '');
  await fileReaction.click();
  const custom = savedReaction();
  await menu.getByText('Useful').click();
  assert.equal((await (await custom).json()).reaction, '👍');
  await group.locator('.file-comments [data-selected="👍"]').first().click();
  const cleared = savedReaction();
  await menu.getByText('Remove reaction').click();
  assert.equal((await (await cleared).json()).reaction, '');
  await group.locator('code[data-deletions] [data-content] > [data-line="3"]').hover();
  await page.locator('.crit-team-hover').click({timeout:4000});
  const oldRequest = savedComment();
  await menu.getByText('Explain why this code is needed').click();
  const oldLine = await (await oldRequest).json();
  assert.equal(oldLine.agent_only, true);
  assert.equal(oldLine.side, 'old');
  assert.equal(oldLine.start_line, 3);
  for (const scope of ['file', 'line']) {
    if (scope === 'file') await group.getByRole('button', {name:'Add file-level comment'}).click();
    else {
      await group.locator('code[data-additions] [data-content] > [data-line="3"]').hover();
      await group.locator('[data-utility-button]').first().click();
    }
    const input = group.locator('.comment-form textarea');
    await input.fill('Draft for ' + scope);
    await input.evaluate(node => node.setSelectionRange(1, 4));
    for (const [width, mode] of [[390,'unified'], [reviewSize.width,'additions']]) {
      await page.setViewportSize({width,height:reviewSize.height});
      await group.locator('code[data-' + mode + ']').first().waitFor();
      assert.equal(await input.inputValue(), 'Draft for ' + scope);
      assert.deepEqual(await input.evaluate(node =>
        [node.matches(':focus'), node.selectionStart, node.selectionEnd]), [true,1,4]);
    }
    if (scope === 'line') {
      await group.locator('.comment-form .crit-team-request').click();
      const withDetails = savedComment();
      await menu.getByText('Add tests for this scenario').click();
      const line = await (await withDetails).json();
      assert.equal(line.body, '🧪 Add tests for this scenario\n\nDraft for line');
      assert.equal(line.end_line, 3);
      assert.equal(line.agent_only, true);
    } else {
      await input.fill('');
      await input.press('Escape');
    }
    await input.waitFor({state:'detached'});
  }
  await page.getByRole('button', {name:'Comment on before screenshot'}).click();
  const resizeDraft = page.getByRole('textbox', {name:'Screenshot comment'});
  await resizeDraft.fill('Keep this draft');
  await page.setViewportSize({width:390,height:844});
  await page.locator('.crit-story-file-group code[data-unified]').first().waitFor();
  await page.setViewportSize(reviewSize);
  await page.locator('.crit-story-file-group code[data-additions]').first().waitFor();
  assert.equal(await resizeDraft.inputValue(), 'Keep this draft');
  await resizeDraft.fill('');
  await resizeDraft.press('Escape');
  await resizeDraft.waitFor({state:'detached'});
  for (const [label, expected] of Object.entries(revised.screenshots)) {
    await page.getByRole('button', {name:'Enlarge ' + label + ' screenshot'}).click();
    const enlarged = page.locator('.crit-visual__zoom img');
    await enlarged.waitFor();
    assert.equal(await page.locator('dialog[open]').count(), 0);
    assert.equal(await enlarged.getAttribute('src'), expected);
    await enlarged.evaluate(image => image.decode());
    await page.keyboard.press('Escape');
    await page.locator('.crit-visual__zoom').waitFor({state:'detached'});
  }
  await page.getByRole('button',{name:'Mark chapter viewed', exact:true}).click();
  await page.locator('[data-story-target="overview"]').first().click();
  await page.getByText('1 of 1 sections reviewed', {exact:true}).waitFor();
  assert.equal(await page.locator('.crit-guide-progress button').count(), 0);
  for (const id of ['visual', 'support']) {
    await page.locator('.crit-story-toc [data-story-target="' + id + '"]').click();
    await page.locator('#crit-story-view-' + id).waitFor();
    await page.locator('[data-story-target="overview"]').first().click();
  }
  await page.keyboard.press('Shift+J');
  await page.getByRole('button', {name: 'Comment on after screenshot'}).click();
  const draftInput = page.getByRole('textbox', {name: 'Screenshot comment'});
  await draftInput.fill('Confirm the Sunday time.');
  assert.ok(await page.locator('.crit-visual .comment-form .btn-primary').isVisible());
  await page.keyboard.press('Escape');
  const discard = page.getByRole('dialog', {name:'Discard comment?'});
  await discard.getByRole('button', {name:'Cancel'}).click();
  await discard.waitFor({state:'detached'});
  assert.equal(await draftInput.inputValue(), 'Confirm the Sunday time.');
  const chapterTitle = await page.locator('.crit-story-chapter__heading h2').innerText();
  let releaseUpload;
  const gate = new Promise(resolve => { releaseUpload = resolve; });
  await page.route('**/api/attachments', async route => {
    await gate;
    await route.fulfill({json:{url:'/attachments/sample.png',original_filename:'note.png'}});
  }, {times:1});
  try {
    await draftInput.evaluate(input => {
      input.setSelectionRange(input.value.length, input.value.length);
      const data = new DataTransfer();
      data.items.add(new File(['fixture'], 'note.png', {type:'image/png'}));
      input.dispatchEvent(new ClipboardEvent('paste', {clipboardData:data, cancelable:true}));
    });
    assert.ok(await page.getByRole('button', {name:'Uploading image…'}).isDisabled());
    await draftInput.press('Control+Enter');
    assert.equal((await (await fetch(first.url + '/api/comments')).json()).length, 0);
  } finally { releaseUpload(); }
  await page.waitForFunction(() => document.querySelector('.crit-visual textarea')?.value.includes('/attachments/sample.png'));
  const sent = page.waitForResponse(response => response.url().endsWith('/api/comments') && response.request().method() === 'POST');
  await page.getByRole('button', {name: 'Add comment', exact: true}).last().click();
  assert.ok((await sent).ok());
  const comments = await (await fetch(first.url + '/api/comments')).json();
  assert.equal(comments.length, 1);
  assert.equal(comments[0].body, 'After screenshot · ' + chapterTitle +
    '\n\nConfirm the Sunday time.![note.png](/attachments/sample.png)');
  // Switching packages must also affect a running review after a reload.
  const teamConfig = async () => (await fetch(first.url + '/api/team/config')).json();
  assert.deepEqual((await teamConfig()).reactions, {'👍':'Useful'});
  assert.match(await (await fetch(first.url + '/api/team/reactions.js')).text(), /Choose reaction/);
  await run(['plugins', 'disable', 'reactions']);
  assert.equal((await teamConfig()).reactions, undefined);
  assert.equal((await teamConfig()).inbox, inboxURL);
  assert.equal((await fetch(first.url + '/api/team/reactions.js')).status, 404);
  assert.equal((await fetch(first.url + '/api/team/reaction', {
    method:'PUT', headers:{'Content-Type':'application/json'},
    body:JSON.stringify({id:comments[0].id, reaction:''}),
  })).status, 404);
  const dictionary = join(project, 'plugins', 'reactions', 'defaults.json');
  const defaults = JSON.parse(await readFile(dictionary, 'utf8'));
  await writeFile(dictionary, JSON.stringify({...defaults, '⭐':'Keep this'}));
  await run(['plugins', 'enable', '--local', 'reactions', '--labels', 'default']);
  assert.equal((await teamConfig()).custom_reactions, true);
  await run(['plugins', 'enable', 'reactions', '--labels', 'default']);
  assert.equal((await teamConfig()).custom_reactions, false);
  assert.ok(Object.keys((await teamConfig()).reactions).length > 1);
  assert.equal((await fetch(first.url + '/api/team/reactions.js')).status, 200);
  const reaction = await fetch(first.url + '/api/team/reaction', {
    method: 'PUT', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({id: comments[0].id, reaction: '👍'}),
  });
  assert.equal(reaction.status, 200);
  const reply = await fetch(first.url + '/api/review-comment/' + comments[0].id + '/replies', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({body: 'Added the time.', author: 'Example Author'}),
  });
  assert.ok(reply.ok, await reply.text());
  await run(['plugins', 'disable', 'inbox']);
  assert.equal((await teamConfig()).inbox, undefined);
  assert.ok((await teamConfig()).reactions['👍']);
  await page.goto(first.url);
  await page.locator('.crit-team-reaction').first().waitFor({state:'attached'});
  const showReplies = async () => {
    if (!await page.locator('#commentsPanel').isVisible() ||
        await page.locator('#commentsPanel.comments-panel-hidden').count()) await page.locator('#commentCount').click();
    const expand = page.locator('#commentsPanelExpandAll');
    if (await expand.isVisible() && await expand.innerText() === 'Expand all') await expand.click();
    // Opening the sidebar and scrolling to a reply both move the menu anchor.
    await page.locator('#commentsPanel').evaluate(async panel => {
      await Promise.allSettled(panel.getAnimations().map(anim => anim.finished));
      panel.querySelector('.reply-actions .crit-team-reaction')?.scrollIntoView({block:'center', behavior:'instant'});
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
  };
  await showReplies();
  const replyReaction = page.locator('#commentsPanel .reply-actions .crit-team-reaction').first();
  await replyReaction.click({timeout:5000});
  const [onReply] = await Promise.all([
    savedReaction(), menu.getByText('Rewrite in my style').click(),
  ]);
  assert.equal((await onReply.json()).reaction, '✍️');
  assert.equal(await page.locator('#teamInboxLink').isVisible(), false);
  await run(['plugins', 'disable', 'reactions']);
  await page.reload();
  await page.getByRole('button', {name:'Finish Review', exact:true}).waitFor();
  assert.equal(await page.locator('.crit-team-reaction').count(), 0);
  await page.keyboard.press('Shift+J');
  await page.locator('.crit-story-file-group').first().waitFor();
  assert.equal(await page.locator('.crit-team-request').count(), 0);
  await run(['plugins', 'enable', 'inbox']);
  await run(['plugins', 'enable', 'reactions']);
  const firstReceipt = await finish(page, first.url, first, true);
  assert.equal(firstReceipt.result.approved, false);
  assert.ok(firstReceipt.result.comments.some(c => c.agent_only && c.side === 'old' && c.start_line === 3));
  assert.ok(firstReceipt.result.comments.some(c => c.replies?.[0]?.reaction === '✍️'));
  assert.equal(firstReceipt.review.review_comments[0].reaction, '👍');
  assert.equal(firstReceipt.review.review_comments[0].replies[0].reaction_label, 'Rewrite in my style');
  assert.equal(firstReceipt.review.files['plan.md'].comments.filter(c => c.body === proposal.body).length, 1);
  assert.equal(firstReceipt.review.review_comments[0].replies[0].body, 'Added the time.');
  const duplicate = await fetch(first.url + '/api/finish', {method: 'POST'});
  assert.equal(duplicate.status, 200);
  assert.deepEqual(await duplicate.json(), firstReceipt.result);
  const lateComment = await fetch(first.url + '/api/comments', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({body: 'These notes belong to the next round.'}),
  });
  assert.equal(lateComment.status, 201);
  const conflict = await fetch(first.url + '/api/finish', {method: 'POST'});
  assert.equal(conflict.status, 409);
  assert.match((await conflict.json()).error, /Start a new round/);

  await writeFile(join(project, 'plan.md'), '# Library opening hours\n\nThe library opens Sunday at ten.\n');
  await git('commit', '-qam', 'Specify the opening time');
  const next = await git('rev-parse', 'HEAD');
  await run(['team', 'open', '--repo', project, '--base', base, '--head', next, '--previous', head, '--previous-base', base]);
  const delta = await waitCard(card => card.head === next);
  assert.equal(delta.base, head);
  const deltaInfo = await (await fetch(delta.url + '/api/session')).json();
  assert.equal(deltaInfo.review_comments[0]?.replies[0]?.body, 'Added the time.');
  assert.equal(deltaInfo.review_comments[0]?.reaction, '👍');
  await page.goto(delta.url);
  await page.getByRole('button', {name: 'Finish Review', exact: true}).waitFor();
  await page.locator('#teamMore').waitFor();
  const chatDialog = page.getByRole('dialog', {name:'Finish review?'});
  await page.locator('#teamMore').click();
  await page.locator('#teamChatButton').click();
  await chatDialog.waitFor();
  assert.equal(await chatDialog.locator(':focus').innerText(), 'Cancel');
  await page.keyboard.press('Escape');
  await chatDialog.waitFor({state:'detached'});
  assert.ok(await page.locator('#teamChatButton').isEnabled());
  // Finish must wait for the pending reaction, even via the chat shortcut.
  await showReplies();
  let releaseReaction;
  const blocked = new Promise(resolve => { releaseReaction = resolve; });
  await page.route('**/api/team/reaction', async route => {
    await blocked;
    await route.continue();
  }, {times:1});
  await replyReaction.click({timeout:5000});
  await Promise.all([
    page.waitForRequest('**/api/team/reaction'), menu.getByText('Remove reaction').click(),
  ]);
  let sentFinish = false;
  page.on('request', request => { if (request.url().includes('/api/finish?feedback=chat')) sentFinish = true; });
  const discussed = page.waitForResponse(response => response.url().endsWith('/api/finish?feedback=chat'));
  await page.locator('#teamMore').click();
  await page.locator('#teamChatButton').click();
  await chatDialog.getByRole('button', {name:'Finish review'}).click();
  await page.waitForTimeout(150);
  releaseReaction();
  assert.equal(sentFinish, false);
  assert.ok((await discussed).ok());
  const result = JSON.parse(await run(['team', 'result', '--session', delta.id,
    '--generation', delta.generation, '--round', String(delta.round)]));
  assert.equal(result.result.feedback_source, 'chat');
  assert.equal(result.review.review_comments[0].replies[0].reaction, undefined);
  assert.equal(result.review.review_comments[0].replies[0].reaction_label, undefined);
  assert.equal(result.result.approved, false);
  // The catalog must preserve the configured source and produce a valid Story.
  await run(['plugins', 'enable', 'file-guide']);
  // An Inbox-launched review uses its own authenticated browser origin.
  await writeFile(sourceCard, JSON.stringify({repository:project, base, head, full_base:base,
    discussions:[{path:'plan.md',line:3,messages:[{body:'Does this cover Sundays?'}]}]}));
  await page.goto(inboxURL);
  const assigned = page.locator('li').filter({hasText:'Library schedule review'});
  await assigned.waitFor();
  await page.keyboard.press('ArrowRight');
  assert.equal(await page.locator(':focus').innerText(), 'Library schedule review');
  await page.keyboard.press('j');
  assert.equal(await page.locator(':focus').innerText(), 'View full stack');
  await page.keyboard.press('k');
  assert.equal(await page.locator(':focus').innerText(), 'Library schedule review');
  await page.getByRole('button', {name:'Search and filter'}).click();
  await page.getByRole('button', {name:/^Incoming/}).click();
  await page.keyboard.press('/');
  const search = page.getByRole('searchbox');
  await page.keyboard.type('missingjk');
  await page.getByText(/No matching reviews/).waitFor();
  assert.equal(await search.inputValue(), 'missingjk');
  await page.keyboard.press('Escape');
  await assigned.waitFor();
  await page.setViewportSize({width:375,height:720});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await page.setViewportSize({width:1280,height:800});
  await assigned.getByRole('button', {name:'Library schedule review', exact:true}).click();
  await waitSnapshot();
  const layerID = await page.evaluate(async () => (await (await fetch('/api/team/card')).json()).id);
  await page.goBack();
  await assigned.waitFor();
  // Hold a background list response until after the open request fails.
  const waitRefresh = () => page.waitForFunction(() => !document.getElementById('refresh').hasAttribute('aria-disabled'));
  await waitRefresh();
  await page.evaluate(() => {
    const original = window.fetch;
    const gate = new Promise(resolve => { window.releaseReviews = resolve; });
    window.fetch = async (...args) => {
      const response = await original(...args);
      if (args[0] === '/api/reviews') {
        window.fetch = original;
        window.listReady = true;
        await gate;
      }
      return response;
    };
    window.dispatchEvent(new PageTransitionEvent('pageshow', {persisted:true}));
  });
  await page.waitForFunction(() => window.listReady);
  const stackAction = assigned.getByRole('button', {name:'View full stack'});
  const explanation = page.getByText(/no longer includes the current parent/);
  await page.route('**/api/open', route => route.fulfill({status:409, body:'plugin returned stack_changed'}), {times:1});
  try {
    await stackAction.click();
    await explanation.waitFor();
    await stackAction.waitFor({state:'hidden'});
  } finally {
    await page.evaluate(() => window.releaseReviews());
  }
  await waitRefresh();
  assert.ok(await explanation.isVisible());
  assert.equal(await stackAction.count(), 0);
  await page.getByRole('button', {name:'Refresh'}).click();
  await explanation.waitFor({state:'hidden'});
  await stackAction.click();
  await waitSnapshot();
  assert.equal(await page.evaluate(async () => (await (await fetch('/api/team/card')).json()).id), layerID);
  const managed = await page.evaluate(async () => {
    const response = await fetch('/api/team/card');
    if (!response.ok) throw Error(await response.text());
    return response.json();
  });
  assert.equal(managed.head, head);
  const generated = await page.evaluate(async () => (await fetch('/api/story')).json());
  assert.equal(generated.chapters[0].title, 'plan.md');
  await page.getByRole('button', {name:'Start review', exact:true}).click();
  const chapterThreads = page.locator('#storyPane .crit-team-discussions');
  await chapterThreads.locator('.crit-story-divider .comments-panel-count-badge').first().waitFor();
  const collapse = chapterThreads.locator('.comment-collapse-btn').first();
  await collapse.click();
  await chapterThreads.locator('.comment-body').first().waitFor({state:'hidden'});
  await collapse.click();
  await chapterThreads.getByText('Does this cover Sundays?', {exact:true}).first().waitFor();
  const storyPost = () => page.waitForResponse(r => r.url().endsWith('/api/comments') && r.request().method() === 'POST');
  await page.getByRole('button', {name:'Ask the agent about this message'}).first().click();
  const privateNote = storyPost();
  await menu.getByText('Draft a reply in my style').click();
  const note = await (await privateNote).json();
  assert.equal(note.agent_only, true);
  assert.match(note.body, /plan.md:3 · message 1/);
  const chapter = page.getByRole('textbox', {name:'Chapter comment'});
  await page.getByRole('button', {name:'Comment on chapter'}).click();
  await chapter.fill('Check the holiday schedule.');
  await page.locator('[data-story-target="overview"]').first().click();
  await page.locator('#finishBtn').click();
  await chapter.waitFor({timeout:5000});
  assert.equal(await chapter.inputValue(), 'Check the holiday schedule.');
  const chapterPosted = storyPost();
  await chapter.press('Control+Enter');
  const posted = await (await chapterPosted).json();
  assert.equal(posted.story_ref, note.story_ref);
  assert.equal(posted.agent_only, undefined);
  const thread = page.locator('.crit-team-notes [data-team-thread="' + posted.id + '"]');
  await thread.locator('.reply-input').click();
  await thread.locator('.reply-textarea').fill('Also check Sundays.');
  let completeAttachment;
  const attachment = new Promise(resolve => { completeAttachment = resolve; });
  await page.route('**/api/attachments', async route => {
    await attachment;
    await route.fulfill({json:{url:'/attachments/sample.png', original_filename:'note.png'}});
  }, {times:1});
  const replyInput = thread.locator('.reply-textarea');
  try {
    await replyInput.evaluate(input => {
      input.setSelectionRange(input.value.length, input.value.length);
      const data = new DataTransfer();
      data.items.add(new File(['fixture'], 'note.png', {type:'image/png'}));
      input.dispatchEvent(new ClipboardEvent('paste', {clipboardData:data, cancelable:true}));
    });
    await replyInput.press('Control+Enter');
    await page.getByText('Wait for the upload.', {exact:true}).first().waitFor({timeout:5000});
    await thread.locator('.comment-collapse-btn').click();
    await page.locator('[data-story-target="overview"]').first().click();
    await page.locator('#finishBtn').click();
    await thread.locator('.reply-textarea:focus').waitFor({timeout:5000});
    assert.match(await replyInput.inputValue(), /crit-pending/);
  } finally { completeAttachment(); }
  await page.waitForFunction(() => Array.from(document.querySelectorAll('.crit-team-notes .reply-textarea'))
    .some(field => field.value.includes('/attachments/sample.png')), null, {timeout:5000});
  const replySent = page.waitForRequest(r => r.url().endsWith('/replies') && r.method() === 'POST');
  await replyInput.press('Control+Enter');
  assert.equal((await replySent).postDataJSON().body, 'Also check Sundays.![note.png](/attachments/sample.png)');
  await thread.locator('.reply-body').first().waitFor({timeout:5000});
  await thread.locator('.reply-actions [title="Edit"]').click();
  const edited = thread.locator('.comment-reply .comment-textarea');
  await edited.fill('Preserve the edited reply.');
  await page.locator('[data-story-target="overview"]').first().click();
  await page.locator('#teamMore').click();
  await page.locator('#teamGuideButton').click();
  await edited.waitFor({timeout:5000});
  assert.equal(await edited.inputValue(), 'Preserve the edited reply.');
  await page.route('**/api/review-comment/*/replies/*', route => route.fulfill({status:503}), {times:1});
  await edited.press('Control+Enter');
  await page.getByText('Failed to edit reply', {exact:true}).first().waitFor({timeout:5000});
  await page.locator('#teamMore').click();
  await page.locator('#teamGuideButton').click();
  assert.equal(await edited.inputValue(), 'Preserve the edited reply.');
  await edited.press('Control+Enter');
  await thread.getByText('Preserve the edited reply.', {exact:true}).waitFor({timeout:5000});
  const direct = new URL(page.url());
  direct.hostname = '127.0.0.1';
  direct.hash = '';
  direct.pathname = '/api/team/card';
  assert.equal((await fetch(direct)).status, 401);
  const listing = JSON.parse(await run(['team', 'list']));
  assert.ok(listing.reviews.some(card => card.id === managed.id));
  assert.ok(listing.reviews.every(card => !card.url));
  const managedComment = await page.evaluate(async () => {
    const response = await fetch('/api/comments', {
      method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({body: 'Keep the earlier opening slot on holidays.'}),
    });
    if (!response.ok) throw Error(await response.text());
    return response.json();
  });
  const managedFinish = await page.evaluate(async () => {
    const response = await fetch('/api/finish?feedback=chat', {method: 'POST'});
    if (!response.ok) throw Error(await response.text());
    return response.json();
  });
  assert.equal(managedFinish.feedback_source, 'chat');
  const firstManagedReceipt = await run(resultArgs(managed));
  await run(['stop', '--all']);
  await assert.rejects(fetch(direct));
  const reviewManifest = join(state, 'crit-team', 'reviews', managed.id, 'review.json');
  // Load a pre-checkpoint manifest as stored by Team .2.
  const legacyReview = JSON.parse(await readFile(reviewManifest, 'utf8'));
  delete legacyReview.team_finish_generation;
  delete legacyReview.team_manifest;
  await writeFile(reviewManifest, JSON.stringify(legacyReview));
  // Open the old review once without an agent, then restart again to continue.
  await page.goto(inboxURL);
  await assigned.getByRole('button', {name:'Library schedule review', exact:true}).click();
  await waitSnapshot();
  const legacyCard = await waitCard(card => card.id === managed.id && card.url && card.state === 'finished');
  assert.equal(legacyCard.generation, managed.generation);
  assert.equal(JSON.parse(await readFile(reviewManifest, 'utf8')).team_finish_generation, managed.generation);
  await run(['stop', '--all']);
  const nextCommand = continueArgs(JSON.parse(firstManagedReceipt));
  const nextRound = start(nextCommand);
  const secondRound = await waitCard(card => card.id === managed.id && card.round === managed.round + 1);
  assert.notEqual(secondRound.generation, managed.generation);
  assert.equal(secondRound.head, head);
  assert.equal(await run(resultArgs(managed)), firstManagedReceipt);
  await page.goto(secondRound.url);
  await waitSnapshot(false);
  const secondSession = await page.evaluate(async () => (await fetch('/api/session')).json());
  assert.ok(secondSession.review_comments.some(comment => comment.id === managedComment.id));
  const secondFinish = await page.evaluate(async () => {
    const response = await fetch('/api/finish?feedback=chat', {method: 'POST'});
    if (!response.ok) throw Error(await response.text());
    return response.json();
  });
  assert.equal(secondFinish.feedback_source, 'chat');
  const receipt = JSON.parse(await run(resultArgs(secondRound)));
  assert.equal(receipt.round, managed.round + 1);
  assert.equal((await processes.find(({proc}) => proc === nextRound).result)[0], 0);
  await run(['stop', '--all']);

  // Simulate the truncated key left by the former in-place write.
  const snapshotRoot = join(state, 'crit-team', 'team-snapshots');
  const registry = JSON.parse(await readFile(reviewManifest, 'utf8'));
  const keyFile = join(registry.cwd, '.team-access');
  assert.equal(resolve(registry.cwd, '..'), await realpath(snapshotRoot));
  const snapshotManifest = join(registry.cwd, '.team-snapshot.json');
  const legacySnapshot = JSON.parse(await readFile(snapshotManifest, 'utf8'));
  delete legacySnapshot.protected;
  await writeFile(snapshotManifest, JSON.stringify(legacySnapshot));
  await rm(keyFile);
  await assert.rejects(run(nextCommand), /Error preparing review access/);
  await writeFile(keyFile, 'truncated');
  await assert.rejects(run(nextCommand), /Error preparing review access/);
  await page.goto(inboxURL);
  await assigned.getByRole('button', {name:'View full stack'}).waitFor();
  await assigned.getByRole('button', {name:'Library schedule review', exact:true}).click();
  await waitSnapshot();
  const recoveredCard = await page.evaluate(async () => {
    const response = await fetch('/api/team/card');
    if (!response.ok) throw Error(await response.text());
    return response.json();
  });
  assert.equal(recoveredCard.id, managed.id);
  assert.equal(recoveredCard.round, secondRound.round);
  assert.equal((await readFile(keyFile, 'utf8')).length, 43);
  const recoveredDirect = new URL('/api/team/card', page.url());
  recoveredDirect.hostname = '127.0.0.1';
  assert.equal((await fetch(recoveredDirect)).status, 401);
  // Losing the key while its daemon is alive also replaces the old browser origin.
  const authenticatedOrigin = new URL(page.url()).origin;
  await writeFile(keyFile, 'truncated');
  await page.goto(inboxURL);
  await assigned.getByRole('button', {name:'Library schedule review', exact:true}).click();
  await waitSnapshot();
  assert.notEqual(new URL(page.url()).origin, authenticatedOrigin);
  assert.equal(await page.evaluate(async () => (await fetch('/api/team/card')).ok), true);
  await writeFile(sourceCard, JSON.stringify({repository:project, base, head:next,
    discussions:[{notice:'GitHub comments could not be loaded. Check the original PR before approving.'}]}));
  await page.goto(inboxURL);
  await page.locator('#history summary').click();
  await page.getByText('Discussed', {exact:true}).first().waitFor();
  await page.getByRole('button', {name:'Copy result command'}).first().waitFor();
  await assigned.getByRole('button', {name:'View changes since review'}).click();
  await waitSnapshot();
  const automatic = await page.evaluate(async () => (await fetch('/api/team/card')).json());
  assert.equal(automatic.base, head);
  assert.equal(automatic.head, next);
  const notice = page.getByText(/Check the original PR before approving/);
  await notice.waitFor();
  await page.setViewportSize({width:390,height:780});
  await page.waitForFunction(() => {
    const rect = document.querySelector('#storyRoot').getBoundingClientRect();
    return rect.height > 100 && Math.abs(rect.bottom - innerHeight) <= 1;
  });
  assert.ok(await notice.isVisible());
  await page.setViewportSize({width:1280,height:800});
  await page.locator('[data-story-view="diff"]').click();
  assert.ok(await notice.isVisible());
  await run(['plugins', 'disable', 'file-guide']);
  const demo = await run(['demo']);
  await page.goto(demo);
  await page.getByRole('button', {name: 'Start review', exact:true}).click();
  await page.getByText('return 10 <= hour < 16', {exact:true}).first().waitFor();
  const original = await git('status', '--porcelain');
  await git('branch', 'other', head);
  await git('branch', 'trunk', base);
  const agentRange = ['open','--json','trunk','other'];
  const agentCard = JSON.parse(await run(agentRange));
  assert.deepEqual(Object.keys(agentCard).sort(), ['base','generation','head','id','round','state']);
  assert.equal(agentCard.base,base);
  assert.equal(agentCard.head,head);
  assert.equal(agentCard.state,'open');
  await page.goto(inboxURL);
  await page.getByText('Preparing guide',{exact:true}).first().waitFor();
  const agentGuide = ['team','guide','--session',agentCard.id];
  const exported = JSON.parse(await run([...agentGuide,'--export']));
  assert.ok(exported.context.hunks.length);
  exported.story.prologue.title = 'Agent review of Sunday hours';
  await writeFile(draftFile, JSON.stringify({revision:exported.revision,story:exported.story}));
  await run([...agentGuide,'--apply',draftFile]);
  assert.equal((await readyEvent(agentCard)).card.agent_guide, 'ready');
  await page.reload();
  await page.getByRole('link',{name:'other → trunk',exact:true}).click();
  await waitSnapshot();
  const other = await page.evaluate(async () => (await fetch('/api/team/card')).json());
  await page.getByText(exported.story.prologue.title,{exact:true}).first().waitFor();
  assert.equal(other.head, head);
  for (const [key,value] of Object.entries(agentCard)) assert.equal(other[key],value);
  assert.equal(await page.evaluate(async () => (await (await fetch('/api/story')).json()).prologue.title),
    exported.story.prologue.title);
  const lateDraft = JSON.parse(await run([...agentGuide,'--export']));
  lateDraft.story.prologue.title = 'Unreviewed late guide';
  await writeFile(draftFile, JSON.stringify({revision:lateDraft.revision,story:lateDraft.story}));
  const waiting = run([...resultArgs(agentCard),'--wait','45s']);
  const agentFinish = await page.evaluate(async () => (await fetch('/api/finish', {method:'POST'})).status);
  assert.equal(agentFinish,200);
  const agentResult = JSON.parse(await waiting);
  assert.deepEqual(agentResult,JSON.parse(await run(resultArgs(agentCard))));
  assert.equal(agentResult.session,agentCard.id);
  assert.equal(agentResult.generation,agentCard.generation);
  assert.equal(agentResult.round,agentCard.round);
  assert.equal(agentResult.result.approved,true);
  await assert.rejects(run([...agentGuide,'--apply',draftFile]), /Round already finished/);
  assert.equal(await page.evaluate(async () => (await (await fetch('/api/story')).json()).prologue.title),
    exported.story.prologue.title);
  const savedCard = JSON.parse(await run(agentRange));
  assert.deepEqual(savedCard,{...agentCard,state:'finished'});
  assert.equal(await git('rev-parse', 'HEAD'), next);
  assert.equal(await git('status', '--porcelain'), original);
  const followup = JSON.parse(await run(['open','--json','--since','other','trunk']));
  assert.equal(followup.base,head);
  assert.equal(followup.head,next);
  assert.notEqual(followup.id,agentCard.id);
  await page.goto(await run(['open', '--since', 'other', 'trunk']));
  await waitSnapshot(false);
  assert.equal(await page.evaluate(async () => (await fetch('/api/team/card')).json().then(c => c.base)), head);
  assert.equal(await readFile(forgeCalls, 'utf8').catch(() => ''), '');
  assert.equal((await readdir(state)).join(','), 'crit-team');
  assert.equal((await readdir(home)).some(name => name === '.crit'), false);
  // Drive the actual catalog source, including the CLI arguments and HTTP adapter.
  inbox.kill('SIGINT');
  await processes.find(entry => entry.proc === inbox).result;
  await git('remote', 'add', 'origin', 'git@gitlab.example.org:demo/library.git');
  const responses = {
    user: {id: 1},
    'projects/42': {id: 42, path_with_namespace: 'demo/library',
      ssh_url_to_repo: 'git@gitlab.example.org:demo/library.git', http_url_to_repo: 'https://gitlab.example.org/demo/library.git'},
    'projects/42/merge_requests/17': {
      iid: 17, target_project_id: 42, source_project_id: 42, state: 'opened', draft: false,
      author: {id: 1}, reviewers: [], sha: next, title: 'Weekend lending', updated_at: '2026-01-01T10:00:00Z',
      diff_refs: {base_sha: base, head_sha: next}
    },
    'projects/42/merge_requests/17/discussions?per_page=100&page=1': []
  };
  await writeFile(join(bin, 'glab'), '#!/usr/bin/env python3\nimport sys,json\n' +
    'assert sys.argv[1:4] == ["api", "--hostname", "gitlab.example.org"]\n' +
    'print(json.dumps(json.loads(' + JSON.stringify(JSON.stringify(responses)) + ')[sys.argv[4]]))\n');
  await run(['plugins', 'enable', 'gitlab', 'gitlab.example.org', '42', project, '--watch', '17']);
  const localDocs = join(temp, 'local-docs');
  await mkdir(localDocs);
  await writeFile(join(localDocs, 'Checklist.md'), '# Review checklist');
  // A freshly scaffolded source gets exactly the same host UI as a catalog plugin.
  await run(['plugins', 'new', 'my-docs', '--kind', 'source']);
  const script = join(project, 'plugins', 'my-docs', 'plugin.py');
  const code = await readFile(script, 'utf8');
  await writeFile(script, code.replace('"Document"', '"<em>Reading list</em>"'));
  await run(['plugins', 'check', '--local']);
  await run(['plugins', 'enable', '--local', 'my-docs', localDocs]);
  const watchInbox = start(['inbox', '--port', '0']);
  await page.goto(await waitOutput(watchInbox.stdout, /http:\/\/127\.0\.0\.1:[0-9]+\/#key=[a-zA-Z0-9_-]{43}/));
  const watchURL = new URL(page.url()).origin;
  const watched = page.locator('#mine li').filter({hasText: '!17 Weekend lending'});
  await watched.waitFor();
  const checklist = page.locator('#mine li').filter({hasText:'Checklist.md'});
  await checklist.waitFor();
  await checklist.getByText('<em>Reading list</em>', {exact:true}).waitFor();
  assert.equal(await checklist.locator('em').count(), 0);
  for (const card of [watched, checklist]) {
    assert.equal(await card.locator('.crit-story-toc__title .primary').count(), 1);
    assert.equal(await card.locator('.ft-toggle.pin').count(), 1);
  }
  const cardStyle = card => card.locator('.primary').evaluate(node => {
    const {fontFamily, fontSize, fontWeight, color} = getComputedStyle(node);
    return {fontFamily, fontSize, fontWeight, color};
  });
  assert.deepEqual(await cardStyle(checklist), await cardStyle(watched));
  await watched.locator('.pin').click();
  assert.equal(await watched.locator('.pin').getAttribute('aria-pressed'), 'true');
  assert.equal(await checklist.locator('.pin').getAttribute('aria-pressed'), 'false');
  await watched.locator('.pin').click();
  await page.getByRole('button', {name:'Search and filter'}).click();
  await page.getByRole('button', {name:/^Incoming/}).click();
  await watched.waitFor();
  assert.equal(await page.locator('li').filter({hasText:'Watched MR'}).count(), 1);
  assert.equal(await watched.getByRole('button', {name:'View full stack'}).count(), 0);
  await watched.getByRole('button', {name:'!17 Weekend lending', exact:true}).click();
  await waitSnapshot();
  const watchedCard = await page.evaluate(async () => (await fetch('/api/team/card')).json());
  assert.equal(watchedCard.own, true);
  assert.equal(watchedCard.head, next);
  assert.equal(watchedCard.base, base);
  await page.goto(watchURL);
  await page.locator('#mine').getByRole('button', {name:'Checklist.md', exact:true}).click();
  await waitSnapshot();
  const docCard = await page.evaluate(async () => (await fetch('/api/team/card')).json());
  assert.equal(docCard.own, true);
  assert.equal(docCard.plugin, 'my-docs');
  const ready = await readyEvent(docCard);
  assert.equal('own' in ready.card, false);
  await page.goto(watchURL);
  await watched.waitFor();
  await waitRefresh();
  await page.evaluate(() => localStorage.removeItem('crit-team-inbox-key'));
  await page.locator('#refresh').click();
  await page.getByText('Access required', {exact:true}).waitFor();
  assert.equal(await page.locator('#reviews li').count(), 0);
  assert.deepEqual(await page.locator('#filters .comments-panel-count-badge').allTextContents(), ['0','0','0','0']);
  assert.deepEqual(errors, []);
  console.log('Inbox, Story, Git delta, Finish across restarts and access-key recovery passed.');
} finally {
  if (browser) await browser.close();
  for (const {proc, result} of processes) {
    if (proc.exitCode === null && proc.signalCode === null) proc.kill('SIGINT');
    await result.catch(() => {});
  }
  await run(['stop', '--all']).catch(() => {});
  await rm(temp, {recursive: true});
}
