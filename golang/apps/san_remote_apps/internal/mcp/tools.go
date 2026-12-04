// Package mcp is San Remote Apps' MCP tools: the sites' tools (threads_*,
// vidara_*, facebook_*, x_*, medium_*, ..., trends_*), which the bridge's
// MCP server (github.com/wargasipil/san_remote/cli/mcp) serves after its
// own remote_* tools. They run each site's steps in this process, reaching
// the browser through a running `serve`, like the CLI.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bridge "github.com/wargasipil/san_remote/cli/mcp"

	threadsv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/threads/v1"
	"github.com/wargasipil/san_remote_apps/sites/chatgpt"
	"github.com/wargasipil/san_remote_apps/sites/claude"
	"github.com/wargasipil/san_remote_apps/sites/facebook"
	"github.com/wargasipil/san_remote_apps/sites/gemini"
	"github.com/wargasipil/san_remote_apps/sites/gmaps"
	"github.com/wargasipil/san_remote_apps/sites/grok"
	"github.com/wargasipil/san_remote_apps/sites/instagram"
	"github.com/wargasipil/san_remote_apps/sites/linkedin"
	"github.com/wargasipil/san_remote_apps/sites/medium"
	"github.com/wargasipil/san_remote_apps/sites/shopee"
	"github.com/wargasipil/san_remote_apps/sites/telegram"
	"github.com/wargasipil/san_remote_apps/sites/threads"
	"github.com/wargasipil/san_remote_apps/sites/tiktok"
	"github.com/wargasipil/san_remote_apps/sites/trends"
	"github.com/wargasipil/san_remote_apps/sites/vidara"
	"github.com/wargasipil/san_remote_apps/sites/x"
	"github.com/wargasipil/san_remote_apps/sites/youtube"
)

// Sites are the site services the tools run, each in this process through
// serve's RemoteService (the page.Remote each was made with).
type Sites struct {
	// Threads runs the threads_* tools.
	Threads *threads.Service
	// Vidara runs the vidara_* tools.
	Vidara *vidara.Service
	// Facebook runs the facebook_* tools.
	Facebook *facebook.Service
	// X runs the x_* tools.
	X *x.Service
	// Medium, LinkedIn, TikTok and ChatGPT run the medium_*, linkedin_*,
	// tiktok_*, chatgpt_*, gemini_*, grok_* and claude_* tools.
	Medium    *medium.Service
	LinkedIn  *linkedin.Service
	TikTok    *tiktok.Service
	YouTube   *youtube.Service
	Telegram  *telegram.Service
	Instagram *instagram.Service
	Shopee    *shopee.Service
	// GoogleMaps runs gmaps_search.
	GoogleMaps *gmaps.Service
	// Trends runs trends_related and trends_pickers.
	Trends  *trends.Service
	ChatGPT *chatgpt.Service
	Gemini  *gemini.Service
	Grok    *grok.Service
	Claude  *claude.Service
}

// Tools are the sites' tools, for the bridge's MCP server (its Tools).
func (s *Sites) Tools() bridge.Tools {
	return bridge.Tools{
		Instructions: coreInstructions + sitesInstructions + shopeeInstructions + gmapsInstructions + trendsInstructions,
		Defs:         slices.Concat(toolDefs(), siteToolDefs(), shopeeToolDefs(), gmapsToolDefs(), trendsToolDefs()),
		Call:         s.Call,
	}
}

// coreInstructions are the instructions for the first sites' tools; the
// bridge's own (it is the user's real browser, ask before posting) come
// first in the server's.
const coreInstructions = `threads_* post to the user's Threads account through that browser, as a person does in Threads' composer: threads_post schedules a thread (a markdown file, or one post's text), threads_scheduled lists what is scheduled, threads_reschedule and threads_unschedule change one, threads_status and threads_posts read. Schedule or post only what the user asked for; never use now unless the user asked to publish at once. A threads call that clicks through Threads brings Chrome to the front with a tab of its own for a minute or two.
vidara_* work on the user's Vidara account (vidara.to, a video host) through that browser, as a person does on its pages: vidara_upload uploads a video on the Upload page (only what the user asked to upload), vidara_videos lists the account's videos, vidara_delete deletes one (Vidara says it cannot be undone: ask the user first), vidara_status reads. vidara_download saves a video from its link to a file on this computer, through Vidara's player. A video page's "Download file" button is an ad; never press it.
facebook_* post to the user's Facebook (interface in Indonesian) through that browser, as a person does in its composers: facebook_post posts to the profile (with an audience), to a Page the user manages (from Meta Business Suite) or to a group, now or scheduled up to 29 days ahead (a group only now). Post only what the user asked for, where they asked. facebook_posts lists the profile's posts (published, scheduled, draft); facebook_delete deletes one (it cannot be undone: ask the user first); facebook_status reads the user's name, Pages and groups.
x_* post to the user's X account (interface in English) through that browser, as a person does in X's composer: x_post posts a thread (a markdown file, or one post's text), now or scheduled up to 18 months ahead; x_scheduled lists the scheduled threads, x_reschedule and x_unschedule change one; x_status reads who is signed in; x_posts lists the account's published posts and x_delete deletes one; x_reposts lists its reposts and x_unrepost undoes one; x_download reads any post from its link and saves its images and videos (and an X Article's). Schedule or post only what the user asked for; never use now unless the user asked to publish at once. Deletes cannot be undone: ask the user first.`

