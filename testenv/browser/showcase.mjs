// Captures the console pages used as README examples.
//
// One browser session signs in to a running lab, waits for every page to finish loading its data
// and writes one 1920x1080 PNG per page. The viewport and the device scale factor are fixed, so the
// captured layout matches what an operator sees on a 1080p desktop. Traffic-dependent pages are
// resolved from the live console API first; the run fails instead of writing an empty example.
//
// Required environment:
//   SAFEAGENT_BASE_URL          gateway origin (default http://host.docker.internal:8080)
//   SAFEAGENT_ADMIN_PASSWORD    administrator password
//   SAFEAGENT_PROJECT           id of the lab project whose calls and trajectories are shown
// Optional environment:
//   SAFEAGENT_ADMIN_NEW_PASSWORD  new password when the administrator must change it at sign-in
//   SAFEAGENT_SCREENSHOTS         output directory (default /screenshots)
//   SAFEAGENT_SHOWCASE_PAGES      comma-separated page names; defaults to the README selection
import { chromium } from 'playwright';
import fs from 'node:fs';

const base = (process.env.SAFEAGENT_BASE_URL ?? 'http://host.docker.internal:8080').replace(
  /\/+$/,
  '',
);
const consoleBase = `${base}/console`;
const password = process.env.SAFEAGENT_ADMIN_PASSWORD;
const nextAdminPassword = process.env.SAFEAGENT_ADMIN_NEW_PASSWORD;
const projectId = process.env.SAFEAGENT_PROJECT;
const shots = process.env.SAFEAGENT_SCREENSHOTS ?? '/screenshots';
const requested = (process.env.SAFEAGENT_SHOWCASE_PAGES ?? '')
  .split(',')
  .map((value) => value.trim())
  .filter(Boolean);
if (!password || !projectId) {
  console.error('SAFEAGENT_ADMIN_PASSWORD and SAFEAGENT_PROJECT are required');
  process.exit(2);
}
fs.mkdirSync(shots, { recursive: true });

const viewport = { width: 1920, height: 1080 };
const failures = [];
let steps = 0;

const browser = await chromium.launch({ args: ['--no-sandbox'] });
const context = await browser.newContext({
  viewport,
  deviceScaleFactor: 1,
  colorScheme: 'light',
  locale: 'en-US',
  reducedMotion: 'reduce',
});
await context.addInitScript(() => localStorage.setItem('safeagent-locale', 'en'));
const page = await context.newPage();

page.on('pageerror', (error) => failures.push(`pageerror: ${error.message}`));
page.on('console', (message) => {
  if (message.type() === 'error') failures.push(`console: ${message.text()}`);
});
page.on('response', (response) => {
  if (response.status() >= 400 && response.url().includes('/console/api/')) {
    failures.push(`http ${response.status()}: ${response.url()}`);
  }
});

async function api(path) {
  const response = await page.request.fetch(`${consoleBase}/api${path}`, {
    method: 'GET',
    headers: { 'X-SafeAgent-Request': '1', Origin: base },
  });
  const text = await response.text();
  if (!response.ok()) throw new Error(`GET ${path} -> HTTP ${response.status()}`);
  return text === '' ? null : JSON.parse(text);
}

async function settled() {
  await page.waitForLoadState('networkidle', { timeout: 20_000 }).catch(() => {});
  await page.waitForTimeout(1_800);
}

async function goto(path) {
  const response = await page.goto(consoleBase + path, { waitUntil: 'domcontentloaded' });
  if (response && response.status() >= 400) throw new Error(`HTTP ${response.status()} ${path}`);
  await page.waitForSelector('main h1', { timeout: 30_000 });
  await settled();
  const text = await page.locator('body').innerText();
  if (text.includes('The page could not be loaded.')) throw new Error(`error boundary: ${path}`);
}

async function expectText(text) {
  await page.getByText(text, { exact: false }).first().waitFor({ timeout: 20_000 });
}

async function shot(name) {
  await page.screenshot({ path: `${shots}/${name}.png`, animations: 'disabled' });
  const size = await page.evaluate(() => [window.innerWidth, window.innerHeight]);
  if (size[0] !== viewport.width || size[1] !== viewport.height) {
    throw new Error(`${name}: viewport is ${size.join('x')}`);
  }
  steps += 1;
  console.log(`captured ${name}.png (${size.join('x')})`);
}

