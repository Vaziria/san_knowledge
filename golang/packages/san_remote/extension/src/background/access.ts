import { Code, ConnectError, type HandlerContext } from '@connectrpc/connect';
import { callerKey } from '@wargasipil/connectrpc-service-worker';
import { ExtensionService } from '../gen/san/remote/extension/v1/extension_pb';

// Who may call the worker's services over chrome.runtime ports.
//
// Websites: any page served on this computer's loopback, on any port, over
// http or https, on localhost, 127.0.0.1 or [::1] (the user, 2026-12-03,
// answering "1c 2b 3a 4a": 2b). Chrome lets them connect through the
// manifest's externally_connectable (a pattern without a port matches every
// port), and allowLoopback checks the origin once more. They may call all of
// RemoteService, Exec included (3a), and nothing else: any page served on
// this machine's loopback can run code in the signed-in browser.
//
// The extension's own pages (the popup, the side panel) may call everything.

const loopbackHosts = new Set(['localhost', '127.0.0.1', '[::1]']);

// allowLoopback is serveServiceWorker's allowOrigins: true for an http or
// https origin on a loopback host, any port. http://127.0.0.1.evil.com and
// http://localhost.example are not loopback.
export function allowLoopback(origin: string): boolean {
  let url: URL;
  try {
    url = new URL(origin);
  } catch {
    return false;
  }
  return (url.protocol === 'http:' || url.protocol === 'https:') && loopbackHosts.has(url.hostname) && url.origin === origin;
}

// requestGate keeps ExtensionService to the extension's own pages: not
// websites, not content scripts, which run inside web pages (their origin is
// the page's), and not the hub: calls tunnelled through it (tunnel.ts) come
// as an external caller with the hub server's origin, and the worker never
// announces ExtensionService to it either.
export function requestGate(ctx: HandlerContext): void {
  if (ctx.service.typeName !== ExtensionService.typeName) return;
  const caller = ctx.values.get(callerKey);
  if (caller && !caller.external && caller.origin === location.origin) return;
  throw new ConnectError(
    `${ExtensionService.name} is only for San Remote's own pages, not ${caller?.origin ?? 'this caller'}`,
    Code.PermissionDenied,
  );
}
