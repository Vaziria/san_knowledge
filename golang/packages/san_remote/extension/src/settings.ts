// Shared by the service worker and the popup. The settings live in
// chrome.storage.local: the popup writes them, and the worker attaches again
// when they change.

// The hub the extension attaches to until the popup sets another. A test
// build points it elsewhere (VITE_DEFAULT_SERVER=http://127.0.0.1:<port> npm
// run build), so a throwaway browser never attaches to the real hub.
export const defaultServer: string = import.meta.env.VITE_DEFAULT_SERVER || 'http://127.0.0.1:7476';

// normalizeServer checks a Server setting: an http or https URL, which may
// have a path when the hub is mounted under a prefix on an app's own server
// (http://127.0.0.1:8080/san_remote). It drops trailing slashes, a query and
// a fragment; undefined when the text is not such a URL.
export function normalizeServer(text: string): string | undefined {
  let url: URL;
  try {
    url = new URL(text.trim());
  } catch {
    return undefined;
  }
  if ((url.protocol !== 'http:' && url.protocol !== 'https:') || url.username || url.password) return undefined;
  return url.origin + url.pathname.replace(/\/+$/, '');
}

export interface Settings {
  server: string;
  name: string;
}

export async function loadSettings(): Promise<Settings> {
  const s = await chrome.storage.local.get(['server', 'name']);
  return {
    server: (s.server as string | undefined) || defaultServer,
    name: (s.name as string | undefined) || defaultName(),
  };
}

export function saveSettings(s: Settings): Promise<void> {
  return chrome.storage.local.set(s);
}

function defaultName(): string {
  return navigator.userAgent.includes('Edg/') ? 'Edge' : 'Chrome';
}

// browserId is made once and kept, so the server sees a restarted service
// worker as the same browser.
export async function browserId(): Promise<string> {
  const { browserId } = await chrome.storage.local.get('browserId');
  if (typeof browserId === 'string' && browserId) return browserId;
  const id = crypto.randomUUID();
  await chrome.storage.local.set({ browserId: id });
  return id;
}

// userScriptsAllowed says whether "Allow User Scripts" is on for the
// extension: until it is, chrome.userScripts throws.
export function userScriptsAllowed(): boolean {
  try {
    chrome.userScripts.getScripts().catch(() => {});
    return true;
  } catch {
    return false;
  }
}

export function extensionPage(): string {
  return `chrome://extensions/?id=${chrome.runtime.id}`;
}
