import type { MessageInitShape } from '@bufbuild/protobuf';
import {
  type AttachResponse,
  type BrowserSchema,
  type CloseTabRequest,
  type ExecRequest,
  type FocusTabRequest,
  type ListTabsRequest,
  type NavigateRequest,
  type OpenTabRequest,
  type ReplyRequestSchema,
  type ScreenshotRequest,
  World,
} from '../gen/san/remote/v1/remote_pb';
import { type From, logCommand, logReply } from '../log';
import { browserId, extensionPage, loadSettings, userScriptsAllowed } from '../settings';

// The browser commands of RemoteService, carried out in this browser. This
// one implementation serves both ways in: the hub's Attach stream (index.ts)
// and RemoteService called over a chrome.runtime port by a website
// (services.ts). Both call carryOut, so both are run and logged the same way.
// A request's browser field is not read here: on the hub it picks the
// browser, and over a port it is this browser.

export type Command = AttachResponse['command'];
export type Result = NonNullable<MessageInitShape<typeof ReplyRequestSchema>['result']>;

const defaultTimeout = 30_000;

// carryOut runs one command and logs it, with its reply, for the side panel.
// It does not throw: a failure is the result's error.
export async function carryOut(id: string, cmd: Command, from: From): Promise<Result> {
  const entry = await logCommand(id, cmd, from);
  let result: Result;
  try {
    result = await run(cmd);
  } catch (e) {
    result = { case: 'error', value: e instanceof Error ? e.message : String(e) };
  }
  await logReply(entry, result);
  return result;
}

async function run(cmd: Command): Promise<Result> {
  switch (cmd.case) {
    case 'listTabs':
      return { case: 'listTabs', value: await listTabs(cmd.value) };
    case 'openTab':
      return { case: 'openTab', value: await openTab(cmd.value) };
    case 'focusTab':
      return { case: 'focusTab', value: await focusTab(cmd.value) };
    case 'screenshot':
      return { case: 'screenshot', value: await screenshot(cmd.value) };
    case 'navigate':
      return { case: 'navigate', value: await navigate(cmd.value) };
    case 'closeTab':
      return { case: 'closeTab', value: await closeTab(cmd.value) };
    case 'exec':
      return { case: 'exec', value: await exec(cmd.value) };
  }
  throw new Error(`unknown command ${cmd.case}`);
}

// thisBrowser is this browser as ListBrowsers lists it over a port, where it
// is the only one. attached_at stays empty: nothing is attached there.
export async function thisBrowser(): Promise<MessageInitShape<typeof BrowserSchema>> {
  const { name } = await loadSettings();
  return { id: await browserId(), name, userAgent: navigator.userAgent, extensionVersion: chrome.runtime.getManifest().version };
}

async function listTabs(_req: ListTabsRequest) {
  return { tabs: (await chrome.tabs.query({})).map(toTab) };
}

async function openTab(req: OpenTabRequest) {
  const { url, background, timeoutMs, focus, newWindow } = req;
  const tab = await load(async () => {
    if (newWindow) {
      // The size of the window in use, not state 'maximized': on Windows
      // a window created maximized came out 0x0 and stayed hidden.
      const cur = await chrome.windows.getLastFocused();
      const w = await chrome.windows.create({ url, focused: focus, left: cur.left, top: cur.top, width: cur.width, height: cur.height });
      if (!w) throw new Error('Chrome did not open a window');
      return w.tabs?.[0] ?? (await chrome.tabs.query({ windowId: w.id }))[0];
    }
    const tab = await chrome.tabs.create({ url, active: !background });
    if (focus) await chrome.windows.update(tab.windowId, { focused: true });
    return tab;
  }, timeoutMs);
  return { tab: toTab(tab) };
}

async function focusTab(req: FocusTabRequest) {
  const tab = await target(req.tabId);
  await chrome.tabs.update(tab.id!, { active: true });
  await chrome.windows.update(tab.windowId, { focused: true });
  if ((await chrome.windows.get(tab.windowId)).state === 'minimized') {
    await chrome.windows.update(tab.windowId, { state: 'normal' });
  }
  return { tab: toTab(await chrome.tabs.get(tab.id!)) };
}

async function screenshot(req: ScreenshotRequest) {
  const tab = await target(req.tabId);
  if (!tab.active) await chrome.tabs.update(tab.id!, { active: true });
  const url = await chrome.tabs.captureVisibleTab(tab.windowId, { format: 'png' });
  const png = Uint8Array.from(atob(url.slice(url.indexOf(',') + 1)), (c) => c.charCodeAt(0));
  return { png };
}

async function navigate(req: NavigateRequest) {
  const { url, timeoutMs } = req;
  const id = (await target(req.tabId)).id!;
  const tab = await load(() => chrome.tabs.update(id, { url }) as Promise<chrome.tabs.Tab>, timeoutMs);
  return { tab: toTab(tab) };
}

