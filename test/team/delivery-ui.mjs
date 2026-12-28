// Run via CRIT_TEAM_DELIVERY_UI=1 python3 -B test/team/delivery_host.py.
// Only the isolated fixture can provide the review URL. No real forge is used.
import {chromium} from '../e2e/node_modules/playwright/index.mjs';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {join} from 'node:path';

const link = new URL(readFileSync(0, 'utf8').trim());
assert.match(link.hostname, /^(127\.0\.0\.1|review-[a-f0-9]{24}\.localhost)$/);
const browser = await chromium.launch({executablePath:process.env.CRIT_TEAM_BROWSER || undefined});
try {
  const page = await browser.newPage({locale:'en-US', viewport:{width:1440, height:940}, colorScheme:'light'});
  page.setDefaultTimeout(9000);
  const errors = [], writes = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== link.origin) return route.abort();
    if (url.pathname.endsWith('/delivery.send')) writes.push(route.request().postDataJSON().event);
    return route.continue();
  });
  const button = name => page.getByRole('button', {name, exact:true});
  const capture = async name => {
    await page.evaluate(async () => {
      await document.fonts.ready;
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      await Promise.allSettled(document.querySelector('.header').getAnimations({subtree:true}).map(a => a.finished));
    });
    assert.equal(await page.locator('dialog[open]').count(), 0);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, name);
    if (process.env.CRIT_TEAM_SCREENSHOTS) {
      await page.screenshot({path:join(process.env.CRIT_TEAM_SCREENSHOTS, name + '.png'), animations:'disabled'});
    }
  };
  const initialConfig = page.waitForResponse(r => new URL(r.url()).pathname === '/api/team/config')
    .then(r => r.json());
  await page.goto(link.href);
  const config = await initialConfig;
  const confirm = button('Send review');
  const footer = page.locator('#reviewDelivery .comment-form-actions button:visible');
  const more = button('More actions');
  await more.waitFor();
  await page.waitForFunction(() => !document.querySelector('#teamPublish button').disabled);
  assert.equal(await page.locator('.crit-team-actions button:visible').count(), 2);
  assert.equal(await button('Approve').count(), 0);
  assert.equal(await button('Request Changes').count(), 0);
  await more.press('ArrowDown');
  await page.locator('#teamGuideButton:focus').waitFor();
  await page.keyboard.press('End');
  await page.locator('#finishBtn:focus').waitFor();
  await page.keyboard.press('Escape');
  assert.equal(await more.getAttribute('aria-expanded'), 'false');
  assert.equal(await more.evaluate(el => el === document.activeElement), true);
  if (process.argv[2] === 'github') {
    await page.locator('[data-story-view="diff"]').click();
    const thread = page.locator('.crit-team-thread.diff-comment-left:visible');
    await thread.waitFor();
    assert.match(await thread.innerText(), /<img src="bad"> Check the old value/);
    assert.equal(await thread.locator('img, textarea, .resolve-btn').count(), 0);
    await button('Review').click();
    await page.getByRole('textbox', {name:'Overall message'}).fill('Review notes');
    await button('Preview').click();
    await confirm.waitFor();
    const text = await page.locator('.delivery-preview').innerText();
    assert.match(text, /Check output/);
    assert.doesNotMatch(text, /Internal draft/);
    await capture('github');
  } else {
    await button('Start review').waitFor();
    await capture('overview');
    await button('Start review').click();
    const field = page.locator('.crit-team-thread.diff-comment-right:visible textarea');
    await field.waitFor();
    await capture('chapter');
    await field.fill('Yes, weekend hours stay the same.');
    await button('Resolve').click();
    await page.locator('[data-story-view="diff"]').click();
    await page.locator('#filesContainer .crit-team-thread:visible').waitFor();
    assert.equal(await field.inputValue(), 'Yes, weekend hours stay the same.');
    await button('Undo resolve').click();
    await page.locator('[data-mode="unified"]').click();
    await field.waitFor();
    await capture('diff');
    await page.locator('[data-story-view="story"]').click();
    if (await button('Start review').isVisible()) await button('Start review').click();
    await field.waitFor();
    assert.equal(await field.inputValue(), 'Yes, weekend hours stay the same.');
    await more.click();
    await capture('more');
    await page.locator('#finishBtn').click();
    const message = page.getByRole('textbox', {name:'Overall message'});
    await message.waitFor();
    await message.fill('Please add a boundary test for 20:00.');
    await message.press('Escape');
    await message.waitFor({state:'hidden'});
    await button('Review').click();
    assert.equal(await message.inputValue(), 'Please add a boundary test for 20:00.');
    assert.equal(await button('Comment').getAttribute('aria-pressed'), 'true');
    await button('Approve').click();
    assert.equal(await button('Approve').getAttribute('aria-pressed'), 'true');
    await button('Request Changes').click();
    await button('Comment').click();
    assert.deepEqual(writes, []);
    assert.deepEqual(await footer.allTextContents(), ['Preview']);
    await button('Discard draft').click();
    await button('Keep editing').click();
    await capture('compose');
    await button('Preview').click();
    await confirm.waitFor();
    assert.deepEqual(await footer.allTextContents(), ['Send review']);
    assert.equal(await button('Discard draft').count(), 0);
    await button('Back to editing').click();
    assert.equal(await message.inputValue(), 'Please add a boundary test for 20:00.');
    assert.equal(await field.inputValue(), 'Yes, weekend hours stay the same.');
    assert.equal(await confirm.count(), 0);
    await button('Preview').click();
    await confirm.waitFor();
    await page.keyboard.press('Escape');
    await message.waitFor();
    assert.equal(await message.inputValue(), 'Please add a boundary test for 20:00.');
    assert.deepEqual(writes, []);
    await button('Preview').click();
    await confirm.waitFor();
    await field.fill('Check Sunday again.');
    await confirm.waitFor({state:'hidden'});
    await field.fill('Yes, weekend hours stay the same.');
    await button('Preview').click();
    await confirm.waitFor();
    await capture('preview');
    assert.equal(await page.locator('#commentsPanel #reviewDelivery:visible').count(), 1);
    await page.emulateMedia({colorScheme:'dark'});
    for (const width of [1440, 1280, 1024, 800, 390, 320]) {
      await page.setViewportSize({width, height:width < 800 ? 844 : 940});
      await page.waitForFunction(w => (document.querySelector('#reviewDelivery').parentElement.id === 'commentsPanel') === (w > 1199), width);
      await page.evaluate(() => window.scrollTo({top:0, behavior:'instant'}));
      await capture('dark-' + width);
      assert.ok(await page.locator('.header').evaluate(el => el.offsetHeight < 70), 'Single row at ' + width);
      if (width === 320) {
        await more.click();
        await capture('menu-mobile');
        const rect = await page.locator('#teamActionsMenu').boundingBox();
        assert.ok(rect.x >= 0 && rect.x + rect.width <= width);
        await page.locator('.header-title').click();
        assert.equal(await more.getAttribute('aria-expanded'), 'false');
      }
    }
  }
  assert.deepEqual(writes, []);
  assert.deepEqual(await footer.allTextContents(), ['Send review']);
  await confirm.click();
  await page.getByText('Review sent.', {exact:false}).waitFor();
  assert.deepEqual(writes, ['comment']);
  assert.equal(browser.contexts()[0].pages().length, 1);
  if (process.argv[2] === 'github') {
    // Keep the head and old-line coordinates identical, but change the base.
    assert.match(config.source_base, /^[0-9a-f]{40}$/);
    await page.route('**/api/team/config', route =>
      route.fulfill({json:{...config, source_base:'0'.repeat(40)}}));
    await page.reload();
    await page.locator('[data-story-view="diff"]').click();
    const fallback = page.locator('#reviewConversation .crit-team-thread:visible');
    await fallback.waitFor();
    assert.match(await fallback.innerText(), /Check the old value/);
    await page.locator('#filesContainer .file-header:visible').first().waitFor();
    assert.equal(await page.locator('#filesContainer .crit-team-thread.pierre-annotation').count(), 0);
  }
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
