// What san_remote knows of ChatGPT's page, as found on 2026-10-25 with the
// interface in English (lang en-US, the account Get Resolved, Free): the
// composer, the Temporary chat button, and the turns of a chat. Like x.js, it
// runs in the extension's isolated world, where the page cannot see it.
//
// ChatGPT's class names are generated, so controls are found by their
// aria-labels and the data- attributes of the turns:
//   - the composer is a ProseMirror editor ("Ask ChatGPT"); execCommand's
//     insertText reaches it, and each line becomes a paragraph
//   - each turn is a [data-turn-key], holding the prompt and then the answer,
//     with data-talvt-turn-state in_progress, then complete
//   - while ChatGPT writes, the composer's button is "Stop"; then "Send"
//   - images go in through the composer form's hidden file inputs (one
//     takes several images); each shows as a thumbnail with "Remove
//     <name>", and while it uploads a progressbar "Uploading <name>"
//     (2026-11-03). Send stays enabled meanwhile.
globalThis.__sanChatGPT = (() => {
  const vis = (e) => {
    if (!e) return false;
    const r = e.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  const label = (l) => [...document.querySelectorAll(`button[aria-label="${l}"]`)].find(vis);
  const editor = () => [...document.querySelectorAll('.ProseMirror[contenteditable=true], #prompt-textarea[contenteditable=true]')].find(vis);
  const turns = () => [...document.querySelectorAll('[data-turn-key]')];
  const lastTurn = () => turns().at(-1);
  // The answer of a turn: what follows ChatGPT's own heading ("ChatGPT
  // said:", marked data-conversation-role=assistant).
  // Only what comes after the heading counts: a long prompt shows folded,
  // in a data-markdown-copy of its own that reads "Show more", which was
  // read as the answer before the answer had any text (2026-11-03).
  const answerOf = (t) => {
    const h = t?.querySelector('[data-conversation-role=assistant]');
    if (!h) return null;
    const md = [...t.querySelectorAll('[data-markdown-copy]')].filter(
      (m) => !m.parentElement.closest('[data-markdown-copy]') && h.compareDocumentPosition(m) & Node.DOCUMENT_POSITION_FOLLOWING,
    );
    return md.length ? md : [h.parentElement];
  };
  // form is the composer's form, which holds its file inputs and the
  // thumbnails of the files attached.
  const form = () => editor()?.closest('form') ?? null;
  // Images an ask attaches come in base64 pieces (san_remote/attach); each
  // becomes a Blob at once.
  const staged = new Map();
  const bytes = (b64) => {
    if (Uint8Array.fromBase64) return Uint8Array.fromBase64(b64);
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let k = 0; k < bin.length; k++) out[k] = bin.charCodeAt(k);
    return out;
  };
  // filesOf takes the staged files ([{id, name, type}]) as a DataTransfer,
  // or null when one is not staged.
  const filesOf = (files) => {
    const dt = new DataTransfer();
    for (const f of files) {
      const parts = staged.get(f.id);
      if (!parts) return null;
      staged.delete(f.id);
      dt.items.add(new File(parts, f.name, { type: f.type, lastModified: Date.now() }));
    }
    return dt;
  };

  // press clicks e as a mouse does: the focus leaves the editor first.
  const press = (e) => {
    if (!e) return false;
    document.activeElement?.blur?.();
    e.focus?.();
    e.click();
    return true;
  };

  return {
    // state is what the page shows, for the waits.
    state() {
      const t = lastTurn();
      const send = label('Send') ?? document.querySelector('[data-testid=send-button]');
      return {
        url: location.href,
        lang: document.documentElement.lang,
        composer: !!editor(),
        signedOut: [...document.querySelectorAll('button, a')].filter(vis).some((b) => /^(Log in|Sign up for free)$/.test(b.innerText.trim())),
        challenge: /Just a moment/.test(document.title) || !!document.querySelector('iframe[src*="challenges.cloudflare.com"], #challenge-form'),
        temporary: new URL(location.href).searchParams.get('temporary-chat') === 'true',
        temporaryButton: !!label('Temporary chat'),
        turns: turns().length,
        // lastTurn is the last turn's key. A long chat shows only its last
        // turns (6, 2026-10-28), so their count stops growing; a new turn
        // is told by its key.
        lastTurn: t?.dataset.turnKey ?? '',
        turnState: t?.querySelector('[data-talvt-turn-state]')?.dataset.talvtTurnState ?? '',
        answered: !!answerOf(t),
        // chars is how long the answer is so far: a new turn reads complete
        // for a moment before the answer starts (2026-10-25).
        chars: (answerOf(t) ?? []).reduce((n, m) => n + m.innerText.trim().length, 0),
        busy: !!(label('Stop') ?? label('Stop streaming') ?? document.querySelector('[data-testid=stop-button]')),
        send: !!send && !send.disabled,
      };
    },
    // account is the name and plan the profile button shows ("Get
    // Resolved", "Free").
    account() {
      const b = [...document.querySelectorAll('button[aria-label="Open profile menu"]')].find((x) => vis(x) && x.getAttribute('aria-busy') !== 'true');
      if (!b) return null;
      const lines = b.innerText.split('\n').map((l) => l.trim()).filter(Boolean);
      return { name: lines[0] ?? '', plan: lines[1] ?? '' };
    },
    temporary: () => press(label('Temporary chat')),
    // write replaces what the composer holds with text, as one insertion.
    write(text) {
      const ed = editor();
      if (!ed) return false;
      ed.focus();
      const r = document.createRange();
      r.selectNodeContents(ed);
      const s = getSelection();
      s.removeAllRanges();
      s.addRange(r);
      return document.execCommand('insertText', false, text);
    },
    // prompt is what the composer holds.
    prompt: () => editor()?.innerText ?? null,
    send: () => press(label('Send') ?? document.querySelector('[data-testid=send-button]')),
    // answer is the last turn's answer as the page shows it, as plain text:
    // what is read when the Copy button gives nothing.
    answer() {
      const md = answerOf(lastTurn());
      return md ? md.map((m) => m.innerText).join('\n\n').trim() : null;
    },
    // turnText is the last turn's whole text, for an error ChatGPT shows in
    // place of an answer.
    turnText: () => lastTurn()?.innerText ?? '',
    stage(id, piece) {
      const parts = staged.get(id) ?? [];
      parts.push(new Blob([bytes(piece)]));
      staged.set(id, parts);
      return parts.length;
    },
    // attach gives the composer the staged files, as if they were chosen in
    // its file dialog: "" or what went wrong.
    attach(files) {
      const f = form();
      if (!f) return 'no composer';
      const input = f.querySelector('input[type=file][multiple][accept="image/*"]') ?? f.querySelector('input[type=file][multiple]');
      if (!input) return 'no file input in the composer';
      const dt = filesOf(files);
      if (!dt) return 'a file is not staged';
      input.files = dt.files;
      input.dispatchEvent(new Event('change', { bubbles: true }));
      return '';
    },
    // attachments: the files the composer shows, by name, and whether one
    // still uploads.
    attachments() {
      const f = form();
      const names = [...(f?.querySelectorAll('button[aria-label^="Remove "]') ?? [])].filter(vis).map((b) => b.getAttribute('aria-label').slice(7));
      const uploading = [...(f?.querySelectorAll('[role=progressbar]') ?? [])].some(vis);
      return { names, count: names.length, uploading, problem: '' };
    },
  };
})();
