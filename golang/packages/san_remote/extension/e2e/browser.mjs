// The browser half of the worker-services end-to-end test
// (golang/packages/san_remote/e2e/worker_test.go, which starts this script):
// Playwright's Chromium with a TEST build of the extension loaded, in a
// throwaway profile. The test build must point at the test's own server
// (VITE_DEFAULT_SERVER), never at San Remote on 7476.
//
//   node e2e/browser.mjs <unpacked extension dir>
//
// It prints "ready <extension id>" once the service worker runs, then takes
// commands on stdin, one per line, answering each on stdout:
//   stop-worker   stops the extension's service worker, as Chrome does when
//                 it is idle ("stopped")
//   quit          closes the browser and exits
// SAN_REMOTE_E2E_CHROMIUM may name a chrome.exe to use instead of
// Playwright's own Chromium.

import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { chromium } from 'playwright-core';

const dist = process.argv[2];
if (!dist) {
  console.error('usage: node e2e/browser.mjs <unpacked extension dir>');
  process.exit(2);
}
const path = resolve(dist);
const profile = mkdtempSync(join(tmpdir(), 'san-remote-e2e-'));
const context = await chromium.launchPersistentContext(profile, {
  channel: 'chromium',
  executablePath: process.env.SAN_REMOTE_E2E_CHROMIUM || undefined,
  args: [`--disable-extensions-except=${path}`, `--load-extension=${path}`],
});

const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent('serviceworker', { timeout: 30_000 }));
const id = new URL(worker.url()).host;
console.log(`ready ${id}`);

// stopWorker stops the extension's service worker through the DevTools
// protocol, from a page that stays open (closing the page that owns the
// session first makes stopWorker do nothing).
const page = await context.newPage();
const cdp = await context.newCDPSession(page);
const versions = new Map();
cdp.on('ServiceWorker.workerVersionUpdated', ({ versions: vs }) => {
  for (const v of vs) versions.set(v.versionId, v);
});
await cdp.send('ServiceWorker.enable');

async function stopWorker() {
  const until = Date.now() + 10_000;
  for (;;) {
    const running = [...versions.values()].filter(
      (v) => v.scriptURL.startsWith(`chrome-extension://${id}/`) && v.runningStatus === 'running',
    );
    if (running.length > 0) {
      for (const v of running) await cdp.send('ServiceWorker.stopWorker', { versionId: v.versionId });
      return;
    }
    if (Date.now() > until) throw new Error('the extension has no running service worker');
    await new Promise((r) => setTimeout(r, 100));
  }
}

const lines = createInterface({ input: process.stdin });
for await (const line of lines) {
  const cmd = line.trim();
  if (cmd === 'quit') break;
  try {
    if (cmd === 'stop-worker') {
      await stopWorker();
      console.log('stopped');
    } else if (cmd) {
      console.log(`error unknown command ${cmd}`);
    }
  } catch (e) {
    console.log(`error ${e instanceof Error ? e.message : String(e)}`);
  }
}
await context.close();
rmSync(profile, { recursive: true, force: true });