// ---- tools ---------------------------------------------------------------------------

// The bridge's schema helpers, by the names the tools below use.
var (
	schema = bridge.Schema
	str    = bridge.Str
	intg   = bridge.Intg
	flag   = bridge.Flag
	strs   = bridge.Strs
	enum   = bridge.Enum
	tool   = bridge.Tool
)

var (
	browserProp = bridge.BrowserProp
	timeProp    = func(what string) map[string]any {
		return str(what + `: local time "2006-01-02 15:04", or RFC 3339`)
	}
	matchProp = str("Part of the scheduled thread's text; with at, it must name exactly one")
)

// toolDefs are the first sites' tools: threads_*, vidara_*, facebook_*, x_*.
func toolDefs() []any {
	return []any{
		tool("threads_status", "Threads: signed in?",
			"Whether the browser is signed in to Threads, and as whom. Reads the home page in a background tab.",
			schema(map[string]any{"browser": browserProp}), true, false),
		tool("threads_post", "Threads: schedule a thread",
			"Schedule a thread on the user's Threads account, through the composer: from a markdown file (frontmatter at: and topic:, posts separated by lines holding only ---, media as ![](file)), or one post's text with media. With now it is published at once, publicly. Brings Chrome to the front with a tab of its own for a minute or two; returns the time Threads shows.",
			schema(map[string]any{
				"file":    str("Path of the thread's markdown file"),
				"text":    str("One post's text, instead of a file (at most 500 characters)"),
				"media":   strs("Image or video files for that post (jpg, png, webp, avif, mp4, mov, webm)"),
				"topic":   str("The first post's topic, picked from Threads' suggestions"),
				"at":      timeProp("When Threads publishes it, 15 minutes to 90 days ahead; overrides the file's at"),
				"now":     flag("Publish at once, publicly, instead of scheduling. Only when the user asked for that"),
				"browser": browserProp,
			}), false, false),
		tool("threads_scheduled", "Threads: scheduled threads",
			"The threads waiting to be published, soonest first, with their times, from the composer's Drafts. Brings Chrome to the front briefly.",
			schema(map[string]any{"browser": browserProp}), true, false),
		tool("threads_reschedule", "Threads: move a scheduled thread",
			"Move one scheduled thread to a new time, named by part of its text and/or its current time.",
			schema(map[string]any{
				"match":   matchProp,
				"at":      timeProp("Its current time"),
				"to":      timeProp("Its new time"),
				"browser": browserProp,
			}, "to"), false, false),
		tool("threads_unschedule", "Threads: delete a scheduled thread",
			"Delete one scheduled thread, named by part of its text and/or its time. Threads asks nothing first, and it cannot be undone.",
			schema(map[string]any{
				"match":   matchProp,
				"at":      timeProp("Its time"),
				"browser": browserProp,
			}), false, true),
		tool("threads_posts", "Threads: my posts",
			"The account's own published posts, newest first: link, time and text. Reads the profile in a background tab.",
			schema(map[string]any{"limit": intg("How many (default 10)"), "browser": browserProp}), true, false),

		tool("vidara_status", "Vidara: signed in?",
			"Whether the browser is signed in to Vidara, as whom, and the storage used. Reads in a background tab.",
			schema(map[string]any{"browser": browserProp}), true, false),
		tool("vidara_upload", "Vidara: upload a video",
			"Upload a video file (10 MB to 10 GB: mp4, mkv, avi, mov, webm, ts, mpg, mpeg, vob, flv, wmv, 3gp) to the user's Vidara account on its Upload page, and return its link. Vidara names the video after the file; title gives the page the file under another name. folder puts it in one of the account's folders, picked in the page's Folder list (a top-level folder that is not there is made). Opens a tab of its own and goes on behind other windows (it does not wait for Chrome to be in front); it takes as long as the user's upload speed needs.",
			schema(map[string]any{
				"file":    str("Path of the video file"),
				"title":   str("The video's title (default: the file's name without its extension)"),
				"folder":  str("The account's folder to put it in: a name, or a path such as Promo/2026 for a folder in a folder (default: the root)"),
				"browser": browserProp,
			}, "file"), false, false),
		tool("vidara_videos", "Vidara: my videos",
			"The account's videos from My videos (its first page): code, title, size, views, upload date, status, link. Reads in a background tab.",
			schema(map[string]any{
				"search":  str("Only titles or codes holding this"),
				"limit":   intg("At most this many"),
				"browser": browserProp,
			}), true, false),
		tool("vidara_delete", "Vidara: delete a video",
			"Delete one of the account's videos, named by its code, its link or its whole title, which must name exactly one. Vidara says it cannot be undone; ask the user first.",
			schema(map[string]any{
				"match":   str("The video's code, link, or whole title"),
				"browser": browserProp,
			}, "match"), false, true),
		tool("vidara_download", "Vidara: download a video",
			"Save a video from its Vidara link (https://vidara.to/v/CODE, /e/CODE, or the code) to a file on this computer, through Vidara's player: Vidara's own stream of it, put in an .mp4 with ffmpeg. Reads in a background tab.",
			schema(map[string]any{
				"link":    str("The video's link or code"),
				"out":     str("The file to write, or a folder (default: the title, in the MCP server's folder)"),
				"browser": browserProp,
			}, "link"), false, false),

		tool("facebook_status", "Facebook: signed in?",
			"Whether the browser is signed in to Facebook, as whom (name and profile link), and the Pages and groups the user can post to. Reads in a background tab.",
			schema(map[string]any{"browser": browserProp}), true, false),
		tool("facebook_post", "Facebook: post",
			"Post to the user's Facebook profile, a Page they manage, or a group, through Facebook's composers: from a markdown file (frontmatter to:, audience:, at:; media as ![](file)) or text with media. Scheduled up to 29 days ahead on a 5-minute mark; a group post only now. Brings Chrome to the front with a tab of its own for a minute or two.",
			schema(map[string]any{
				"file":     str("Path of the post's markdown file"),
				"text":     str("The post's text, instead of a file"),
				"media":    strs("Image or video files (jpg, png, gif, webp, heic, mp4, mov, mkv, webm)"),
				"to":       str(`Where: "profile" (default), "page: <name>" or "group: <name or link>"`),
				"audience": enum("Profile only: who sees it (default: Facebook's default)", "public", "friends", "only_me"),
				"at":       timeProp("When Facebook publishes it"),
				"now":      flag("Post it at once instead of scheduling it. Only when the user asked for that"),
				"browser":  browserProp,
			}), false, false),
		tool("facebook_posts", "Facebook: my posts",
			"The profile's posts in one tab of its Content Library: published (the last 28 days), scheduled or draft. Reads in a background tab.",
			schema(map[string]any{"tab": enum("Which tab (default scheduled)", "published", "scheduled", "draft"), "browser": browserProp}), true, false),
		tool("facebook_delete", "Facebook: delete a post",
			"Delete one profile post, named by part of its text in one tab of the Content Library. Facebook asks first and the tool answers Hapus; it cannot be undone, so ask the user first.",
			schema(map[string]any{
				"match":   str("Part of the post's text; it must name exactly one post"),
				"tab":     enum("Which tab (default scheduled)", "published", "scheduled", "draft"),
				"browser": browserProp,
			}, "match"), false, true),

		tool("x_status", "X: signed in?",
			"Whether the browser is signed in to X, and as whom (name and @handle). Reads in a background tab.",
			schema(map[string]any{"browser": browserProp}), true, false),
		tool("x_post", "X: post a thread",
			"Post a thread to the user's X account through X's composer: from a markdown file (frontmatter at:; posts split by a line holding only ---; media as ![](file)) or one post's text with media. A post counts up to 280 in X's count (a link counts 23), with up to 4 images or one video or GIF. Scheduled 10 minutes to 18 months ahead. Brings Chrome to the front with a tab of its own for a minute or two.",
			schema(map[string]any{
				"file":    str("Path of the thread's markdown file"),
				"text":    str("One post's text, instead of a file"),
				"media":   strs("Image or video files for that post (jpg, png, webp, gif, mp4, mov)"),
				"at":      timeProp("When X publishes it"),
				"now":     flag("Post it at once instead of scheduling it. Only when the user asked for that"),
				"browser": browserProp,
			}), false, false),
		tool("x_posts", "X: my posts",
			"The account's latest published posts, newest first: time, link and text. Reads its profile in a background tab.",
			schema(map[string]any{"limit": intg("How many (default 10)"), "browser": browserProp}), true, false),
		tool("x_scheduled", "X: scheduled threads",
			"The scheduled threads, from Drafts' Scheduled tab: time, first post's text, and whether more posts follow. Brings Chrome to the front briefly.",
			schema(map[string]any{"browser": browserProp}), true, false),
		tool("x_reschedule", "X: move a scheduled thread",
			"Move one scheduled thread to a new time (10 minutes to 18 months ahead). match and at name it; together they must name exactly one.",
			schema(map[string]any{
				"match":   str("Part of the thread's first post"),
				"at":      timeProp("Its current time"),
				"to":      timeProp("The new time"),
				"browser": browserProp,
			}, "to"), false, false),
		tool("x_unschedule", "X: delete a scheduled thread",
			"Delete one scheduled thread; X asks first and the tool answers Delete. It cannot be undone: ask the user first. match and at name it; together they must name exactly one.",
			schema(map[string]any{
				"match":   str("Part of the thread's first post"),
				"at":      timeProp("Its time"),
				"browser": browserProp,
			}), false, true),
		tool("x_delete", "X: delete a published post",
			"Delete one of the account's published posts, named by its link, its id, or part of its text (exactly one of the latest 50). X asks first and the tool answers Delete. It cannot be undone: ask the user first.",
			schema(map[string]any{
				"match":   str("The post's link, its id, or part of its text"),
				"browser": browserProp,
			}, "match"), false, true),
		tool("x_reposts", "X: my reposts",
			"The account's reposts, the latest repost first, from its profile's Reposts tab: each reposted post's link, author, text, media, when it was posted, and when it was reposted (from X's app data; X's page does not show it). Reads in a background tab.",
			schema(map[string]any{
				"limit":   intg("How many (default 20)"),
				"handle":  str("Whose reposts, without the @ (default: the signed-in account)"),
				"browser": browserProp,
			}), true, false),
		tool("x_unrepost", "X: undo a repost",
			"Undo the account's repost of one post, by its link (x.com or twitter.com, /photo/1 and ?s= forms too) or id: its green Repost button, then Undo repost. A post the account has not reposted is left as it is, and said so. Brings Chrome to the front briefly. Only when the user asked for it.",
			schema(map[string]any{
				"link":    str("The post's link or id"),
				"browser": browserProp,
			}, "link"), false, false),
		tool("x_download", "X: download a post",
			"Read any X post by its link, in a background tab, and save its images and videos (each video's best mp4), and for an X Article its cover and images, in a folder on this computer. Returns the author, time, caption, hashtags, the saved files, and an X Article's title and markdown.",
			schema(map[string]any{
				"link":    str("The post's link (https://x.com/<user>/status/<id>) or its id"),
				"out":     str("The folder for the files (default: the current folder); made when missing"),
				"browser": browserProp,
			}, "link"), false, false),
	}
}

