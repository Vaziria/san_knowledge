# san_remote

Runs JavaScript in your own browser through the San Remote extension, from a
CLI and from Claude over MCP. Through it, it schedules Threads posts;
uploads, lists, deletes and downloads Vidara videos; posts to Facebook
(your profile, a Page or a group), schedules, and lists or deletes profile
posts; and posts, schedules, moves and deletes threads on X. It writes
markdown articles into Medium and LinkedIn drafts and schedules them,
schedules TikTok videos through TikTok Studio, uploads YouTube videos and
Shorts through YouTube Studio, schedules Instagram photos, carousels and
Reels in Meta Business Suite or shares them at once on instagram.com, makes and deletes Telegram bots (through
@BotFather) and groups and adds and removes group members in Telegram Web,
reads the places Google Maps lists around a point (name, address, phone,
website, social media links, plus code), reads a keyword's related queries
(Top and Rising) on Google Trends' new Explore,
and asks ChatGPT and Gemini
in a Temporary chat, Grok on grok.com in a Private chat, and Claude on claude.ai in an incognito chat. `san_remote api` offers these site services to other
programs over Connect (gRPC), first the tower's workflows.

The service (hub, site services, server, protos, extension and a typed Go
client SDK) is the reusable module
[golang/packages/san_remote](../../packages/san_remote/README.md); this app is
the CLI and MCP server on top of it.

- [docs/readme.md](docs/readme.md): install, quickstart, CLI, MCP, API,
  Threads, Vidara, Facebook, X, Medium, LinkedIn, TikTok, YouTube, Instagram, Telegram, Shopee, Google Maps, Google Trends, ChatGPT, Gemini,
  Grok, Claude, the debug panel, configuration, troubleshooting, development.
- [docs/external_repo/san_remote.md](../../../docs/external_repo/san_remote.md)
  in the parent repository: the design and the reasons behind it.
