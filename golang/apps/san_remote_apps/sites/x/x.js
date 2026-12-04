// What san_remote knows of X's pages, with the interface in English: the home
// page, the compose dialog (/compose/post) and its schedule dialog, Drafts'
// Scheduled tab, a profile's posts and a post's page. Like threads.js, it runs
// in the extension's isolated world, where the page cannot see it.
//
// X has two web clients. The old one (found 2026-10-24) marks its controls
// with data-testid attributes. The new one (found 2026-12-03, Base UI "xds"
// components) has dropped nearly all of them: its controls are known by their
// role, aria-label, href, data-slot and data-engagement-action instead, and
// the composer's editors are plain <textarea>s. Every element below is looked
// up through one finder that tries the old test id first and the new markup
// after it, so both clients work. Clicks are .click() on the element that has
// the handler; the waits and the pace are in Go. The compose dialog only
// renders in a shown page.
globalThis.__sanX = (() => {
  const vis = (e) => {
    if (!e) return false;
    const r = e.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  // live: shown, and not a Base UI popup on its way out (data-closed,
  // data-ending-style), which stays in the page while it animates away, and
  // for good in a background tab.
  const live = (e) => vis(e) && !e.hasAttribute('data-closed') && !e.hasAttribute('data-ending-style');
  const all = (root, sel) => [...(root ?? document).querySelectorAll(sel)];
  // find is the first live element of the first selector that has one: the
  // old client's selector first, the new client's after it.
  const find = (root, ...sels) => {
    for (const s of sels) {
      const e = all(root, s).find(live);
      if (e) return e;
    }
    return null;
  };
  const tid = (root, id) => find(root, `[data-testid="${id}"]`);
  // label is what a button says. A button whose words change (Post to
  // Schedule) keeps the old words, absolutely placed and fading out, in a
  // span with data-motion-pop-id until the animation ends, which in a
  // background tab is never; those words are not counted.
  const label = (b) => {
    if (!b) return '';
    let t = b.innerText ?? '';
    for (const k of b.querySelectorAll('[data-motion-pop-id]')) t = t.replace(k.innerText, '');
    return t.replace(/\s+/g, ' ').trim();
  };
  const buttons = (root) => all(root, 'button, [role=button]').filter(live);
  const buttonLabelled = (root, re) => buttons(root).find((b) => re.test(label(b)));
  const ariaButton = (root, name) => find(root, `button[aria-label="${name}"], [role=button][aria-label="${name}"]`);
  // press clicks e as a mouse does: the focus leaves the editor first. With
  // .click() alone the editor keeps it, and "Add post" then empties the post
  // instead of adding one (2026-10-24).
  const press = (e) => {
    if (!e) return false;
    document.activeElement?.blur?.();
    e.focus?.();
    e.click();
    return true;
  };
  // A toast of the new client is a Base UI toast: a dialog in an aria-live
  // region. It is no dialog of the page's.
  const toastSel = '[data-testid=toast], [role=alert], [data-slot*=toast], [aria-live] [role=dialog], [aria-live] [role=alertdialog]';
  const dialogs = () => all(document, '[role=dialog], [role=alertdialog]').filter((d) => live(d) && !d.closest('[aria-live]') && !d.matches('[data-slot*=toast]'));
  const dialog = () => dialogs().pop();

  // ---- the composer ----
  const oldEditors = (root) => all(root, '[data-testid^=tweetTextarea_]').filter((e) => /^tweetTextarea_\d+$/.test(e.dataset.testid));
  const newEditors = (root) => all(root, 'textarea').filter((e) => !e.closest('[aria-hidden=true]'));
  const editorsIn = (root) => {
    const old = oldEditors(root);
    return old.length ? old : newEditors(root);
  };
  // The compose dialog: the top dialog with an editor. The home page has an
  // editor of its own behind it, so editors are looked up in here; the
  // schedule dialog and X's questions open over it.
  const composer = () => dialogs().filter((d) => editorsIn(d).length).pop() ?? null;
  const editors = () => (composer() ? editorsIn(composer()) : []);
  const editor = (i) => editors()[i] ?? null;
  const isTextarea = (e) => e?.tagName === 'TEXTAREA';
  // A post's attachments are the ones after its editor and before the next.
  const owner = (el) => {
    let o = -1;
    editors().forEach((e, i) => {
      if (e.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING) o = i;
    });
    return o;
  };
  // The composer's button: Post, Post all, or Schedule once a time is set.
  const submitButton = (c) => tid(c, 'tweetButton') ?? (c ? buttons(c).filter((b) => /^(Post|Post all|Schedule|Schedule all|Update)$/.test(label(b))).pop() : null) ?? null;
  const fileInput = (c) => c?.querySelector('input[data-testid=fileInput]') ?? c?.querySelector('input[type=file]') ?? null;
  // The media a post shows: the old client's attachments, the new client's
  // media tiles (li[data-media-tile], one per image or video).
  const mediaOf = (c) => {
    const old = all(c, '[data-testid=attachments]');
    if (old.length) return old.map((a) => ({ el: a, n: a.querySelectorAll('img, video').length }));
    return all(c, '[data-media-tile]').map((t) => ({ el: t, n: 1 }));
  };

  // ---- the schedule dialog ----
  const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
  // The old client's dropdowns. Their ids change each time it opens, so
  // each is known by its options.
  const selects = () => {
    const sel = all(dialog(), 'select').filter(vis);
    const values = (s) => [...s.options].map((o) => o.value);
    const month = sel.find((s) => [...s.options].some((o) => o.text === 'January'));
    return {
      month,
      // Every month has a 28th; not every month a 31st.
      day: sel.find((s) => s !== month && values(s).includes('28') && !values(s).includes('59')),
      year: sel.find((s) => values(s).some((v) => /^\d{4}$/.test(v))),
      hour: sel.find((s) => s !== month && values(s).includes('12') && !values(s).includes('13')),
      minute: sel.find((s) => values(s).includes('59')),
      ampm: sel.find((s) => values(s).includes('am')),
    };
  };
  const hasSelects = (s) => !!(s.month && s.day && s.year && s.hour && s.minute && s.ampm);
  const setSelect = (s, v) => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(s, String(v));
    s.dispatchEvent(new Event('change', { bubbles: true }));
  };
  // The new client's schedule dialog is a calendar: a month with Previous
  // month and Next month, a grid of days (each a button labelled
  // "Thursday, December 10, 2026"), a time input (24-hour "09:00") and a
  // Schedule button that sets the time in the composer.
  const calendar = () => {
    const d = dialogs().filter((x) => x.querySelector('[role=grid]') && x.querySelector('input[type=time]')).pop();
    return d ? { d, grid: d.querySelector('[role=grid]'), time: d.querySelector('input[type=time]') } : null;
  };
  const monthShown = (cal) => {
    const b = all(cal.d, 'button[aria-haspopup=menu]').find((x) => /^[A-Z][a-z]+ \d{4}$/.test(x.getAttribute('aria-label') ?? ''));
    const m = /^([A-Z][a-z]+) (\d{4})$/.exec(b?.getAttribute('aria-label') ?? '');
    return m ? { month: MONTHS.indexOf(m[1]) + 1, year: +m[2] } : null;
  };
  const dayButton = (cal, year, month, day) => all(cal.grid, 'button').find((b) => (b.getAttribute('aria-label') ?? '').endsWith(`, ${MONTHS[month - 1]} ${day}, ${year}`));
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const pad = (n) => String(n).padStart(2, '0');
  const DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
  // line is "Will send on Fri, Nov 20, 2026 at 9:00 AM", in the composer once
  // a time is confirmed, and in the old schedule dialog while it is chosen.
  const lineIn = (el) => (el?.innerText ?? '').split('\n').map((l) => l.trim()).find((l) => /^Will send on /.test(l)) ?? '';

  // ---- Drafts ----
  // The rows of Drafts' tab: the old client's unsentTweet; the new client's
  // row button (labelled by the row) or, in Edit mode, the row's label with
  // its checkbox.
  const unsent = () => {
    const d = dialog();
    const old = all(d, '[data-testid=unsentTweet]').filter(vis);
    if (old.length) return old;
    return all(d, 'button[aria-labelledby$="-post"], label[id$="-label"]').filter((e) => vis(e) && (e.tagName === 'BUTTON' || e.querySelector('[role=checkbox], input[type=checkbox]')));
  };
  const rowBody = (r) => (r.tagName === 'BUTTON' && r.getAttribute('aria-labelledby') ? document.getElementById(r.getAttribute('aria-labelledby')) : r) ?? r;
  // The confirming question (Discard post?, Delete?): the old sheet, or a
  // new dialog with footer actions and no editor.
  const sheet = () => tid(document, 'confirmationSheetDialog') ?? dialogs().filter((d) => d.querySelector('[data-slot=xds-modal-footer-actions]') && !editorsIn(d).length).pop() ?? null;
  const sheetButton = (re) => {
    const s = sheet();
    const f = s?.querySelector('[data-slot=xds-modal-footer-actions]') ?? s;
    return f ? buttonLabelled(f, re) : null;
  };

  // ---- posts ----
  // statusOf is the post id a link such as /user/status/123 names.
  const statusOf = (href) => /^\/[A-Za-z0-9_]+\/status\/(\d+)$/.exec(href ?? '')?.[1] ?? /\/status\/(\d+)$/.exec(href ?? '')?.[1] ?? '';
  // A timeline cell is an article in no other. In the new client a repost
  // is an article holding "You reposted" and the post's own article; a
  // quoted post is an article inside the post's.
  const tops = () => all(document, 'article').filter((a) => !a.parentElement?.closest('article'));
  const postOf = (top) => [...top.children].find((c) => c.tagName === 'ARTICLE') ?? top;
  const own = (post, sel) => all(post, sel).filter((e) => e.closest('article') === post);
  const contextOf = (top) => {
    const old = tid(top, 'socialContext');
    if (old) return old;
    const inner = postOf(top);
    return inner === top ? null : all(top, 'a').find((a) => !inner.contains(a)) ?? null;
  };
  // linkOf is the path of the post's own page: the old client's <time>
  // link, or the new client's first link to /<handle>/status/<id>.
  const linkOf = (post) => {
    const t = own(post, 'time')[0]?.closest('a')?.getAttribute('href');
    if (t) return t;
    return own(post, 'a[href*="/status/"]').map((a) => a.getAttribute('href')).find((h) => /^\/[A-Za-z0-9_]+\/status\/\d+$/.test(h)) ?? '';
  };
  // atOf is when the post was made: its <time>, else the time in its id
  // (X's ids carry their milliseconds since 2010-11-04 01:42:54.657 UTC).
  const atOf = (post, href) => {
    const t = own(post, 'time')[0]?.getAttribute('datetime');
    if (t) return t;
    const id = statusOf(href);
    return id ? new Date(Number((BigInt(id) >> 22n) + 1288834974657n)).toISOString() : '';
  };
  const textOf = (post) => (tid(post, 'tweetText') ?? own(post, 'div[dir=auto][lang]')[0])?.innerText ?? '';
  const cells = () =>
    tops().map((top) => {
      const post = postOf(top);
      const href = linkOf(post);
      return { top, post, href, context: contextOf(top)?.innerText.trim() ?? '' };
    });
  // focal is post id's article on its page: the one whose own link goes to
  // it. Replies under it and the post it answers have their own.
  const focal = (id) => cells().find((c) => statusOf(c.href) === id)?.post ?? null;
  const repostButton = (post) => tid(post, 'unretweet') ?? tid(post, 'retweet') ?? own(post, '[data-engagement-action=retweet] button').find(live) ?? null;
  const reposted = (post) => {
    if (tid(post, 'unretweet')) return true;
    if (tid(post, 'retweet')) return false;
    return repostButton(post)?.getAttribute('aria-pressed') === 'true';
  };
  // What X shows for a page or post that is not there.
  const goneLine = /^(Hmm\.\.\.this page doesn.t exist|This account doesn.t exist|Account suspended|This Post (is|was|has been|violated)|This post (is|was|has been|violated)|You.re unable to view this Post)/;
  const gone = () => {
    const old = all(document, '[data-testid="error-detail"], [data-testid="emptyState"]').filter(vis).map((e) => e.innerText.trim()).find(Boolean);
    if (old) return old;
    const lines = (document.querySelector('main')?.innerText ?? '').split('\n').map((l) => l.trim()).filter(Boolean);
    const i = lines.findIndex((l) => goneLine.test(l));
    return i < 0 ? '' : lines.slice(i).join('\n');
  };
  // An empty timeline: the old client's emptyState, or the new one's words.
  const emptyLine = /^(You haven.t|.+ hasn.t (posted|reposted)|Nothing to see here|No posts yet)/;
  const empty = () => {
    const old = tid(document, 'emptyState');
    if (old) return old.innerText.trim();
    if (document.querySelector('article')) return '';
    const e = find(document.querySelector('main'), '[data-slot*=empty-state]');
    if (e) return e.innerText.trim();
    return (document.querySelector('main')?.innerText ?? '').split('\n').map((l) => l.trim()).find((l) => emptyLine.test(l)) ?? '';
  };
  const menuItems = () => all(document, '[role=menu] [role=menuitem]').filter((m) => live(m) && live(m.closest('[role=menu]')));
  const toasts = () => all(document, toastSel).filter(vis).map((t) => t.innerText.trim()).filter(Boolean);
  // The signed-in account's button in the side bar: its name, then @handle.
  const accountButton = () =>
    tid(document, 'SideNav_AccountSwitcher_Button') ??
    ariaButton(document, 'Account menu') ??
    all(document, 'button[aria-haspopup=menu]').find((b) => live(b) && !b.closest('main, article, [role=dialog]') && /\n@\w+/.test(b.innerText ?? '')) ??
    null;
  const staged = new Map();
  const bytes = (b64) => {
    if (Uint8Array.fromBase64) return Uint8Array.fromBase64(b64);
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let k = 0; k < bin.length; k++) out[k] = bin.charCodeAt(k);
    return out;
  };

  return {
    // state is what the page shows, for the waits.
    state() {
      const c = composer();
      const s = selects();
      const submit = submitButton(c);
      return {
        url: location.href,
        lang: document.documentElement.lang,
        visible: document.visibilityState === 'visible',
        signedIn: !!accountButton(),
        signedOut: !!document.querySelector('[data-testid=loginButton], a[href="/login"], a[href="/i/flow/login"]'),
        composer: !!c,
        posts: editors().length,
        schedule: hasSelects(s) || !!calendar(),
        line: lineIn(hasSelects(s) ? dialog() : c),
        submit: label(submit),
        enabled: !!submit && !submit.disabled && submit.getAttribute('aria-disabled') !== 'true',
        sheet: !!sheet(),
        toasts: toasts(),
        // notices are the composer's own messages, such as the red "Some of
        // your media failed to upload." it shows when X refuses a post.
        notices: all(c, '[role=status], [role=alert]').filter(vis).map((n) => n.innerText.trim()).filter(Boolean),
      };
    },
    // account is the signed-in account, from the side bar's account button:
    // its name, then @handle. The new client's button also has the avatar,
    // whose alt is the @handle, for when the two are not on lines of their
    // own.
    account() {
      const b = accountButton();
      if (!b) return null;
      const lines = b.innerText.split('\n').map((l) => l.trim()).filter(Boolean);
      let handle = lines.find((l) => l.startsWith('@'))?.slice(1) ?? '';
      handle ||= (b.querySelector('img[alt^="@"]')?.getAttribute('alt') ?? '').slice(1) || (/@(\w{1,15})$/.exec(lines.join(' '))?.[1] ?? '');
      let name = lines.find((l) => !l.startsWith('@')) ?? '';
      if (handle && name.endsWith('@' + handle)) name = name.slice(0, -handle.length - 1).trim();
      return { name, handle };
    },
    openComposer: () => press(tid(document, 'SideNav_NewTweet_Button') ?? find(document, 'a#sidebar-compose-post', 'nav a[href="/compose/post"]', 'a[aria-label="Post"][href="/compose/post"]')),
    // paste puts text into post i's editor, as a person pastes it: the old
    // client's editor takes a paste event; the new client's textarea takes
    // the text through the browser's own insertText, which React sees.
    paste(i, text) {
      const ed = editor(i);
      if (!ed) return false;
      ed.focus();
      if (isTextarea(ed)) {
        ed.setSelectionRange(ed.value.length, ed.value.length);
        if (!document.execCommand('insertText', false, text) || !ed.value.endsWith(text)) {
          Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(ed, ed.value + text);
          ed.dispatchEvent(new Event('input', { bubbles: true }));
        }
        return true;
      }
      const data = new DataTransfer();
      data.setData('text/plain', text);
      ed.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
      return true;
    },
    text: (i) => {
      const ed = editor(i);
      return ed ? (isTextarea(ed) ? ed.value : ed.innerText) : null;
    },
    addPost: () => press(tid(composer(), 'addButton') ?? ariaButton(composer(), 'Add another post')),
    // canAddPost says "Add post" is there to press: the new client hides it
    // while a post's media is still uploading.
    canAddPost() {
      const b = tid(composer(), 'addButton') ?? ariaButton(composer(), 'Add another post');
      return !!b && !b.disabled && b.getAttribute('aria-disabled') !== 'true';
    },
    focus(i) {
      const ed = editor(i);
      if (!ed) return false;
      ed.focus();
      return true;
    },
    stage(id, piece) {
      staged.set(id, (staged.get(id) ?? '') + piece);
      return staged.get(id).length;
    },
    // attach gives post i the staged files through the composer's file input,
    // as if they were chosen in its file dialog. The input adds to the post
    // that has the cursor; the new client knows that post by a click in it.
    attach(i, files) {
      const ed = editor(i);
      const input = fileInput(composer());
      if (!ed || !input) return 'no editor or file input';
      ed.focus();
      if (isTextarea(ed)) ed.click();
      const list = new DataTransfer();
      for (const f of files) {
        list.items.add(new File([bytes(staged.get(f.id) ?? '')], f.name, { type: f.type }));
        staged.delete(f.id);
      }
      input.files = list.files;
      input.dispatchEvent(new Event('change', { bubbles: true }));
      return '';
    },
    // media is how many images and videos post i shows.
    media: (i) =>
      mediaOf(composer())
        .filter((a) => owner(a.el) === i)
        .reduce((n, a) => n + a.n, 0),
    // openSchedule presses Schedule post. With a tall video attached the new
    // client's toolbar runs out of room and folds Schedule post into its More
    // menu (2026-12-03: the button is there but 0x0): then More is pressed and
    // the menu's Schedule item after it.
    async openSchedule() {
      const direct = tid(composer(), 'scheduleOption') ?? ariaButton(composer(), 'Schedule post');
      if (direct) return press(direct);
      const scheduleItem = () => menuItems().find((m) => /^\s*schedule/i.test(m.innerText || m.getAttribute('aria-label') || ''));
      let item = scheduleItem();
      if (!item) {
        const more = ariaButton(composer(), 'More');
        if (!more) return false;
        press(more);
        for (let i = 0; i < 20 && !item; i++) {
          await new Promise((r) => setTimeout(r, 100));
          item = scheduleItem();
        }
      }
      return press(item);
    },
    // setWhen sets the schedule dialog to the time, and returns what it then
    // holds. The new client's calendar turns month by month.
    async setWhen(year, month, day, hour, minute, ampm) {
      const s = selects();
      if (hasSelects(s)) {
        // The year and month first, so the day exists in them.
        for (const [sel, v] of [[s.year, year], [s.month, month], [s.day, day], [s.hour, hour], [s.minute, minute], [s.ampm, ampm]]) setSelect(sel, v);
        return this.when();
      }
      let cal = calendar();
      if (!cal) return null;
      for (let k = 0; k < 24; k++) {
        const m = monthShown(cal);
        if (!m) return null;
        const diff = (year - m.year) * 12 + (month - m.month);
        if (diff === 0) break;
        const step = ariaButton(cal.d, diff > 0 ? 'Next month' : 'Previous month');
        if (!step || step.disabled || step.getAttribute('aria-disabled') === 'true') return this.when();
        step.click();
        for (let w = 0; w < 40; w++) {
          await sleep(50);
          cal = calendar() ?? cal;
          const n = monthShown(cal);
          if (n && (n.month !== m.month || n.year !== m.year)) break;
        }
      }
      const b = dayButton(cal, year, month, day);
      if (b && !b.disabled) b.click();
      await sleep(100);
      cal = calendar() ?? cal;
      const h24 = (hour % 12) + (ampm === 'pm' ? 12 : 0);
      cal.time.focus();
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(cal.time, `${pad(h24)}:${pad(minute)}`);
      cal.time.dispatchEvent(new Event('input', { bubbles: true }));
      cal.time.dispatchEvent(new Event('change', { bubbles: true }));
      cal.time.blur();
      await sleep(100);
      return this.when();
    },
    // when is what the schedule dialog holds, and the line it means. The new
    // client's dialog shows no line: it is made from the chosen day's label
    // and the time, the way the composer then writes it.
    when() {
      const s = selects();
      if (hasSelects(s)) return { year: s.year.value, month: s.month.value, day: s.day.value, hour: s.hour.value, minute: s.minute.value, ampm: s.ampm.value, line: lineIn(dialog()) };
      const cal = calendar();
      if (!cal) return null;
      const sel = cal.grid.querySelector('[aria-selected=true] button')?.getAttribute('aria-label') ?? '';
      const d = /^\w+, ([A-Z][a-z]+) (\d{1,2}), (\d{4})$/.exec(sel);
      const t = /^(\d{2}):(\d{2})$/.exec(cal.time.value ?? '');
      if (!d || !t) return { year: '', month: '', day: '', hour: '', minute: '', ampm: '', line: '' };
      const [year, month, day] = [+d[3], MONTHS.indexOf(d[1]) + 1, +d[2]];
      const h24 = +t[1];
      const hour = h24 % 12 || 12;
      const ampm = h24 < 12 ? 'am' : 'pm';
      const wd = DAYS[new Date(year, month - 1, day).getDay()];
      const line = `Will send on ${wd}, ${MONTHS[month - 1].slice(0, 3)} ${day}, ${year} at ${hour}:${t[2]} ${ampm.toUpperCase()}`;
      return { year: String(year), month: String(month), day: String(day), hour: String(hour), minute: t[2], ampm, line };
    },
    confirmSchedule: () => press(tid(document, 'scheduledConfirmationPrimaryAction') ?? (calendar() ? buttonLabelled(calendar().d, /^(Schedule|Update|Confirm)$/) : null)),
    submit: () => press(submitButton(composer())),
    // close closes the composer; X then asks whether to discard the post, and
    // discard answers Discard.
    close: () => press(tid(composer(), 'app-bar-close') ?? ariaButton(composer(), 'Close')),
    discard: () => press(tid(document, 'confirmationSheetCancel') ?? sheetButton(/^Discard$/)),

    // ---- Drafts → Scheduled (/compose/post/unsent/scheduled) ----
    openDrafts: () => press(tid(composer(), 'unsentButton') ?? buttonLabelled(composer(), /^Drafts$/)),
    // openScheduledTab presses the Drafts dialog's Scheduled tab, known by
    // where it leads.
    openScheduledTab: () =>
      press(all(dialog(), '[role=tab]').find((t) => /\/unsent\/scheduled$/.test(t.getAttribute('href') ?? t.closest('a')?.getAttribute('href') ?? ''))),
    // listLoaded says the Scheduled tab shows its posts, or that it has none
    // ("Hold that thought").
    listLoaded: () => /\/compose\/post\/unsent\/scheduled$/.test(location.pathname) && (unsent().length > 0 || all(dialog(), 'h2, div, span').some((e) => vis(e) && /^Hold that thought$/.test(e.innerText?.trim() ?? ''))),
    // scheduled lists the Scheduled tab's threads: the "Will send on" line,
    // the first post's text, and "1 more post" when there are more.
    scheduled: () =>
      unsent().map((row) => {
        const el = rowBody(row);
        const lines = el.innerText.split('\n').map((l) => l.trim()).filter(Boolean);
        const at = all(el, 'span').find((s) => /^Will send on /.test(s.innerText.trim()));
        const textDiv = at?.closest('div')?.nextElementSibling;
        return {
          line: lines.find((l) => /^Will send on /.test(l)) ?? '',
          text: el.querySelector('[data-testid=tweetText]')?.innerText ?? textDiv?.innerText ?? lines[1] ?? '',
          more: lines.find((l) => /^\d+ more posts?$/.test(l)) ?? '',
        };
      }),
    // openScheduled opens scheduled thread i in the composer, its posts and
    // time loaded. In Edit mode the same click ticks its checkbox instead.
    openScheduled: (i) => press(unsent()[i]),
    // Edit mode: "Edit" turns the list into one to choose from, with "Select
    // all" and "Delete" under it. These buttons have no test id.
    openEdit: () => press(buttonLabelled(dialog(), /^Edit$/)),
    editing: () => !!buttonLabelled(dialog(), /^Delete$/) && !!buttonLabelled(dialog(), /^(Select all|Deselect all)$/),
    // selected says which threads are ticked: each one sits in a label with
    // a checkbox.
    selected: () =>
      unsent().map((u) => {
        const l = u.tagName === 'LABEL' ? u : u.closest('label');
        const box = l?.querySelector('[role=checkbox]');
        return box ? box.getAttribute('aria-checked') === 'true' : !!l?.querySelector('input[type=checkbox]')?.checked;
      }),
    deleteSelected: () => press(buttonLabelled(dialog(), /^Delete$/)),
    // confirm answers the question X asks before a delete ("Discard unsent
    // posts", "Delete post?") with its Delete (Discard) button.
    confirm: () => press(tid(document, 'confirmationSheetConfirm') ?? sheetButton(/^(Delete|Discard)$/)),
    sheetText: () => sheet()?.innerText ?? '',

    // ---- a profile ----
    openProfile: () => press(tid(document, 'AppTabBar_Profile_Link') ?? find(document, 'nav a[aria-label="Profile"]')),
    // posts lists the posts the page shows by handle, without reposts:
    // text, time and link.
    posts(handle) {
      const out = [];
      for (const c of cells()) {
        if (!c.href.toLowerCase().startsWith(`/${handle.toLowerCase()}/status/`)) continue;
        if (/reposted/i.test(c.context)) continue;
        out.push({ text: textOf(c.post), at: atOf(c.post, c.href), link: c.href });
      }
      return out;
    },
    // postMenu opens the "More" menu (caret) of the post whose link is link,
    // such as /handle/status/123.
    postMenu(link) {
      const c = cells().find((x) => x.href === link);
      return !!c && press(tid(c.post, 'caret') ?? own(c.post, 'button[aria-label="More"][aria-haspopup=menu]').find(live));
    },
    menu: () => menuItems().map((m) => m.innerText.trim()),
    menuItem: (label) => press(menuItems().find((m) => m.innerText.trim() === label)),
    hasPost: (link) => cells().some((c) => c.href === link),
    top: () => window.scrollTo(0, 0),
    // more scrolls the timeline down a screen, for the posts below.
    more() {
      window.scrollBy(0, window.innerHeight);
      return tops().length;
    },
    // profileLoaded says the profile's header is there: its tabs, or its
    // empty state.
    profileLoaded: () => !!tid(document, 'UserName') || !!tid(document, 'emptyState') || (!!find(document, 'main h1') && !!find(document, 'main [role=tablist] [role=tab]')) || !!gone(),

    // ---- reposts (2026-11-08) ----
    // repostsTab says what a profile's Reposts tab (/<handle>/reposts, next
    // to Posts, Replies and Media) shows: 'posts' once it lists any, 'empty'
    // for "You haven't reposted yet", 'none' when the profile has no such
    // tab, 'gone' with X's words for a profile that is not there, and ''
    // while it loads.
    repostsTab(handle) {
      const h = handle.toLowerCase();
      const tabs = all(document, '[role=tab]');
      const href = (t) => (t.getAttribute('href') ?? t.closest('a')?.getAttribute('href') ?? '').toLowerCase();
      const tab = tabs.find((t) => href(t) === `/${h}/reposts`);
      if (!tabs.length) {
        const g = gone();
        return g ? { state: 'gone', text: g } : { state: '' };
      }
      if (!tab) return { state: tabs.some((t) => href(t) === `/${h}` || href(t).startsWith(`/${h}/`)) ? 'none' : '' };
      return { state: tab.getAttribute('aria-selected') !== 'true' ? '' : document.querySelector('article') ? 'posts' : empty() ? 'empty' : '' };
    },
    // timelineLoaded says a timeline shows its posts, or that it has none.
    timelineLoaded: () => !!document.querySelector('article') || !!empty(),
    // postState says what a post's page (x.com/<user>/status/<id>) shows of
    // post id: found, its link, and its Repost button, green (old: data-testid
    // unretweet; new: aria-pressed) when the account has reposted it; else
    // gone, with X's words for a post that is not there.
    postState(id) {
      const a = focal(id);
      if (!a) return { found: false, gone: gone() };
      const link = linkOf(a);
      const b = repostButton(a);
      return { found: true, link, reposted: !!b && reposted(a), repost: !!b && !reposted(a) };
    },
    // openUnrepost presses post id's green Repost button, which opens a menu
    // of Undo repost and Quote. Only that post's: the page has others.
    openUnrepost(id) {
      const a = focal(id);
      return !!a && reposted(a) && press(repostButton(a));
    },
    undoOffered: () => !!(tid(document, 'unretweetConfirm') ?? menuItems().find((m) => m.innerText.trim() === 'Undo repost')),
    confirmUnrepost: () => press(tid(document, 'unretweetConfirm') ?? menuItems().find((m) => m.innerText.trim() === 'Undo repost')),
  };
})();
