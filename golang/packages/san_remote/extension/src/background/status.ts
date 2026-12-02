import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { State, type Status, StatusSchema } from '../gen/san/remote/extension/v1/extension_pb';
import { Feed } from './feed';

// The worker's link to san_remote serve (the hub), which the popup and the
// side panel read through ExtensionService (GetStatus, WatchStatus). Each
// change is also written to chrome.storage.session: the hub pings every 20s,
// and that write is an extension API call, which keeps Chrome from stopping
// the worker as idle.

export interface Link {
  state: 'connecting' | 'connected' | 'disconnected';
  server: string;
  // When it entered this state, in ms.
  since: number;
  // The server's last ping, while connected.
  lastPing?: number;
  error?: string;
}

const states = { connecting: State.CONNECTING, connected: State.CONNECTED, disconnected: State.DISCONNECTED };

// STATE_UNSPECIFIED until the first attach starts.
let current: Status = create(StatusSchema);

export const statusFeed = new Feed<Status>();

export function currentStatus(): Status {
  return current;
}

export async function setLink(link: Link): Promise<void> {
  current = create(StatusSchema, {
    state: states[link.state],
    server: link.server,
    since: timestampFromMs(link.since),
    lastPing: link.lastPing ? timestampFromMs(link.lastPing) : undefined,
    error: link.error ?? '',
  });
  statusFeed.publish(current);
  await chrome.storage.session.set({ status: link });
}
