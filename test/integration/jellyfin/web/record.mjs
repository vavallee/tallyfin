// Drives the Jellyfin web client through one scenario (docs/fixtures.md). Run by
// clients_test.go inside a Playwright container. Each line printed is JSON: the
// action now under way, or something the client reported to the server.
//
// Usage: node record.mjs <tracks|syncplay|livetv> <item id>
import { chromium } from 'playwright-core';

const base = 'http://127.0.0.1:8096';
const password = 'synthetic-pass-1'; // gitleaks:allow (the disposable server's users)
const [scenario, itemId] = process.argv.slice(2);
const say = (line) => console.log(JSON.stringify(line));
let current = 'start';
const action = (name) => say({ action: (current = name) });

const browser = await chromium.launch({ args: ['--autoplay-policy=no-user-gesture-required'] });

// report prints what the client tells the server about playback.
function report(request) {
  const found = new URL(request.url()).pathname.match(/\/Sessions\/(Playing(\/Progress|\/Stopped)?)$/);
  if (!found || request.method() !== 'POST') return;
  const body = request.postDataJSON() ?? {};
  const kept = { Route: found[1] };
  for (const key of ['ItemId', 'MediaSourceId', 'PlaySessionId', 'LiveStreamId', 'PlayMethod', 'EventName',
    'PositionTicks', 'IsPaused', 'AudioStreamIndex', 'SubtitleStreamIndex']) {
    if (body[key] !== undefined && body[key] !== null) kept[key] = body[key];
  }
  say({ report: { Action: current, ...kept } });
}

// signedIn is a browser of its own, so a device of its own.
async function signedIn(user) {
  const page = await (await browser.newContext()).newPage();
  page.setDefaultTimeout(60_000);
  page.on('request', report);
  await page.goto(`${base}/web/`);
  const name = page.locator('#txtManualName');
  await name.or(page.locator('.btnManual')).first().waitFor();
  if (!(await name.isVisible())) await page.locator('.btnManual').click();
  await name.fill(user);
  await page.fill('#txtManualPassword', password);
  await page.locator('.manualLoginForm button[type=submit]').click();
  await page.waitForURL(/home/);
  await page.waitForTimeout(3000);
  return page;
}

// play opens the item's page and presses its play button.
async function play(page) {
  const { Id } = await (await fetch(`${base}/System/Info/Public`)).json();
  await page.evaluate((hash) => { location.hash = hash; }, `#/details?id=${itemId}&serverId=${Id}`);
  await page.locator('.mainDetailButtons button.btnPlay').first().click();
}

// osd presses a button of the player's controls, and picks from its menu.
async function osd(page, button, choice) {
  await page.mouse.move(100, 100);
  await page.mouse.move(300, 300);
  await page.locator(`.videoOsdBottom button.${button}`).click();
  if (choice) await page.locator('.actionSheetMenuItem:visible').filter({ hasText: choice }).first().click();
}

const settle = (page) => page.waitForTimeout(5000);
// The server's session state changes at the client's next check-in, and the web
// client checks in about every ten seconds.
const checkIn = (page) => page.waitForTimeout(12_000);

async function stop(page) {
  action('stop');
  await page.goBack();
  await settle(page);
}

const scenarios = {
  async tracks() {
    const page = await signedIn('alice');
    action('play');
    await play(page);
    await settle(page);
    for (const [name, button, choice] of [
      ['pause', 'btnPause'], ['resume', 'btnPause'],
      ['audio-german', 'btnAudio', 'German'],
      ['subtitles-german', 'btnSubtitles', 'German'], ['subtitles-off', 'btnSubtitles', 'Off'],
      ['audio-english', 'btnAudio', 'English'],
    ]) {
      action(name);
      await osd(page, button, choice);
      await (choice ? checkIn(page) : settle(page));
    }
    await stop(page);
  },

  async syncplay() {
    const host = await signedIn('alice');
    const guest = await signedIn('bob');
    action('group');
    await host.evaluate(() => window.ApiClient.createSyncPlayGroup({ GroupName: 'synthetic group' }));
    await settle(host);
    await guest.evaluate(async () => {
      const [group] = await (await window.ApiClient.getSyncPlayGroups()).json();
      await window.ApiClient.joinSyncPlayGroup({ GroupId: group.GroupId });
    });
    await settle(guest);
    action('play');
    await play(host);
    await checkIn(host);
    action('pause');
    await osd(host, 'btnPause');
    await checkIn(host);
    action('resume');
    await osd(host, 'btnPause');
    await checkIn(host);
    await stop(host);
    await stop(guest);
  },

  async livetv() {
    const page = await signedIn('alice');
    action('play');
    await play(page);
    await settle(page);
    await settle(page);
    await stop(page);
  },
};

await scenarios[scenario]();
await browser.close();
