import { Code, ConnectError, createContextKey, type HandlerContext, type Interceptor } from '@connectrpc/connect';

// The browser and tab a call is for: Go code sets them with
// san_remote.WithTarget, and they travel as Connect request headers (the
// user, 2026-12-03: "and what browser and tab we remote identity is passed
// in connect rpc context"). Every service method reads them with
// ctx.values.get(targetKey), for calls through the hub and over ports alike.

// The headers, as the hub (golang/packages/san_remote/hub/worker.go) and
// the Go SDK (san_remote.BrowserHeader, TabHeader) name them.
export const browserHeader = 'San-Remote-Browser';
export const tabHeader = 'San-Remote-Tab';

// Target is what a call's headers say. browser is the id or name the caller
// picked this browser by (undefined when it left the pick to the hub, with
// one browser attached); tab is a tab id, undefined when none was sent.
export interface Target {
  browser?: string;
  tab?: number;
}

// targetKey holds the call's Target. It is {} when the caller sent neither
// header, so `ctx.values.get(targetKey).tab` is safe to read.
export const targetKey = createContextKey<Target>({}, { description: 'san_remote target' });

// targetFrom reads the headers. A tab that is not a positive integer is left
// out (the hub refuses such a header before it gets here).
export function targetFrom(header: Headers): Target {
  const target: Target = {};
  const browser = header.get(browserHeader)?.trim();
  if (browser) target.browser = browser;
  const tab = header.get(tabHeader)?.trim();
  if (tab && /^\d+$/.test(tab) && Number(tab) > 0 && Number(tab) <= 0x7fffffff) target.tab = Number(tab);
  return target;
}

// readTarget is the server interceptor that sets targetKey from the headers.
export const readTarget: Interceptor = (next) => (req) => {
  req.contextValues.set(targetKey, targetFrom(req.header));
  return next(req);
};

// requireTab is the call's tab, for a method that needs one. Without a tab
// it fails invalid_argument (the convention for every worker service): a
// method never guesses a tab such as the active one.
export function requireTab(ctx: HandlerContext): number {
  const { tab } = ctx.values.get(targetKey);
  if (tab === undefined) {
    throw new ConnectError(
      `${ctx.method.parent.typeName}/${ctx.method.name} needs a tab: send the ${tabHeader} header ` +
        '(san_remote.WithTarget(ctx, san_remote.Target{Tab: id}) in Go)',
      Code.InvalidArgument,
    );
  }
  return tab;
}
