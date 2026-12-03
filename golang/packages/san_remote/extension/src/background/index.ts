import { type Client, ConnectError, createClient } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { createCallHandler, serveServiceWorker } from '@wargasipil/connectrpc-service-worker';
import { type AttachResponse, BrowserService } from '../gen/san/remote/v1/remote_pb';
import { browserId, loadSettings } from '../settings';
import { allowLoopback, requestGate } from './access';
import { carryOut } from './commands';
import { routes } from './services';
import { setLink } from './status';
import { readTarget } from './target';
import { announcedServices, cancelAll, cancelCall, serveCall } from './tunnel';

// The service worker attaches to san_remote and runs the commands that come
// down the Attach stream. Chrome stops an idle worker after 30s, and any
// extension API call resets that timer, so each ping (every 20s) saves the
// status. When the worker was stopped anyway, or the server is not running,
// the "reattach" alarm wakes it every 30s to try again.
//
// It also serves Connect services over chrome.runtime ports (services.ts):
// ExtensionService to its own popup and side panel, and RemoteService, the
// same commands, to websites on this computer's loopback (access.ts). This
// runs first, at the top level: a call that wakes a stopped worker only
// reaches listeners added while the script first runs.
//
// The worker services (services.ts) are also served to Go code through the
// hub (tunnel.ts): the worker announces them when it attaches, and runs the
// rpc_calls that come down the Attach stream through hubCalls, a handler
// with the same routes, gate and interceptors as the ports.
const serveOptions = { routes: routes(() => void attach()), requestGate, interceptors: [readTarget] };
serveServiceWorker({ ...serveOptions, allowOrigins: allowLoopback });
const hubCalls = createCallHandler(serveOptions);
const announced = announcedServices(hubCalls);

let current: AbortController | undefined;
let retry: ReturnType<typeof setTimeout> | undefined;
let backoff = 1000;

async function attach(): Promise<void> {
  if (current) return;
  clearTimeout(retry);
  const abort = new AbortController();
  current = abort;
  const { server, name } = await loadSettings();
  // Binary, because it skips fields this build does not know, so a newer
  // server works before the extension is reloaded. JSON would refuse them.
  const client = createClient(BrowserService, createConnectTransport({ baseUrl: server, useBinaryFormat: true }));
  await setLink({ state: 'connecting', server, since: Date.now() });
  let error: string;
  try {
    const stream = client.attach(
      {
        browserId: await browserId(),
        name,
        userAgent: navigator.userAgent,
        extensionVersion: chrome.runtime.getManifest().version,
        services: announced,
      },
      { signal: abort.signal },
    );
    let since = 0;
    for await (const msg of stream) {
      if (msg.command.case === 'ping') {
        since ||= Date.now();
        backoff = 1000;
        await setLink({ state: 'connected', server, since, lastPing: Date.now() });
        continue;
      }
      if (msg.command.case === 'rpcCall') {
        void serveCall(client, hubCalls, announced, msg.commandId, msg.command.value, server);
        continue;
      }
      if (msg.command.case === 'rpcCancel') {
        cancelCall(msg.commandId, msg.command.value.reason);
        continue;
      }
      void answer(client, msg);
    }
    error = 'the server closed the connection';
  } catch (e) {
    error = ConnectError.from(e).message;
  } finally {
    if (current === abort) current = undefined;
    // The hub dropped this link's calls; nothing more of them can reach it.
    cancelAll('the link to the hub closed');
  }
  if (abort.signal.aborted) return; // the settings changed, and a new attach has started
  await setLink({ state: 'disconnected', server, since: Date.now(), error });
  retry = setTimeout(() => void attach(), backoff);
  backoff = Math.min(backoff * 2, 30_000);
}

// answer runs one command from the hub, with the code websites' calls use too.
async function answer(client: Client<typeof BrowserService>, msg: AttachResponse): Promise<void> {
  const result = await carryOut(msg.commandId, msg.command, { path: 'hub' });
  try {
    await client.reply({ commandId: msg.commandId, result });
  } catch (e) {
    console.warn('san_remote: reply failed', e);
  }
}

chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === 'reattach') void attach();
});
chrome.storage.onChanged.addListener((changes, area) => {
  if (area === 'local' && ('server' in changes || 'name' in changes)) {
    current?.abort();
    current = undefined;
    backoff = 1000;
    void attach();
  }
});

void chrome.alarms.create('reattach', { periodInMinutes: 0.5 });
void attach();