// args are the arguments of every tool.
type args struct {
	Browser    string   `json:"browser"`
	TabID      int32    `json:"tab_id"`
	URL        string   `json:"url"`
	Background bool     `json:"background"`
	Focus      bool     `json:"focus"`
	TimeoutMs  int32    `json:"timeout_ms"`
	Code       string   `json:"code"`
	World      string   `json:"world"`
	File       string   `json:"file"`
	Text       string   `json:"text"`
	Media      []string `json:"media"`
	Topic      string   `json:"topic"`
	At         string   `json:"at"`
	Now        bool     `json:"now"`
	Match      string   `json:"match"`
	To         string   `json:"to"`
	Limit      int32    `json:"limit"`
	Title      string   `json:"title"`
	Folder     string   `json:"folder"`
	Search     string   `json:"search"`
	Link       string   `json:"link"`
	Handle     string   `json:"handle"`
	Out        string   `json:"out"`
	Audience   string   `json:"audience"`
	Tab        string   `json:"tab"`
	// medium_*, linkedin_*, tiktok_*, chatgpt_*
	Story        string   `json:"story"`
	Cover        string   `json:"cover"`
	Topics       []string `json:"topics"`
	RemoveTopics []string `json:"remove_topics"`
	Video        string   `json:"video"`
	Description  string   `json:"description"`
	Tags         []string `json:"tags"`
	Short        bool     `json:"short"`
	AllowPublic  bool     `json:"allow_public"`
	Caption      string   `json:"caption"`
	When         string   `json:"when"`
	Prompt       string   `json:"prompt"`
	Keep         bool     `json:"keep"`
	Chat         string   `json:"chat"`
	WaitSeconds  int32    `json:"wait_seconds"`
	Images       []string `json:"images"`
	// instagram_*
	Rehearse bool   `json:"rehearse"`
	AILabel  bool   `json:"ai_label"`
	Post     string `json:"post"`
	// telegram_*
	Name     string `json:"name"`
	Username string `json:"username"`
	Group    string `json:"group"`
	User     string `json:"user"`
	// shopee_*
	Product     string   `json:"product"`
	Filter      string   `json:"filter"`
	Publish     string   `json:"publish"`
	Photos      []string `json:"photos"`
	RemoveVideo bool     `json:"remove_video"`
	WithMedia   bool     `json:"with_media"`
	// gmaps_*
	Keyword       string  `json:"keyword"`
	Latitude      float64 `json:"latitude"`
	Longitude     float64 `json:"longitude"`
	PlusCode      string  `json:"plus_code"`
	Zoom          float64 `json:"zoom"`
	VisitWebsites bool    `json:"visit_websites"`
	// trends_*
	Geo      string `json:"geo"`
	Time     string `json:"time"`
	Category int    `json:"category"`
	Property string `json:"property"`
	Country  string `json:"country"`
}

