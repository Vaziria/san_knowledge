// Runs in the page's own world, as the body of an async function, on a
// profile's Reposts tab (or its Posts tab). It returns each post the
// timeline shows, as X's own app holds it (the React props of its article,
// as post.js reads them) and as the page draws it, for Go (reposted,
// reposts.go) to pick the profile's reposts from. Found on 2026-11-08: a
// repost's article holds the repost, by the reposter, whose
// retweeted_status is the post reposted; its social context reads
// "You reposted" (or "<name> reposted" to others) and links to the
// reposter's profile. X's new client (2026-12-03) has no test ids: a
// repost is an article holding the "You reposted" link and the reposted
// post's own article, and the posts are in its Relay store. It only reads.
const props = (el, ok) => {
  const k = el && Object.keys(el).find((k) => k.startsWith('__reactFiber$'));
  for (let f = k ? el[k] : null, i = 0; f && i < 80; f = f.return, i++) {
    if (f.memoizedProps && ok(f.memoizedProps)) return f.memoizedProps;
  }
  return null;
};
// X's new web client (2026-12-03) no longer gives its articles the post as a
// prop: it keeps posts in a Relay store, as records linked by id. relaySource
// finds that store from any element of the page's React tree, and
// fromRelay(src, record) writes a post record out in the old shape (id_str,
// full_text, display_text_range, entities, extended_entities, user,
// created_at, note_tweet, retweeted_status), so the code below reads both.
const relaySource = (from) => {
  const el = from ?? document.querySelector('article') ?? document.querySelector('main');
  const k = el && Object.keys(el).find((k) => k.startsWith('__reactFiber$'));
  for (let f = k ? el[k] : null, i = 0; f && i < 1000; f = f.return, i++) {
    const p = f.memoizedProps;
    for (const v of [p?.value, p?.environment, p?.value?.environment]) {
      if (v && typeof v.getStore === 'function') return v.getStore().getSource();
    }
  }
  return null;
};
const fromRelay = (src, rec, depth = 0) => {
  const get = (v) => (v && typeof v === 'object' && v.__ref ? src.get(v.__ref) : v);
  const list = (v) => (v?.__refs ? v.__refs.map((id) => src.get(id)) : Array.isArray(v) ? v.map(get) : []);
  rec = get(rec);
  if (rec?.__typename === 'TweetWithVisibilityResults') rec = get(rec.tweet);
  if (!rec || depth > 2) return null;
  const det = get(rec.details) ?? {};
  const leg = get(rec.legacy) ?? {};
  if (det.full_text == null && !rec.rest_id) return null;
  const user = get(get(get(rec.core)?.user_results)?.result);
  const uc = get(user?.core) ?? {};
  const text = det.full_text ?? '';
  const cut = (ind) => (Array.isArray(ind) ? Array.from(text).slice(ind[0], ind[1]).join('') : '');
  const media = list(rec.media_entities2);
  const note = get(get(get(rec.note_tweet)?.note_tweet_results)?.result) ?? get(rec.note_tweet);
  const noteSet = get(note?.entity_set);
  const urls = (v) => list(v).map((u) => ({ url: u.url, expanded_url: u.expanded_url }));
  const rt = get(get(leg.retweeted_status_results)?.result);
  return {
    id_str: rec.rest_id ?? '',
    full_text: text,
    display_text_range: Array.isArray(det.display_text_range) ? det.display_text_range : undefined,
    created_at: det.created_at_ms ? new Date(det.created_at_ms).toISOString() : '',
    user: { name: uc.name ?? '', screen_name: uc.screen_name ?? '' },
    entities: {
      urls: urls(rec.url_entities),
      hashtags: list(det.hashtag_entities).map((h) => ({ text: h.text ?? h.tag ?? '' })),
      media: media.map((m) => ({ url: cut(m.indices) })).filter((m) => m.url),
    },
    extended_entities: {
      media: media.map((m) => ({
        type: m.type,
        media_url_https: m.media_url_https,
        ext_alt_text: m.ext_alt_text ?? '',
        video_info: { variants: list(get(m.video_info)?.variants).map((v) => ({ content_type: v.content_type, bitrate: v.bitrate, url: v.url })) },
      })),
    },
    note_tweet: note?.text ? { text: note.text, entity_set: { urls: urls(noteSet?.urls), hashtags: list(noteSet?.hashtags).map((h) => ({ text: h.text ?? '' })) } } : null,
    retweeted_status: rt ? fromRelay(src, rt, depth + 1) : null,
  };
};
const unescape = (s) => s.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
// text is a post's text as its author wrote it: a long post's whole text
// (note_tweet), else full_text past a reply's leading @names, its t.co
// links written out, the links to its own media dropped.
const text = (t) => {
  const note = t.note_tweet?.text ? t.note_tweet : null;
  const ents = note?.entity_set ?? t.entities ?? {};
  let s = note ? note.text : Array.from(t.full_text ?? '').slice(t.display_text_range?.[0] ?? 0).join('');
  for (const u of ents.urls ?? []) s = s.split(u.url).join(u.expanded_url ?? u.url);
  for (const m of t.entities?.media ?? []) s = s.split(m.url).join('');
  return unescape(s);
};
const lines = (el) => (el?.innerText ?? '').split('\n').map((l) => l.trim()).filter(Boolean);
// The timeline's cells: articles in no other (the old client's
// article[data-testid="tweet"] is one). A new client's repost holds the
// reposted post's article; a quoted post is an article deeper inside.
const tops = [...document.querySelectorAll('article')].filter((a) => !a.parentElement?.closest('article'));
let src;
return tops.map((a) => {
  const inner = [...a.children].find((c) => c.tagName === 'ARTICLE');
  const post = inner ?? a;
  const own = (sel) => [...post.querySelectorAll(sel)].filter((e) => e.closest('article') === post);
  const context = a.querySelector('[data-testid="socialContext"]') ?? (inner ? [...a.querySelectorAll('a')].find((x) => !inner.contains(x)) : null);
  const p = props(a, (p) => p.tweet?.id_str);
  let tw = p?.tweet ?? null;
  let ad = !!p?.promotedContent;
  if (!tw) {
    const q = props(a, (p) => p.tweet?.__id);
    src ??= relaySource(a);
    tw = q && src ? fromRelay(src, src.get(q.tweet.__id)) : null;
    ad = ad || props(a, (p) => 'promotion' in p && 'tweet' in p)?.promotion != null;
  }
  const rt = tw?.retweeted_status?.id_str ? tw.retweeted_status : null;
  const post2 = rt ?? tw;
  const time = own('time')[0];
  const link = time?.closest('a')?.getAttribute('href') ?? own('a[href*="/status/"]').map((x) => x.getAttribute('href')).find((h) => /^\/[A-Za-z0-9_]+\/status\/\d+$/.test(h)) ?? '';
  const userEl = post.querySelector('[data-testid="User-Name"]');
  const userLinks = [...new Set(own('a[href^="/"]').filter((x) => /^\/[A-Za-z0-9_]+$/.test(x.getAttribute('href'))).map((x) => x.innerText.trim()).filter(Boolean))];
  return {
    context: context?.innerText.trim() ?? '',
    by: context?.closest('a')?.getAttribute('href') ?? '',
    promoted: ad,
    app: !!post2,
    reposter: rt ? (tw.user?.screen_name ?? '') : '',
    repostedAt: rt ? (tw.created_at ?? '') : '',
    id: post2?.id_str ?? '',
    handle: post2?.user?.screen_name ?? '',
    name: post2?.user?.name ?? '',
    text: post2 ? text(post2) : '',
    created: post2?.created_at ?? '',
    media: (post2?.extended_entities?.media ?? []).map((m) => m.type),
    // As the page draws it, for when X's app data is not there.
    href: link,
    at: time?.getAttribute('datetime') ?? '',
    user: userEl ? lines(userEl) : userLinks,
    shown: (post.querySelector('[data-testid="tweetText"]') ?? own('div[dir=auto][lang]')[0])?.innerText ?? '',
    drawnMedia: !!post.querySelector('[data-testid="tweetPhoto"], [data-testid="videoPlayer"], [data-testid="videoComponent"]') || own('video, [data-press-control], a[href*="/photo/"]').length > 0,
  };
});
