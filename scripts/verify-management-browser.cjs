#!/usr/bin/env node
// Run against the 2503-proxy temporary instance from verify-storage-smoke.py --serve.
// Install playwright-core outside the project and expose it through NODE_PATH.
const { chromium } = require('playwright-core');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const base = process.argv[2];
const output = process.argv[3];
if (!base || !output) throw new Error('Usage: node scripts/verify-management-browser.cjs http://127.0.0.1:PORT /temporary/output');
assert.ok(['127.0.0.1', 'localhost'].includes(new URL(base).hostname), 'Use an isolated local instance');
const key = process.env.PROXYFLOW_TEST_API_KEY || 'local-sqlite-smoke';
fs.mkdirSync(output, { recursive: true });

async function main() {
  const browser = await chromium.launch({
    executablePath: process.env.CHROME_BIN || '/usr/bin/google-chrome',
    headless: true, args: ['--no-sandbox'],
  });
  const errors = [];
  const consoleErrors = [];
  const networkErrors = [];
  const expectedResources = [];
  const payloadErrors = [];
  const listRequests = [];
  const payloads = [];
  const watch = (page) => {
    page.on('pageerror', (error) => errors.push(error.message));
    page.on('console', (message) => {
      if (message.type() === 'error') consoleErrors.push({ text: message.text(), url: message.location().url });
    });
    page.on('requestfailed', (request) => {
      if (request.failure()?.errorText !== 'net::ERR_ABORTED') networkErrors.push(request.failure()?.errorText);
    });
    page.on('response', (response) => {
      const url = new URL(response.url());
      // The initial status probe intentionally discovers API_KEY protection via 401.
      // This app has no favicon asset; record Chrome's optional request separately.
      const expectedAuth = url.pathname === '/api/status' && response.status() === 401 && !response.request().headers()['x-api-key'];
      const missingIcon = url.pathname === '/favicon.ico' && response.status() === 404;
      if (expectedAuth || missingIcon) expectedResources.push({ url: response.url(), status: response.status() });
      else if (url.pathname.startsWith('/api/') && response.status() >= 400) networkErrors.push(`${url.pathname}: HTTP ${response.status()}`);
      if (!['/api/proxies', '/api/geo'].includes(url.pathname) || response.status() !== 200) return;
      const check = response.json().then(({ data }) => {
        assert.equal(data.count, data.proxies.length);
        assert.ok(data.count <= data.pageSize && data.pageSize <= 100);
        assert.ok(data.total <= data.poolTotal);
        listRequests.push({ endpoint: url.pathname, rows: data.count, total: data.total, page: data.page });
      }).catch((error) => payloadErrors.push(error.message));
      payloads.push(check);
    });
  };
  const login = async (page) => {
    await page.goto(base);
    await page.getByPlaceholder('API_KEY').fill(key);
    await page.getByRole('button', { name: '进入控制台', exact: true }).click();
    await page.getByRole('heading', { name: '概览', exact: true }).waitFor();
  };
  const navigate = async (page, name) => {
    const endpoint = name === '代理管理' ? '/api/proxies' : '/api/geo';
    const loaded = page.waitForResponse((r) => new URL(r.url()).pathname === endpoint && r.status() === 200);
    await page.getByRole('link', { name, exact: true }).click();
    await page.getByRole('heading', { name, exact: true }).waitFor();
    await loaded;
    await page.locator('.proxy-row').first().waitFor();
  };
  const selectedCount = async (page, count) => {
    await page.waitForFunction((expected) => document.querySelector('[aria-live="polite"] strong')?.textContent === String(expected), count);
  };
  const measure = (page) => page.evaluate(() => {
    const row = document.querySelector('.proxy-row');
    const style = getComputedStyle(row);
    return {
      width: innerWidth, scrollWidth: document.documentElement.scrollWidth,
      rowHeight: row.getBoundingClientRect().height, backdropFilter: style.backdropFilter,
      touch: navigator.maxTouchPoints > 0,
    };
  });
  try {
    const desktop = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
    const page = await desktop.newPage();
    watch(page);
    const baseline = await page.request.get(base + '/api/proxies', { headers: { 'X-API-Key': key } });
    assert.equal((await baseline.json()).data.total, 2503, 'Start with a fresh smoke --serve fixture');
    await login(page);
    await navigate(page, '代理管理');
    assert.equal(await page.locator('.proxy-row').count(), 20);
    await page.getByRole('checkbox', { name: /^选择代理/ }).first().check();
    await page.getByRole('button', { name: '下一页', exact: true }).click();
    await page.getByText('第 2 / 126 页', { exact: true }).waitFor();
    await page.getByRole('checkbox', { name: /^选择代理/ }).first().check();
    await selectedCount(page, 2);
    await page.getByRole('button', { name: '测活所选', exact: true }).click();
    await page.getByText(/所选代理测活完成/).waitFor({ timeout: 15000 });
    await page.getByRole('button', { name: '移除所选', exact: true }).click();
    await page.waitForFunction(() => document.body.innerText.includes('活动池 2501 个代理'));
    await page.getByLabel('按持久状态筛选').selectOption('deleted');
    await page.waitForFunction(() => document.querySelectorAll('.proxy-row').length === 2);
    await page.getByRole('checkbox', { name: '全选当前页', exact: true }).check();
    await page.getByRole('button', { name: '恢复所选', exact: true }).click();
    await page.getByText('没有匹配的代理', { exact: true }).waitFor();
    await page.getByLabel('按持久状态筛选').selectOption('active');
    await page.locator('.proxy-row').first().waitFor();
    await page.getByRole('checkbox', { name: /^选择代理/ }).first().check();
    await selectedCount(page, 1);
    const search = page.waitForResponse((r) => new URL(r.url()).searchParams.get('q') === 'node-00');
    await page.getByLabel('搜索代理').fill('node-00');
    await search;
    await page.locator('.proxy-row').first().waitFor();
    await selectedCount(page, 0);
    const filtered = page.waitForResponse((r) => new URL(r.url()).searchParams.get('status') === 'valid');
    await page.getByLabel('按状态筛选').selectOption('valid');
    const filteredData = (await (await filtered).json()).data;
    assert.equal(filteredData.total, 2);
    await page.waitForFunction(() => document.querySelectorAll('.proxy-row').length === 2);
    await page.screenshot({ path: path.join(output, 'desktop.png'), fullPage: true });
    await page.reload();
    await page.locator('.proxy-row').first().waitFor();
    await page.locator('.proxy-row').first().getByText('可用', { exact: true }).waitFor();
    await navigate(page, '区域筛选');
    await page.getByRole('checkbox', { name: /^选择代理/ }).first().check();
    await page.getByRole('button', { name: '下一页', exact: true }).click();
    await page.getByText('第 2 / 126 页', { exact: true }).waitFor();
    await page.getByRole('checkbox', { name: /^选择代理/ }).first().check();
    await selectedCount(page, 2);
    await page.getByRole('button', { name: /未识别/ }).click();
    await selectedCount(page, 0);
    await page.getByText('第 1 / 126 页', { exact: true }).waitFor();
    await page.getByRole('link', { name: '导入导出', exact: true }).click();
    await page.waitForFunction(() => document.querySelector('[aria-label="导入分组"]')?.value === 'manual:default');
    await page.locator('textarea').fill(`http://browser-${Date.now()}.example:80/path?q=1#keep`);
    await page.getByRole('button', { name: '追加导入', exact: true }).click();
    await page.getByText(/已导入 1 个代理/).waitFor();
    await page.getByLabel('导出状态').selectOption('failed');
    const downloading = page.waitForEvent('download');
    await page.getByRole('button', { name: '下载 .txt', exact: true }).click();
    const download = await downloading;
    const exported = path.join(output, 'failed-export.txt');
    await download.saveAs(exported);
    assert.equal(fs.readFileSync(exported, 'utf8').trim().split('\n').length, 2);
    assert.match(fs.readFileSync(exported, 'utf8'), /orphan.example/);
    await page.screenshot({ path: path.join(output, 'transfer.png'), fullPage: true });
    await page.locator('textarea').fill('https://new.example:8443/path?q=1#keep');
    await page.getByRole('checkbox', { name: /替换该分组成员/ }).check();
    const replaced = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/import');
    await page.getByRole('button', { name: '替换导入', exact: true }).click();
    assert.equal((await (await replaced).json()).data.PoolSize, 2503);

    const phone = await browser.newContext({
      viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true,
      userAgent: 'Mozilla/5.0 (Linux; Android 13) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Mobile Safari/537.36',
    });
    const mobile = await phone.newPage();
    watch(mobile);
    await login(mobile);
    await navigate(mobile, '代理管理');
    const dimensions = await measure(mobile);
    assert.equal(dimensions.width, 390);
    assert.ok(dimensions.scrollWidth <= dimensions.width && dimensions.rowHeight < 125, JSON.stringify(dimensions));
    assert.ok(dimensions.touch);
    await mobile.locator('.proxy-row').first().scrollIntoViewIfNeeded();
    await mobile.screenshot({ path: path.join(output, 'phone.png') });
    await mobile.getByRole('checkbox', { name: /^选择代理/ }).first().check();
    await mobile.getByRole('button', { name: '下一页', exact: true }).click();
    await mobile.getByText('第 2 / 126 页', { exact: true }).waitFor();
    await selectedCount(mobile, 1);
    await navigate(mobile, '区域筛选');
    const regionDimensions = await measure(mobile);
    assert.ok(regionDimensions.scrollWidth <= 390 && regionDimensions.rowHeight < 125);
    await mobile.locator('.proxy-row').first().scrollIntoViewIfNeeded();
    await mobile.screenshot({ path: path.join(output, 'phone-regions.png') });
    await mobile.setViewportSize({ width: 320, height: 740 });
    await navigate(mobile, '代理管理');
    const narrow = await measure(mobile);
    assert.ok(narrow.scrollWidth <= 320 && narrow.rowHeight < 125, JSON.stringify(narrow));
    for (const layout of [dimensions, regionDimensions, narrow]) {
      assert.match(layout.backdropFilter, /blur\(/, 'Proxy rows should retain the glass effect in the built console');
    }
    await Promise.all(payloads);
    assert.deepEqual(errors, []);
    const isIconError = (error) => error.url === new URL('/favicon.ico', base).href
      && error.text.startsWith('Failed to load resource:') && error.text.includes('status of 404');
    const unexpectedConsoleErrors = consoleErrors.filter((error) => !isIconError(error) && !expectedResources.some((resource) =>
      resource.url === error.url && error.text.startsWith('Failed to load resource:') && error.text.includes(`status of ${resource.status}`)));
    assert.deepEqual(unexpectedConsoleErrors, []);
    assert.deepEqual(networkErrors, []);
    assert.deepEqual(payloadErrors, []);
    assert.ok(listRequests.length >= 10);
    console.log(JSON.stringify({
      result: 'PASS', desktop: '1440x1000', phone: dimensions, regions: regionDimensions, narrow,
      checkedListResponses: listRequests.length, maxRowsPerResponse: Math.max(...listRequests.map((r) => r.rows)),
      checks: ['API_KEY login', 'server pagination', 'cross-page selection', 'selected checks', 'remove/restore',
        'clear selection on filters', 'persisted results after reload', 'regions pagination', 'default database group',
        'append/replace import', 'failed download', 'touch layout 390px/320px'], pageErrors: errors,
      consoleErrors: unexpectedConsoleErrors, networkErrors,
      expectedResourceErrors: expectedResources.map((r) => ({ path: new URL(r.url).pathname, status: r.status })), output,
      optionalFavicon404: consoleErrors.some(isIconError),
    }));
  } finally {
    await browser.close();
  }
}
main().catch((error) => { console.error(error); process.exit(1); });