// Call runs one of the sites' tools (args as JSON, or empty) and returns
// its text: the bridge's MCP server sends it the tools Tools defines.
func (s *Sites) Call(ctx context.Context, name string, raw json.RawMessage) ([]any, error) {
	var a args
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, fmt.Errorf("arguments: %w", err)
		}
	}
	var text string
	var err error
	switch {
	case strings.HasPrefix(name, "threads_"):
		text, err = s.threads(ctx, name, a)
	case strings.HasPrefix(name, "vidara_"):
		text, err = s.vidara(ctx, name, a)
	case strings.HasPrefix(name, "facebook_"):
		text, err = s.facebook(ctx, name, a)
	case strings.HasPrefix(name, "x_"):
		text, err = s.x(ctx, name, a)
	case strings.HasPrefix(name, "medium_"):
		text, err = s.medium(ctx, name, a)
	case strings.HasPrefix(name, "linkedin_"):
		text, err = s.linkedin(ctx, name, a)
	case strings.HasPrefix(name, "tiktok_"):
		text, err = s.tiktok(ctx, name, a)
	case strings.HasPrefix(name, "youtube_"):
		text, err = s.youtube(ctx, name, a)
	case strings.HasPrefix(name, "instagram_"):
		text, err = s.instagram(ctx, name, a)
	case strings.HasPrefix(name, "telegram_"):
		text, err = s.telegram(ctx, name, a)
	case strings.HasPrefix(name, "shopee_"):
		text, err = s.shopee(ctx, name, a)
	case strings.HasPrefix(name, "gmaps_"):
		text, err = s.gmaps(ctx, name, a)
	case strings.HasPrefix(name, "trends_"):
		text, err = s.trends(ctx, name, a)
	case strings.HasPrefix(name, "chatgpt_"):
		text, err = s.chatgpt(ctx, name, a)
	case strings.HasPrefix(name, "gemini_"):
		text, err = s.gemini(ctx, name, a)
	case strings.HasPrefix(name, "grok_"):
		text, err = s.grok(ctx, name, a)
	case strings.HasPrefix(name, "claude_"):
		text, err = s.claude(ctx, name, a)
	default:
		err = fmt.Errorf("unknown tool %q", name)
	}
	if err != nil {
		return nil, err
	}
	return []any{bridge.TextContent(text)}, nil
}

