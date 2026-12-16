// SPDX-License-Identifier: GPL-2.0-only
// Optional host test. All requests are intercepted, including installation.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test, before, after } = require('node:test');
const { chromium } = require('playwright');

const assets = path.join(__dirname, '../app/webui/assets');
const origin = 'http://speaker.test';
const upload = Buffer.from('mock firmware for browser tests');
let browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

for (const model of ['CMCC-S1', 'CMCC-SL1', 'CMCC-MINI S1I']) {
  test(`${model} shared dashboard, firmware checks and cancellation`, async t => {
    const mini = model === 'CMCC-MINI S1I';
    const sl1 = model === 'CMCC-SL1';
    const page = await browser.newPage({
      locale: 'zh-CN', serviceWorkers: 'block',
      viewport: mini ? { width: 390, height: 844 } : { width: 1366, height: 820 },
    });
    t.after(() => page.close());
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on('pageerror', err => errors.push(err.message));
    const upgrade = { installedVersion: 'test-old', installReady: sl1, recoveryRequired: !sl1 };
    const api = {
      session: { admin: true, done: true, reports: sl1, auth: 'off', manageLogin: true },
      state: { model, version:'2026.12.2-dev', release:'CMCC Speaker OS 2026.12.2-dev', uptime:132,
        alarms:{settings:{volume:40, offset:480, entries:[]},clockReady:true,clock:'06:00',seconds:0},
        userEQ:{enabled:true,profile:'factory',hz:[31,62,125,250,500,1000,2000,4000,8000,16000],halfDB:Array(10).fill(0)},
        profile: 'dev', songs: [], led: [0, 0, 0], panel: {}, btPair: {}, media: {}, audio: { percent: 33 } },
      'firmware-status': { kernel: 'Linux 7.3.8', bootMode: 'nand', partitions: {}, settingsPersistent: true, upgrade },
      'receiver-settings': { defaults: {} }, 'bt-devices': [], 'ring-frame': [[0, 0, 0]],
      integrations:{esphomeEnabled:false,sendspinEnabled:false},
      station: { link: {}, ipv4: [], ipv6: [] }, voice: { phase: 'offline' }, directory: [],
      telemetry: { load: [0, 0, 0], cpu: { jiffies: [], freq_khz: [] }, mem: {}, net: {}, temps: [], rails: [] },
    };
    let usbRecovery = false;
    const uploads = [], recoveries = [];
    await page.route('**/*', route => {
      const request = route.request();
      const url = new URL(request.url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname === '/api/firmware-recovery') {
        recoveries.push(request);
        return route.fulfill({status: 409, json:{error: 'mock rejection'}});
      }
      if (url.pathname === '/api/firmware-install') {
        errors.push('install requested after cancellation');
        return route.abort();
      }
      if (url.pathname === '/api/alarms') {
        const command = request.postDataJSON();
        const clock = api.state.alarms;
        if (command.action === 'add') {
          clock.settings.entries.push({at:command.at,repeat:command.repeat});
          clock.next=command.at;
        }
        return route.fulfill({json:clock});
      }
      if (url.pathname === '/api/user-eq') {
        const command = request.postDataJSON();
        api.state.userEQ[command.name]=command.value;
        return route.fulfill({json:api.state.userEQ});
      }
      if (url.pathname === '/api/firmware-stage') {
        uploads.push(request);
        return route.fulfill({ json: {
          package: { model, version: 'test-new', kernel: '7.3.8' },
          id: 'a'.repeat(64), installReady: true, usbRecovery,
        } });
      }
      if (url.pathname.startsWith('/api/')) return route.fulfill({ json: api[url.pathname.slice(5)] ?? {} });
      if (url.pathname === '/') {
        const body = fs.readFileSync(path.join(assets, 'index.html'), 'utf8')
          .replaceAll('{{.Model}}', model).replaceAll('{{.USB}}', sl1 ? '192.168.77.1' : '192.168.78.1');
        return route.fulfill({ body, contentType: 'text/html' });
      }
      if (!/^\/[\w-]+\.(js|css)$/.test(url.pathname)) return route.fulfill({ status: 404 });
      return route.fulfill({ path: path.join(assets, url.pathname) });
    });

    await page.goto(origin);
    await page.waitForSelector('#view-overview');
    await page.locator('#t-next b').filter({hasText:'未设置'}).waitFor();
    assert.equal(await page.locator('#model').textContent(),model);
    assert.equal(await page.locator('#brand-ver').textContent(),'2026.12.2-dev');
    assert.equal(await page.locator('#t-dsp small').textContent(),'均衡器');
    await page.locator('#t-next').click();
    await page.locator('#alarm-at').fill('08:25');
    await page.locator('#alarm-repeat').selectOption('weekdays');
    await page.locator('#alarm-add button').click();
    await page.locator('#alarm-list li').filter({hasText:'周一至周五'}).waitFor();
    assert.equal(api.state.alarms.next,'08:25');
    await page.locator('#alarm-close').click();
    assert.equal(await page.locator('#t-next b').innerText(),'08:25');
    await page.locator('#t-dsp').click();
    await page.waitForSelector('#view-sound');
    assert(await page.locator('#sound-aux').isHidden());
    assert.doesNotMatch(await page.locator('#view-sound').innerText(),/Aux input|Volume|Light ring|暂不可用|CMCC-/i);
    assert.equal(await page.locator('.eq-band').count(),10);
    const setting = page.waitForRequest(req => req.url().endsWith('/api/user-eq'));
    await page.locator('#sound-attenuation').press('ArrowLeft');
    assert.deepEqual((await setting).postDataJSON(),{name:'attenuation',value:1});
    if (!mini) {
      await page.evaluate(() => {location.hash='home'});
      await page.waitForSelector('#cmcc-esphome-switch:enabled');
      for (const service of ['esphome','sendspin']) {
        assert.equal(await page.locator(`#cmcc-${service}-switch`).getAttribute('aria-checked'),'false');
      }
    }
    await page.evaluate(() => {location.hash='debug'});
    await page.waitForSelector('#report-export');
    assert.equal(await page.locator('#report-export').isEnabled(),sl1);
    assert.equal(await page.locator('#report-access').isHidden(),sl1);
    await page.evaluate(() => { location.hash = 'system'; });
    const control = id => page.locator('#cmcc-firmware-' + id);
    const file = control('file'), check = control('check'), install = control('install');
    await control('current').filter({ hasText: upgrade.installedVersion }).waitFor();
    assert(await install.isHidden());
    const recovery = control('recovery');
    assert(await recovery.isHidden());
    if (model === 'CMCC-S1') {
      upgrade.recoveryMigration = 'pending';
      await control('refresh').click();
      await recovery.waitFor();
      assert(await recovery.isDisabled());
      assert(await control('check-form').isHidden());
      api.session.reports = true;
      await page.reload();
      await page.waitForSelector('#cmcc-firmware-recovery:enabled');
      page.once('dialog', d => d.dismiss());
      await recovery.click();
      assert.equal(recoveries.length, 0);
      page.once('dialog', d => d.accept());
      await recovery.click();
      await control('result').filter({hasText: 'mock rejection'}).waitFor();
      assert.equal(recoveries.length, 1);
      assert.deepEqual(recoveries[0].postDataJSON(), {confirm: 'CMCC-S1-REC-v3'});
      assert.equal(recoveries[0].headers()['x-cmcc-request'], '1');
      assert(await recovery.isDisabled());
      upgrade.recoveryMigration = 'blocked';
      await control('refresh').click();
      await control('install-note').filter({hasText:'迁移检查未通过'}).waitFor();
      assert(await recovery.isHidden());
      delete upgrade.recoveryMigration;
      await control('refresh').click();
      await control('install-note').filter({hasText:'USB Recovery 更新'}).waitFor();
    }
    if (!sl1) {
      assert(await file.isDisabled());
      assert(await check.isDisabled());
      assert.match(await control('install-note').innerText(), /USB Recovery 更新/);
      if (!mini) upgrade.recoveryMigration = 'ready';
      upgrade.installReady = true;
      upgrade.recoveryRequired = false;
      await control('refresh').click();
      await page.locator('#cmcc-firmware-file:enabled').waitFor();
    }
    assert(await file.isEnabled());
    assert(await check.isDisabled());
    assert.equal(uploads.length, 0);
    for (const useUSB of (mini ? [false, true] : [false])) {
      usbRecovery = useUSB;
      const name = useUSB ? 'large.tar.gz' : 'normal.tar.gz';
      await file.setInputFiles({ name, mimeType: 'application/gzip', buffer: upload });
      assert(await install.isHidden(), 'a new selection must invalidate the previous confirmation');
      await check.click();
      await install.waitFor();
      const request = uploads.at(-1);
      assert.equal(request.method(), 'POST');
      assert.equal(request.headers()['x-cmcc-request'], '1');
      assert.equal(request.headers()['content-type'], 'application/octet-stream');
      assert.deepEqual(request.postDataBuffer(), upload);
      assert.match(await control('result').innerText(), /test-new/);
      let message;
      page.once('dialog', async dialog => {
        message = dialog.message();
        await dialog.dismiss();
      });
      await install.click();
      assert.match(message, /仅校验了机型兼容性和完整性，请确认你信任固件来源/);
      assert.match(message, /test-new/);
      if (useUSB) assert.match(message, /192\.168\.78\.1.*上传同一个/);
      if (sl1) assert.match(message, /备用槽/);
    }
    assert.equal(uploads.length, mini ? 2 : 1);
    assert.deepEqual(errors, []);
  });
}
