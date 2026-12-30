// Exercise the generated public files at a project subpath with no API server.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {chromium} from '../e2e/node_modules/playwright/index.mjs';

const tmp = mkdtempSync(join(tmpdir(), 'crit-playground-'));
const root = join(tmp, 'crit-team');
const base = 'https://example.invalid/crit-team/';
let browser;
try {
  execFileSync('python3', ['-B','demo/build.py',root]);
  const licenses = readFileSync(join(root,'THIRD-PARTY-NOTICES.txt'),'utf8');
  assert.ok(licenses.includes(readFileSync('node_modules/markdown-it/LICENSE','utf8')));
  browser = await chromium.launch({executablePath:process.env.CRIT_TEAM_BROWSER || undefined});
  const page = await browser.newPage({locale:'en-US',viewport:{width:1380,height:840},colorScheme:'light'});
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', e => { if (e.type() === 'error') errors.push(page.url()+e.text()); });
  await page.route('**/*', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (!url.href.startsWith(base) || req.method() !== 'GET' || url.searchParams.has('key')
        || req.headers().authorization || req.headers().cookie) {
      errors.push(req.method() + ' ' + url.pathname);
      return route.abort();
    }
    const asset = url.pathname.slice('/crit-team/'.length) || 'index.html';
    try { await route.fulfill({path:join(root,asset)}); }
    catch { errors.push('Missing ' + asset); await route.abort(); }
  });
  const button = name => page.getByRole('button',{name,exact:true});
  const scenario = page.getByLabel('Scenario',{exact:true});
  const capture = async name => {
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(260);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),name);
    assert.deepEqual(errors,[]);
    if (process.env.CRIT_DEMO_SHOTS) {
      await page.screenshot({path:join(process.env.CRIT_DEMO_SHOTS,name+'.png'),animations:'disabled'});
    }
  };
  const loadCase = async id => {
    await scenario.selectOption(id);
    await button('Start review').waitFor();
    assert.equal(await scenario.inputValue(), id);
  };
  const publish = async decision => {
    await button('Review').click();
    await button(decision).click();
    if (decision === 'Request Changes') {
      await button('Preview').click();
      await page.getByText('Add an overall message explaining the requested changes.').waitFor();
    }
    await page.getByRole('textbox',{name:'Overall message'}).fill('Check the boundary.');
    await button('Preview').click();
    await page.getByText(/Simulation only/).waitFor();
    if (decision === 'Comment') {
      const preview = await page.locator('.delivery-preview').innerText();
      assert.match(preview,/notes\/save.ts:3/);
      assert.match(preview,/Please cover a network failure/);
      await capture('preview');
    }
    if (decision === 'Request Changes') {
      const preview = await page.locator('.delivery-preview').innerText();
      assert.match(preview,/Good catch/);
      assert.match(preview,/Resolve this discussion/);
    }
    await button('Send review').click();
    await page.getByText(/Review sent. Finish the local round/).waitFor();
    await page.getByText('Simulated · ' + decision + ' · Nothing sent',{exact:true}).waitFor();
  };
  await page.goto(base);
  await page.locator('#rows .primary').first().waitFor();
  assert.equal(await page.locator('#rows .primary').count(),4);
  await capture('inbox');
  const pin = page.getByRole('button',{name:/Pin to top.*last draft/});
  const pinned = page.getByRole('button',{name:/Unpin/});
  await pin.click();
  await page.reload();
  await pinned.waitFor();
  assert.equal(await pinned.count(),1);
  assert.match(await pinned.getAttribute('aria-label'), /last draft/);
  await pinned.click();
  await page.locator('.project-trigger').click();
  await page.getByRole('option',{name:/Field Notes/}).click();
  assert.equal(await page.locator('#rows .primary').count(),1);
  await page.locator('.project-trigger').click();
  await page.getByRole('option',{name:/All projects/}).click();
  await button('Search and filter').click();
  await page.locator('#search').fill('draft');
  assert.equal(await page.locator('#rows .primary').count(),1);
  await page.locator('#rows .primary').click();
  await button('Start review').waitFor();
  await capture('overview');
  await button('Start review').click();
  await page.locator('.crit-visual img').first().waitFor();
  assert.equal(await page.locator('.crit-visual img').count(),2);
  await page.locator('.crit-team-thread:visible').first().waitFor();
  await capture('chapter');
  await button('Comment on chapter').click();
  const field = page.getByRole('textbox',{name:'Chapter comment'});
  await field.fill('Please cover a network failure.');
  await field.press('Control+Enter');
  const thread = page.locator('.crit-team-notes [data-team-thread]').first();
  await thread.locator('.crit-team-reaction').first().click();
  await page.getByRole('menuitem',{name:/🧪/}).click();
  await thread.locator('[data-selected="🧪"]').waitFor();
  await thread.locator('.reply-input').click();
  await thread.locator('.reply-textarea').fill('Retry without losing text.');
  await thread.locator('.reply-textarea').press('Control+Enter');
  await thread.getByText('Retry without losing text.').waitFor();
  await capture('discussion');
  await page.reload();
  await thread.getByText('Retry without losing text.').waitFor();
  await thread.locator('[data-selected="🧪"]').waitFor();
  await page.locator('[data-story-view="diff"]').click();
  const added = page.locator('code[data-additions] [data-content] > [data-line="3"]').filter({hasText:'showRetry'}).first();
  await added.hover();
  await page.locator('[data-utility-button]:visible').first().click();
  const inline = page.locator('.comment-form:visible textarea').first();
  await inline.fill('Keep the retry action accessible.');
  await inline.press('Control+Enter');
  await page.getByText('Keep the retry action accessible.', {exact:true}).first().waitFor();
  await capture('inline');
  await publish('Comment');
  await loadCase('ios');
  await button('Start review').click();
  await page.locator('.delivery-reply textarea:visible').first().fill('Good catch.');
  await button('Resolve').click();
  await publish('Request Changes');
  await loadCase('api');
  await button('Start review').click();
  await page.getByText('Fixed the boundary and added a test.').first().waitFor();
  await capture('delta');
  await publish('Approve');
  await loadCase('android');
  await button('Start review').click();
  await page.locator('[data-story-view="diff"]').click();
  await page.locator('#filesContainer [data-line="2"]').first().waitFor();
  await capture('diff');
  await button('Approve').click();
  await page.locator('#history').waitFor();
  await page.locator('#history summary').click();
  assert.equal(await page.locator('#history .card').count(),1);
  await page.locator('#history .approved').waitFor();
  assert.match(await page.locator('#history').innerText(),/long walks/);
  await page.locator('.demo-bar summary').click();
  for (const name of ['Guided Review','Reactions','Review delivery']) await page.getByLabel(name,{exact:true}).uncheck();
  await Promise.all([page.waitForNavigation(),button('Apply').click()]);
  await scenario.selectOption('web');
  await page.locator('#filesContainer [data-line="2"]').first().waitFor();
  assert.equal(await page.locator('#teamPublish,.crit-team-reaction:visible').count(),0);
  assert.equal(await button('Start review').count(),0);
  await page.locator('[data-mode="unified"]').click();
  await capture('disabled');
  await page.locator('code[data-unified] [data-content] > [data-line="3"]').filter({hasText:'showRetry'}).first().hover();
  await page.locator('[data-utility-button]:visible').first().click();
  await inline.fill('Discard my unsaved draft');
  await capture('open-editor');
  page.once('dialog',d=>d.accept());
  await button('Reset').click();
  await page.locator('#rows .primary').first().waitFor();
  assert.equal(await page.locator('#rows .primary').count(),4);
  await loadCase('web');
  assert.deepEqual(await page.evaluate(async () => (await fetch('/api/comments')).json()),[]);
  await page.locator('[data-story-view="diff"]').click();
  await added.waitFor();
  assert.equal(await page.locator('.comment-form:visible textarea').count(),0);
  await capture('discarded');
  await page.goto(base);
  await loadCase('web');
  await button('Start review').click();
  await button('Comment on chapter').click();
  await field.fill('One local note');
  await field.press('Control+Enter');
  await thread.waitFor();
  await button('Review').click();
  await page.getByRole('textbox',{name:'Overall message'}).fill('Unsaved delivery draft');
  await page.keyboard.press('Escape');
  await scenario.selectOption('android');
  assert.equal(await scenario.inputValue(),'web');
  await page.getByText(/Preview and send or discard/).waitFor();
  await page.locator('.demo-bar summary').click();
  await page.getByLabel('Guided Review',{exact:true}).uncheck();
  await button('Apply').click();
  await page.locator('.demo-bar summary').click();
  assert.ok(await page.getByLabel('Guided Review',{exact:true}).isChecked());
  await page.locator('.demo-bar summary').click();
  const dialogs = [];
  const accept = async d => { dialogs.push(d.type()); await d.accept(); };
  page.on('dialog',accept);
  await button('Reset').click();
  await page.locator('#rows .primary').first().waitFor();
  page.off('dialog',accept);
  assert.deepEqual(dialogs,['confirm']);
  await loadCase('web');
  assert.deepEqual(await page.evaluate(async () => (await fetch('/api/comments')).json()),[]);
  await capture('reset');
  await page.setViewportSize({width:640,height:200});
  await page.locator('.demo-bar summary').click();
  await button('Apply').scrollIntoViewIfNeeded();
  await capture('short');
  await Promise.all([page.waitForNavigation(),button('Apply').click()]);
  await page.setViewportSize({width:390,height:844});
  await capture('mobile');
  await page.locator('.demo-bar summary').click();
  await capture('mobile-plugins');
  await page.emulateMedia({colorScheme:'dark'});
  await page.goto(base);
  await page.locator('#rows .primary').first().waitFor();
  await capture('mobile-inbox');
  await page.locator('.demo-bar summary').click();
  await capture('dark-plugins');
  await page.setViewportSize({width:1380,height:840});
  await page.goto(base + 'review.html?case=android#story');
  await button('Start review').click();
  await button('Comment on chapter').click();
  await field.fill('Check exactly 1000 metres.');
  await field.press('Control+Enter');
  await thread.waitFor();
  await page.locator('#finishBtn').click();
  await page.getByText('Saved in this tab. No agent was contacted.').waitFor();
  await page.locator('#history').waitFor();
  await page.locator('#history summary').click();
  await page.locator('#history .changes_requested').waitFor();
  await page.addInitScript(() => Object.defineProperty(window,'sessionStorage',{
    get() { throw new DOMException('Storage blocked','SecurityError'); },
  }));
  await page.goto(base);
  await page.getByText(/Allow site data/).waitFor();
  assert.deepEqual(errors,[]);
  console.log('PASS Inbox, four reviews, discussions, reactions, delivery, Finish, plugins, reset, privacy');
} finally {
  await browser?.close();
  rmSync(tmp,{recursive:true,force:true});
}