func (s *Sites) threads(ctx context.Context, name string, a args) (string, error) {
	t := s.Threads
	switch name {
	case "threads_status":
		st, err := t.Status(ctx, a.Browser)
		if err != nil {
			return "", err
		}
		if !st.SignedIn {
			return "The browser is not signed in to Threads.", nil
		}
		return "Signed in to Threads as @" + st.Username + ".", nil
	case "threads_post":
		req, err := postRequest(a)
		if err != nil {
			return "", err
		}
		r, err := t.Post(ctx, req)
		if err != nil {
			return "", err
		}
		if a.Now {
			return "Posted.", nil
		}
		return "Scheduled: " + r.Shown, nil
	case "threads_scheduled":
		posts, err := t.ListScheduled(ctx, a.Browser)
		if err != nil {
			return "", err
		}
		if len(posts) == 0 {
			return "Nothing is scheduled.", nil
		}
		var b strings.Builder
		for _, p := range posts {
			fmt.Fprintf(&b, "%s (%s)\n%s\n\n", localTime(p.At), p.Shown, p.Text)
		}
		return b.String(), nil
	case "threads_reschedule":
		to, err := threads.ParseTime(a.To)
		if err != nil {
			return "", err
		}
		at, err := optionalTime(a.At)
		if err != nil {
			return "", err
		}
		p, err := t.Reschedule(ctx, a.Browser, a.Match, at, to)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Moved to %s (%s):\n%s", localTime(p.At), p.Shown, p.Text), nil
	case "threads_unschedule":
		at, err := optionalTime(a.At)
		if err != nil {
			return "", err
		}
		p, err := t.Unschedule(ctx, a.Browser, a.Match, at)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Deleted the thread scheduled %s:\n%s", p.Shown, p.Text), nil
	case "threads_posts":
		posts, err := t.ListPosts(ctx, a.Browser, int(a.Limit))
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, p := range posts {
			fmt.Fprintf(&b, "%s %s\n%s\n\n", localTime(p.At), p.Url, p.Text)
		}
		return b.String(), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

func (s *Sites) vidara(ctx context.Context, name string, a args) (string, error) {
	v := s.Vidara
	switch name {
	case "vidara_status":
		st, err := v.Status(ctx, a.Browser)
		if err != nil {
			return "", err
		}
		if !st.SignedIn {
			return "The browser is not signed in to Vidara.", nil
		}
		return fmt.Sprintf("Signed in to Vidara as %s, %s.", st.Username, st.Storage), nil
	case "vidara_upload":
		if a.File == "" {
			return "", errors.New("file is required")
		}
		r, err := v.Upload(ctx, vidara.Upload{File: a.File, Title: a.Title, Folder: a.Folder, Browser: a.Browser})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Uploaded: %s\n%s", r.URL, formatVideo(*r)), nil
	case "vidara_videos":
		vs, total, err := v.Videos(ctx, a.Browser, a.Search, int(a.Limit))
		if err != nil {
			return "", err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d shown, %d in all.\n", len(vs), total)
		for _, r := range vs {
			fmt.Fprintln(&b, formatVideo(r))
		}
		return b.String(), nil
	case "vidara_delete":
		r, err := v.Delete(ctx, a.Browser, a.Match)
		if err != nil {
			return "", err
		}
		return "Deleted: " + formatVideo(*r), nil
	case "vidara_download":
		if a.Link == "" {
			return "", errors.New("link is required")
		}
		d, err := v.Download(ctx, a.Browser, a.Link, a.Out)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Saved %q (%s, %s) to %s.", d.Title, d.Stream, formatBytes(d.Bytes), d.Path), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// formatVideo is one video on one line: `KZ4JLnq7XNR2f "Title" 11.67 MB, 0 views, 2026-10-23, Active https://...`.
func formatVideo(v vidara.Video) string {
	return fmt.Sprintf("%s %q %s, %s views, %s, %s %s", v.Code, v.Title, v.Size, v.Views, v.Uploaded, v.Status, v.URL)
}

func formatBytes(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

// postRequest makes threads_post's request: from the file, or from text and
// media, with at overriding the file's time.
func postRequest(a args) (*threadsv1.PostRequest, error) {
	var th *threads.Thread
	switch {
	case a.File != "" && a.Text != "":
		return nil, errors.New("give file or text, not both")
	case a.File != "":
		var err error
		if th, err = threads.ParseFile(a.File); err != nil {
			return nil, err
		}
	case a.Text != "" || len(a.Media) > 0:
		th = &threads.Thread{Posts: []threads.Post{{Text: a.Text, Media: a.Media}}}
	default:
		return nil, errors.New("file or text is required")
	}
	if a.At != "" {
		at, err := threads.ParseTime(a.At)
		if err != nil {
			return nil, err
		}
		th.At = at
	}
	if a.Topic != "" && len(th.Posts) > 0 {
		th.Posts[0].Topic = a.Topic
	}
	switch {
	case a.Now && !th.At.IsZero():
		return nil, errors.New("give at or now, not both")
	case !a.Now && th.At.IsZero():
		return nil, errors.New("give at (or at: in the file); now only when the user asked to publish at once")
	}
	if err := th.Check(); err != nil {
		return nil, err
	}
	return th.Request(a.Browser, a.Now)
}

// optionalTime reads a time argument, zero when it is not given.
func optionalTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return threads.ParseTime(s)
}

func localTime(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return "?"
	}
	return ts.AsTime().In(time.Local).Format("2006-01-02 15:04")
}

func (s *Sites) facebook(ctx context.Context, name string, a args) (string, error) {
	f := s.Facebook
	tab := a.Tab
	if tab == "" {
		tab = "scheduled"
	}
	switch name {
	case "facebook_status":
		st, err := f.Status(ctx, a.Browser)
		if err != nil {
			return "", err
		}
		if !st.SignedIn {
			return "The browser is not signed in to Facebook.", nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Signed in to Facebook as %s (%s).\n\nPages:\n", st.Name, st.Profile)
		for _, p := range st.Pages {
			fmt.Fprintf(&b, "- %s %s\n", p.Name, p.URL)
		}
		b.WriteString("\nGroups:\n")
		for _, g := range st.Groups {
			fmt.Fprintf(&b, "- %s %s\n", g.Name, g.URL)
		}
		return b.String(), nil
	case "facebook_post":
		p, err := facebookPost(a)
		if err != nil {
			return "", err
		}
		r, err := f.Post(ctx, *p)
		if err != nil {
			return "", err
		}
		if p.Now {
			return "Posted.", nil
		}
		return "Scheduled: " + r.Shown, nil
	case "facebook_posts":
		rows, err := f.Posts(ctx, a.Browser, tab)
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			return "No " + tab + " posts.", nil
		}
		var b strings.Builder
		for _, r := range rows {
			fmt.Fprintf(&b, "%s, %s\n%s\n\n", r.Status, r.When, r.Text)
		}
		return b.String(), nil
	case "facebook_delete":
		r, err := f.Delete(ctx, a.Browser, tab, a.Match)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Deleted the %s post (%s):\n%s", r.Status, r.When, r.Text), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// facebookPost makes facebook_post's post: from the file, or from text and
// media, with to, audience and at overriding the file's.
func facebookPost(a args) (*facebook.Post, error) {
	var p *facebook.Post
	switch {
	case a.File != "" && a.Text != "":
		return nil, errors.New("give file or text, not both")
	case a.File != "":
		var err error
		if p, err = facebook.ParseFile(a.File); err != nil {
			return nil, err
		}
		p.Media = append(p.Media, a.Media...)
	case a.Text != "" || len(a.Media) > 0:
		p = &facebook.Post{Target: facebook.Profile, Text: a.Text, Media: a.Media}
	default:
		return nil, errors.New("file or text is required")
	}
	p.Browser = a.Browser
	if a.To != "" {
		if err := p.SetTarget(a.To); err != nil {
			return nil, err
		}
	}
	if a.Audience != "" {
		p.Audience = facebook.Audience(a.Audience)
	}
	if a.At != "" {
		at, err := facebook.ParseTime(a.At)
		if err != nil {
			return nil, err
		}
		p.At = at
	}
	p.Now = a.Now
	if err := p.Check(time.Now()); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Sites) x(ctx context.Context, name string, a args) (string, error) {
	switch name {
	case "x_status":
		st, err := s.X.Status(ctx, a.Browser)
		if err != nil {
			return "", err
		}
		if !st.SignedIn {
			return "The browser is not signed in to X.", nil
		}
		return fmt.Sprintf("Signed in to X as %s (@%s).", st.Name, st.Handle), nil
	case "x_post":
		th, err := xThread(a)
		if err != nil {
			return "", err
		}
		r, err := s.X.Post(ctx, *th)
		if err != nil {
			return "", err
		}
		if th.Now {
			return "Posted.", nil
		}
		return "Scheduled: " + r.Shown, nil
	case "x_posts":
		limit := int(a.Limit)
		if limit <= 0 {
			limit = 10
		}
		rows, err := s.X.Posts(ctx, a.Browser, limit)
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			return "No published posts.", nil
		}
		var b strings.Builder
		for _, r := range rows {
			fmt.Fprintf(&b, "%s %s\n%s\n\n", r.At.Format("2006-01-02 15:04"), r.Link, r.Text)
		}
		return b.String(), nil
	case "x_scheduled":
		list, err := s.X.ListScheduled(ctx, a.Browser)
		if err != nil {
			return "", err
		}
		if len(list) == 0 {
			return "Nothing is scheduled.", nil
		}
		var b strings.Builder
		for _, p := range list {
			fmt.Fprintf(&b, "%s %s\n%s\n\n", p.At.Format("2006-01-02 15:04"), p.More, p.Text)
		}
		return b.String(), nil
	case "x_reschedule", "x_unschedule":
		var at time.Time
		if a.At != "" {
			var err error
			if at, err = x.ParseTime(a.At); err != nil {
				return "", err
			}
		}
		if name == "x_unschedule" {
			p, err := s.X.Unschedule(ctx, a.Browser, a.Match, at)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Deleted the thread scheduled for %s:\n%s", p.At.Format("2006-01-02 15:04"), p.Text), nil
		}
		to, err := x.ParseTime(a.To)
		if err != nil {
			return "", err
		}
		p, err := s.X.Reschedule(ctx, a.Browser, a.Match, at, to)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Moved to %s:\n%s", p.At.Format("2006-01-02 15:04"), p.Text), nil
	case "x_delete":
		p, err := s.X.DeletePost(ctx, a.Browser, a.Match)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Deleted the post of %s (%s):\n%s", p.At.Format("2006-01-02 15:04"), p.Link, p.Text), nil
	case "x_reposts":
		who, rows, err := s.X.Reposts(ctx, a.Browser, a.Handle, int(a.Limit))
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			return fmt.Sprintf("@%s has no reposts.", who), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d reposts of @%s, the latest first:\n\n", len(rows), who)
		for _, r := range rows {
			at := "unknown"
			if !r.Reposted.IsZero() {
				at = r.Reposted.Local().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(&b, "%s by %s (@%s), posted %s, reposted %s", r.Link, r.Author, r.Handle, r.Created.Local().Format("2006-01-02 15:04"), at)
			if len(r.Media) > 0 {
				fmt.Fprintf(&b, ", media: %s", strings.Join(r.Media, ", "))
			}
			fmt.Fprintf(&b, "\n%s\n\n", r.Text)
		}
		return b.String(), nil
	case "x_unrepost":
		u, err := s.X.Unrepost(ctx, a.Browser, a.Link)
		if err != nil {
			return "", err
		}
		if !u.Undone {
			return "The account had not reposted " + u.Link + ": nothing was pressed.", nil
		}
		return "Undid the repost of " + u.Link + ".", nil
	case "x_download":
		d, err := s.X.Download(ctx, a.Browser, a.Link, a.Out)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s by %s (@%s), %s\n", d.URL, d.Author, d.Handle, d.Created.Local().Format("2006-01-02 15:04"))
		if len(d.Tags) > 0 {
			fmt.Fprintf(&b, "Tags: #%s\n", strings.Join(d.Tags, " #"))
		}
		for _, m := range d.Media {
			fmt.Fprintf(&b, "Saved %s: %s\n", m.Type, m.File)
		}
		fmt.Fprintf(&b, "\nCaption:\n%s\n", d.Caption)
		if d.Title != "" {
			fmt.Fprintf(&b, "\nX Article, as markdown:\n%s\n", d.Text)
		}
		return b.String(), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// xThread makes x_post's thread: from the file, or from one post's text and
// media, with at overriding the file's.
func xThread(a args) (*x.Thread, error) {
	var th *x.Thread
	switch {
	case a.File != "" && (a.Text != "" || len(a.Media) > 0):
		return nil, errors.New("give file, or text and media, not both")
	case a.File != "":
		var err error
		if th, err = x.ParseFile(a.File); err != nil {
			return nil, err
		}
	case a.Text != "" || len(a.Media) > 0:
		th = &x.Thread{Posts: []x.Post{{Text: a.Text, Media: a.Media}}}
	default:
		return nil, errors.New("file or text is required")
	}
	th.Browser = a.Browser
	if a.At != "" {
		at, err := x.ParseTime(a.At)
		if err != nil {
			return nil, err
		}
		th.At = at
	}
	th.Now = a.Now
	if err := th.Check(time.Now()); err != nil {
		return nil, err
	}
	return th, nil
}