async function signIn() {
  await page.goto(`${consoleBase}/login`, { waitUntil: 'domcontentloaded' });
  await page.waitForSelector('form', { timeout: 30_000 });
  await page.getByLabel('Username').fill('admin');
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.waitForURL((url) => !url.pathname.endsWith('/login'), { timeout: 30_000 });
  if (page.url().includes('/password')) {
    if (!nextAdminPassword) {
      throw new Error(
        'the administrator must change the password; set SAFEAGENT_ADMIN_NEW_PASSWORD',
      );
    }
    await page.getByLabel('Current password').fill(password);
    await page.getByLabel('New password', { exact: true }).fill(nextAdminPassword);
    await page.getByLabel('Repeat new password').fill(nextAdminPassword);
    await page.getByRole('button', { name: 'Update password', exact: true }).click();
    await page.waitForURL((url) => !url.pathname.endsWith('/password'), { timeout: 30_000 });
  }
  await page.waitForSelector('main h1', { timeout: 30_000 });
  await settled();
}

// Traffic pages prefer an agent session: its call detail carries tool events and findings, and its
// trajectory shows the multi-turn ledger instead of a single request.
async function pickRecords() {
  const keys = await api(`/projects/${projectId}/keys`);
  const agentKey = keys.find((key) => /claude|codex|gemini|pi/i.test(key.label)) ?? keys[0];
  let items = [];
  if (agentKey) {
    const agentCalls = await api(
      `/projects/${projectId}/calls?agent_key_id=${agentKey.id}&limit=100`,
    );
    items = (agentCalls.items ?? []).filter((item) => item.lane === 'main');
  }
  if (items.length === 0) {
    const calls = await api(`/projects/${projectId}/calls?limit=100`);
    items = calls.items ?? [];
  }
  if (items.length === 0) throw new Error('the lab project has no calls to show');
  const completed = items
    .filter((item) => item.state === 'completed' && item.trajectory_id)
    .sort((left, right) => right.finding_count - left.finding_count);
  // A settled call lists every attempt as succeeded; older projections can still say running.
  let call = completed[0] ?? items[0];
  for (const candidate of completed.slice(0, 20)) {
    const detail = await api(`/projects/${projectId}/calls/${candidate.id}`);
    const attempts = detail.attempts ?? [];
    if (attempts.length > 0 && attempts.every((attempt) => attempt.result === 'succeeded')) {
      call = candidate;
      break;
    }
  }
  if (!call.trajectory_id) throw new Error('the chosen call has no trajectory');
  const trajectory = { id: call.trajectory_id };
  return { call, trajectory };
}

const pages = {
  monitor: { path: () => '/monitor', ready: () => expectText('Requests') },
  overview: {
    path: () => `/projects/${projectId}/overview`,
    ready: () => expectText('Requests (main lane)'),
  },
  calls: {
    path: () => `/projects/${projectId}/calls`,
    ready: async () => {
      await page.getByRole('list', { name: 'Call list' }).first().waitFor({ timeout: 20_000 });
    },
  },
  call: {
    path: ({ call }) => `/projects/${projectId}/calls?call=${call.id}`,
    ready: ({ call }) => expectText(call.public_model || 'Integrity'),
  },
  trajectory: {
    path: ({ trajectory }) => `/projects/${projectId}/trajectories/${trajectory.id}`,
    ready: () => expectText('Coverage'),
  },
  policies: { path: () => `/projects/${projectId}/policies`, ready: () => expectText('Policy') },
  redaction: { path: () => `/projects/${projectId}/redaction`, ready: () => expectText('Rules') },
  channels: { path: () => '/channels', ready: () => expectText('DeepSeek') },
};

try {
  await signIn();
  const records = await pickRecords();
  const selection = requested.length > 0 ? requested : Object.keys(pages);
  for (const name of selection) {
    const definition = pages[name];
    if (!definition) throw new Error(`unknown showcase page: ${name}`);
    try {
      await goto(definition.path(records));
      await definition.ready(records);
      await page.waitForTimeout(600);
      await shot(`console-${name}`);
    } catch (error) {
      failures.push(`${name}: ${error.message}`);
    }
  }
} catch (error) {
  failures.push(error.message);
} finally {
  await browser.close();
}

if (failures.length > 0) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log(`console showcase captured ${steps} pages at ${viewport.width}x${viewport.height}`);