async function closeTab(req: CloseTabRequest) {
  if (!req.tabId) throw new Error('closing a tab needs its id');
  await chrome.tabs.remove(req.tabId);
  return {};
}

// target is the tab with this id, or with 0 the active tab of the focused window.
async function target(id: number): Promise<chrome.tabs.Tab> {
  if (id) return chrome.tabs.get(id);
  const [tab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
  if (!tab) throw new Error('there is no active tab: give a tab id');
  return tab;
}

interface Outcome {
  json?: string;
  error?: string;
}

async function exec(req: ExecRequest) {
  if (!userScriptsAllowed()) {
    throw new Error(`"Allow User Scripts" is off for San Remote, so it cannot run JavaScript: turn it on at ${extensionPage()}`);
  }
  const tab = await target(req.tabId);
  const ms = req.timeoutMs || defaultTimeout;
  const results = await within(
    chrome.userScripts.execute<Outcome>({
      target: { tabId: tab.id! },
      js: [{ code: wrap(req.code) }],
      world: req.world === World.MAIN ? 'MAIN' : 'USER_SCRIPT',
      injectImmediately: true,
    }),
    ms,
    `the code did not finish in ${ms}ms`,
  );
  const r = results[0];
  if (!r) throw new Error(`nothing ran in tab ${tab.id} (${tab.url})`);
  if (r.error !== undefined) throw new Error(r.error);
  // The wrapper always returns an object, so nothing means the code did not
  // run at all: it does not parse, and Chrome does not say so.
  if (!r.result) throw new Error(await whyNotRun(tab.id!, req.code));
  if (r.result.error !== undefined) throw new Error(r.result.error);
  return { resultJson: r.result.json ?? 'null', tab: toTab(tab) };
}

// syntaxWorld may compile code with new Function, which the page's CSP or the
// default user script world would refuse. It only compiles, never runs.
const syntaxWorld = 'san_remote_syntax';

async function whyNotRun(tabId: number, code: string): Promise<string> {
  await chrome.userScripts.configureWorld({ worldId: syntaxWorld, csp: "script-src 'self' 'unsafe-eval'" });
  const [r] = await chrome.userScripts.execute<string | null>({
    target: { tabId },
    worldId: syntaxWorld,
    js: [{ code: `(() => { try { new (async () => {}).constructor(${JSON.stringify(code)}); return null; } catch (e) { return String(e); } })()` }],
  });
  return r?.result ?? 'the code did not run to the end (did the page navigate away?)';
}

// wrap makes the code the body of an async function. Its value comes back as
// JSON text, so every value arrives the same way, and an error with its stack.
function wrap(code: string): string {
  return `(async () => {
  try {
    const value = await (async () => {
${code}
    })();
    return { json: JSON.stringify(value) ?? 'null' };
  } catch (e) {
    return { error: e instanceof Error ? e.stack || String(e) : String(e) };
  }
})()`;
}

type OnUpdated = Parameters<typeof chrome.tabs.onUpdated.addListener>[0];
type OnRemoved = Parameters<typeof chrome.tabs.onRemoved.addListener>[0];

// load runs change, which creates or updates a tab, and waits until that tab
// has loaded. It listens before the change, so a fast load is not missed.
function load(change: () => Promise<chrome.tabs.Tab>, timeoutMs: number): Promise<chrome.tabs.Tab> {
  const ms = timeoutMs || defaultTimeout;
  return new Promise((resolve, reject) => {
    let id: number | undefined;
    const loaded = new Set<number>();
    const timer = setTimeout(() => finish(new Error(`the page did not finish loading in ${ms}ms`)), ms);
    const onUpdated: OnUpdated = (tabId, info, tab) => {
      if (info.status !== 'complete') return;
      if (id === undefined) loaded.add(tabId);
      else if (tabId === id) finish(undefined, tab);
    };
    const onRemoved: OnRemoved = (tabId) => {
      if (tabId === id) finish(new Error(`tab ${tabId} was closed while it loaded`));
    };
    function finish(err?: Error, tab?: chrome.tabs.Tab) {
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(onUpdated);
      chrome.tabs.onRemoved.removeListener(onRemoved);
      if (err) reject(err);
      else resolve(tab!);
    }
    chrome.tabs.onUpdated.addListener(onUpdated);
    chrome.tabs.onRemoved.addListener(onRemoved);
    change().then(
      async (tab) => {
        id = tab.id!;
        if (loaded.has(id)) finish(undefined, await chrome.tabs.get(id));
      },
      (e) => finish(e instanceof Error ? e : new Error(String(e))),
    );
  });
}

function within<T>(p: Promise<T>, ms: number, message: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error(message)), ms);
  });
  return Promise.race([p, late]).finally(() => clearTimeout(timer));
}

function toTab(t: chrome.tabs.Tab) {
  return {
    id: t.id ?? 0,
    windowId: t.windowId,
    index: t.index,
    active: t.active,
    url: t.url || t.pendingUrl || '',
    title: t.title ?? '',
    status: t.status ?? '',
  };
}
