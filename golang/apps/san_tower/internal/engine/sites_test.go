package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	chatgptv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/chatgpt/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/chatgpt/v1/chatgptv1connect"
	claudev1 "github.com/wargasipil/san_remote_apps/gen/san/remote/claude/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/claude/v1/claudev1connect"
	geminiv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/gemini/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/gemini/v1/geminiv1connect"
	grokv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/grok/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/grok/v1/grokv1connect"
	instagramv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/instagram/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/instagram/v1/instagramv1connect"
	linkedinv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/linkedin/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/linkedin/v1/linkedinv1connect"
	mediumv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/medium/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/medium/v1/mediumv1connect"
	tiktokv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/tiktok/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/tiktok/v1/tiktokv1connect"
	youtubev1 "github.com/wargasipil/san_remote_apps/gen/san/remote/youtube/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/youtube/v1/youtubev1connect"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	v1 "github.com/wargasipil/san_tower/gen/san/tower/v1"
)

// The fakes of sites.go's services, which remote (social_test.go) serves.

type fakeMedium struct {
	mediumv1connect.UnimplementedMediumServiceHandler
	*fakeRemote
}

func (f fakeMedium) CreateDraft(_ context.Context, req *connect.Request[mediumv1.CreateDraftRequest]) (*connect.Response[mediumv1.CreateDraftResponse], error) {
	f.medium = req.Msg
	return connect.NewResponse(&mediumv1.CreateDraftResponse{Story: &mediumv1.Story{Id: "f08623feda65", Url: "https://medium.com/p/f08623feda65/edit", Title: "Uji", At: req.Msg.At}}), nil
}

func (fakeMedium) ListScheduled(context.Context, *connect.Request[mediumv1.ListScheduledRequest]) (*connect.Response[mediumv1.ListScheduledResponse], error) {
	day := time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)
	return connect.NewResponse(&mediumv1.ListScheduledResponse{Stories: []*mediumv1.Story{
		{Id: "a", Title: "Sooner", At: timestamppb.New(day)},
		{Id: "b", Title: "Later", At: timestamppb.New(day.Add(24 * time.Hour))},
	}}), nil
}

func (fakeMedium) ListDrafts(context.Context, *connect.Request[mediumv1.ListDraftsRequest]) (*connect.Response[mediumv1.ListDraftsResponse], error) {
	return connect.NewResponse(&mediumv1.ListDraftsResponse{Stories: []*mediumv1.Story{{Id: "c", Title: "Newest draft"}, {Id: "d", Title: "Older draft"}}}), nil
}

type fakeLinkedIn struct {
	linkedinv1connect.UnimplementedLinkedInServiceHandler
	*fakeRemote
}

func (f fakeLinkedIn) CreateDraft(_ context.Context, req *connect.Request[linkedinv1.CreateDraftRequest]) (*connect.Response[linkedinv1.CreateDraftResponse], error) {
	f.linkedin = req.Msg
	return connect.NewResponse(&linkedinv1.CreateDraftResponse{Article: &linkedinv1.Article{Id: "7515804761766535168", Url: "https://www.linkedin.com/article/edit/7515804761766535168/"}}), nil
}

type fakeTikTok struct {
	tiktokv1connect.UnimplementedTikTokServiceHandler
	*fakeRemote
}

func (f fakeTikTok) SchedulePost(_ context.Context, req *connect.Request[tiktokv1.SchedulePostRequest]) (*connect.Response[tiktokv1.SchedulePostResponse], error) {
	f.tiktok = req.Msg
	return connect.NewResponse(&tiktokv1.SchedulePostResponse{At: req.Msg.At, Listed: "00:06 Uji Nov 3, 7:00 PM Everyone 0 0 0"}), nil
}

// One post ahead, one published.
func (fakeTikTok) ListPosts(context.Context, *connect.Request[tiktokv1.ListPostsRequest]) (*connect.Response[tiktokv1.ListPostsResponse], error) {
	return connect.NewResponse(&tiktokv1.ListPostsResponse{Posts: []*tiktokv1.Post{
		{Caption: "ahead", At: timestamppb.New(time.Now().Add(72 * time.Hour))},
		{Caption: "past", At: timestamppb.New(time.Now().Add(-72 * time.Hour))},
	}}), nil
}

type fakeChatGPT struct {
	chatgptv1connect.UnimplementedChatGPTServiceHandler
	*fakeRemote
}

func (f fakeChatGPT) Ask(_ context.Context, req *connect.Request[chatgptv1.AskRequest]) (*connect.Response[chatgptv1.AskResponse], error) {
	f.chatgpt = req.Msg
	return connect.NewResponse(&chatgptv1.AskResponse{Text: "- Jakarta\n- Surabaya", Temporary: true}), nil
}

func (fakeChatGPT) GetStatus(context.Context, *connect.Request[chatgptv1.GetStatusRequest]) (*connect.Response[chatgptv1.GetStatusResponse], error) {
	return connect.NewResponse(&chatgptv1.GetStatusResponse{Status: &chatgptv1.Status{SignedIn: true, Name: "Get Resolved", Plan: "Free"}}), nil
}

// run runs one step of kind after a topic event, with values.
func run(t *testing.T, env Env, kind string, values ...string) ([]*v1.StepRun, error) {
	t.Helper()
	g := &v1.Graph{
		Steps: []*v1.Step{step("ev", TopicEvent), step("s", kind, values...)},
		Links: []*v1.Link{link("ev", "Event", "s", "Event")},
	}
	return Execute(context.Background(), g, "ev", nil, env)
}

func textOut(t *testing.T, s *v1.StepRun, output string) string {
	t.Helper()
	var v wrapperspb.StringValue
	if err := s.Outputs[output].UnmarshalTo(&v); err != nil {
		t.Fatal(err)
	}
	return v.Value
}

func objectOut(t *testing.T, s *v1.StepRun, output string) *structpb.Value {
	t.Helper()
	var v structpb.Value
	if err := s.Outputs[output].UnmarshalTo(&v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func TestMediumDraft(t *testing.T) {
	f, env := remote(t)
	file := filepath.Join(t.TempDir(), "uji.md")
	// Without At, a draft only.
	steps, err := run(t, env, "medium-draft", "Connection", "1", "File", file, "Topics", " Programming, Golang ,")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.medium; r.GetFile() != file || r.GetAt() != nil || strings.Join(r.GetTopics(), "|") != "Programming|Golang" {
		t.Errorf("request = %v", r)
	}
	if textOut(t, steps[1], "Link") != "https://medium.com/p/f08623feda65/edit" {
		t.Errorf("Link = %q", textOut(t, steps[1], "Link"))
	}
	// With At, scheduled.
	if _, err := run(t, env, "medium-draft", "Connection", "1", "File", file, "At", "2026-11-24 09:00"); err != nil {
		t.Fatal(err)
	}
	if !f.medium.GetAt().AsTime().Equal(time.Date(2026, 11, 24, 9, 0, 0, 0, time.Local)) {
		t.Errorf("at = %v", f.medium.GetAt())
	}
	// A relative path never reaches san_remote.
	f.medium = nil
	if _, err := run(t, env, "medium-draft", "Connection", "1", "File", "uji.md"); err == nil || !strings.Contains(err.Error(), "absolute path") || f.medium != nil {
		t.Errorf("relative file: %v, %v", err, f.medium)
	}
}

func TestLinkedInDraft(t *testing.T) {
	f, env := remote(t)
	dir := t.TempDir()
	file, cover := filepath.Join(dir, "uji.md"), filepath.Join(dir, "cover.png")
	steps, err := run(t, env, "linkedin-draft", "Connection", "1", "File", file, "Cover", cover, "Text", "Bagian 1.", "At", "+2d")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.linkedin; r.GetFile() != file || r.GetCover() != cover || r.GetText() != "Bagian 1." || r.GetAt() == nil {
		t.Errorf("request = %v", r)
	}
	if !strings.HasPrefix(textOut(t, steps[1], "Link"), "https://www.linkedin.com/article/edit/") {
		t.Errorf("Link = %q", textOut(t, steps[1], "Link"))
	}
	if _, err := run(t, env, "linkedin-draft", "Connection", "1", "File", file, "Cover", "cover.png"); err == nil || !strings.Contains(err.Error(), "Cover") {
		t.Errorf("relative cover: %v", err)
	}
}

func TestTikTokPost(t *testing.T) {
	f, env := remote(t)
	video := filepath.Join(t.TempDir(), "v.mp4")
	before := time.Now()
	steps, err := run(t, env, "tiktok-post", "Connection", "1", "Video", video, "Caption", "Uji #gamedev", "At", "+1d")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.tiktok; r.GetVideo() != video || r.GetCaption() != "Uji #gamedev" || r.GetAt().AsTime().Before(before.Add(24*time.Hour)) {
		t.Errorf("request = %v", r)
	}
	if objectOut(t, steps[1], "Result").GetStructValue().Fields["listed"].GetStringValue() == "" {
		t.Error("Result has no listed")
	}
	// TikTok only schedules.
	if _, err := run(t, env, "tiktok-post", "Connection", "1", "Video", video); err == nil || !strings.Contains(err.Error(), "only scheduled") {
		t.Errorf("no time: %v", err)
	}
}

func TestChatGPTAsk(t *testing.T) {
	f, env := remote(t)
	steps, err := run(t, env, "chatgpt-ask", "Connection", "1", "Prompt", "Dua kota besar?", "Wait", "2m")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.chatgpt; r.GetPrompt() != "Dua kota besar?" || r.GetWaitSeconds() != 120 || r.GetKeep() || r.GetStay() {
		t.Errorf("request = %v", r)
	}
	// Temporary No keeps the chat in the history, on each browser ask.
	for kind, req := range map[string]func() interface{ GetKeep() bool }{
		"chatgpt-ask":        func() interface{ GetKeep() bool } { return f.chatgpt },
		"gemini-ask":         func() interface{ GetKeep() bool } { return f.gemini },
		"grok-ask":           func() interface{ GetKeep() bool } { return f.grok },
		"claude-ask-browser": func() interface{ GetKeep() bool } { return f.claude },
	} {
		if _, err := run(t, env, kind, "Connection", "1", "Prompt", "x", "Temporary", "No"); err != nil || !req().GetKeep() {
			t.Errorf("%s with Temporary No: %v, %v", kind, req(), err)
		}
		if _, err := run(t, env, kind, "Connection", "1", "Prompt", "x", "Temporary", "Yes"); err != nil || req().GetKeep() {
			t.Errorf("%s with Temporary Yes: %v, %v", kind, req(), err)
		}
	}
	// Chat Stay leaves the tab open on the chat, on each browser ask.
	for kind, req := range map[string]func() interface{ GetStay() bool }{
		"chatgpt-ask":        func() interface{ GetStay() bool } { return f.chatgpt },
		"gemini-ask":         func() interface{ GetStay() bool } { return f.gemini },
		"grok-ask":           func() interface{ GetStay() bool } { return f.grok },
		"claude-ask-browser": func() interface{ GetStay() bool } { return f.claude },
	} {
		if _, err := run(t, env, kind, "Connection", "1", "Prompt", "x", "Chat", "Stay"); err != nil || !req().GetStay() {
			t.Errorf("%s with Chat Stay: %v, %v", kind, req(), err)
		}
	}
	if textOut(t, steps[1], "Answer") != "- Jakarta\n- Surabaya" {
		t.Errorf("Answer = %q", textOut(t, steps[1], "Answer"))
	}
	for name, values := range map[string][]string{
		"no prompt": {"Connection", "1"},
		"bad wait":  {"Connection", "1", "Prompt", "x", "Wait", "soon"},
	} {
		if _, err := run(t, env, "chatgpt-ask", values...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

type fakeGemini struct {
	geminiv1connect.UnimplementedGeminiServiceHandler
	*fakeRemote
}

func (f fakeGemini) Ask(_ context.Context, req *connect.Request[geminiv1.AskRequest]) (*connect.Response[geminiv1.AskResponse], error) {
	f.gemini = req.Msg
	return connect.NewResponse(&geminiv1.AskResponse{Text: "Biru", Temporary: true}), nil
}

func (fakeGemini) GetStatus(context.Context, *connect.Request[geminiv1.GetStatusRequest]) (*connect.Response[geminiv1.GetStatusResponse], error) {
	return connect.NewResponse(&geminiv1.GetStatusResponse{Status: &geminiv1.Status{SignedIn: true, Name: "Heri"}}), nil
}

func TestGeminiAsk(t *testing.T) {
	f, env := remote(t)
	steps, err := run(t, env, "gemini-ask", "Connection", "1", "Prompt", "Warna langit?", "Wait", "90s")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.gemini; r.GetPrompt() != "Warna langit?" || r.GetWaitSeconds() != 90 || r.GetKeep() {
		t.Errorf("request = %v", r)
	}
	if textOut(t, steps[1], "Answer") != "Biru" {
		t.Errorf("Answer = %q", textOut(t, steps[1], "Answer"))
	}
	if _, err := run(t, env, "gemini-ask", "Connection", "1"); err == nil || !strings.Contains(err.Error(), "Prompt is empty") {
		t.Errorf("no prompt: %v", err)
	}
	steps, err = run(t, env, "social-status", "Connection", "1", "Site", "Gemini")
	if err != nil || objectOut(t, steps[1], "Status").GetStructValue().Fields["name"].GetStringValue() != "Heri" {
		t.Errorf("gemini status: %s, %v", ran(steps), err)
	}
}

type fakeGrok struct {
	grokv1connect.UnimplementedGrokServiceHandler
	*fakeRemote
}

func (f fakeGrok) Ask(_ context.Context, req *connect.Request[grokv1.AskRequest]) (*connect.Response[grokv1.AskResponse], error) {
	f.grok = req.Msg
	if req.Msg.Keep {
		return connect.NewResponse(&grokv1.AskResponse{Text: "Biru", Chat: "https://grok.com/c/afbd98ee-5e8e-4d7f-bea5-bccacc799205"}), nil
	}
	return connect.NewResponse(&grokv1.AskResponse{Text: "Jakarta\n\n[Jakarta - Wikipedia](https://id.wikipedia.org/wiki/Jakarta)", Private: true}), nil
}

func (fakeGrok) GetStatus(context.Context, *connect.Request[grokv1.GetStatusRequest]) (*connect.Response[grokv1.GetStatusResponse], error) {
	return connect.NewResponse(&grokv1.GetStatusResponse{Status: &grokv1.Status{SignedIn: true, Name: "Persatuan Bangsa"}}), nil
}

// Grok Ask asks Grok through San Remote's GrokService: a Private chat by
// default, with no Chat Link; Temporary No a kept one, whose link comes
// out; the answer as San Remote gives it, links as markdown.
func TestGrokAsk(t *testing.T) {
	f, env := remote(t)
	steps, err := run(t, env, "grok-ask", "Connection", "1", "Prompt", "Jawab satu kata: ibu kota Indonesia?", "Wait", "2m")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.grok; r.GetPrompt() != "Jawab satu kata: ibu kota Indonesia?" || r.GetWaitSeconds() != 120 || r.GetKeep() || r.GetStay() || r.GetChat() != "" {
		t.Errorf("request = %v", r)
	}
	if got := textOut(t, steps[1], "Answer"); got != "Jakarta\n\n[Jakarta - Wikipedia](https://id.wikipedia.org/wiki/Jakarta)" {
		t.Errorf("Answer = %q", got)
	}
	if got := textOut(t, steps[1], "Chat Link"); got != "" {
		t.Errorf("a Private chat's Chat Link = %q", got)
	}
	steps, err = run(t, env, "grok-ask", "Connection", "1", "Prompt", "Warna langit?", "Temporary", "No")
	if err != nil || !f.grok.GetKeep() || textOut(t, steps[1], "Chat Link") != "https://grok.com/c/afbd98ee-5e8e-4d7f-bea5-bccacc799205" {
		t.Errorf("kept: %v, %v", err, f.grok)
	}
	// A chat's link goes on in that chat, kept.
	if _, err := run(t, env, "grok-ask", "Connection", "1", "Prompt", "Lanjut", "Chat Link", "https://grok.com/c/afbd98ee-5e8e-4d7f-bea5-bccacc799205"); err != nil ||
		f.grok.GetChat() != "https://grok.com/c/afbd98ee-5e8e-4d7f-bea5-bccacc799205" || !f.grok.GetKeep() {
		t.Errorf("chat link: %v, %v", err, f.grok)
	}
	// Nothing to ask fails before San Remote is called.
	f.grok = nil
	if _, err := run(t, env, "grok-ask", "Connection", "1"); err == nil || !strings.Contains(err.Error(), "Prompt is empty") || f.grok != nil {
		t.Errorf("no prompt: %v, %v", err, f.grok)
	}
	steps, err = run(t, env, "social-status", "Connection", "1", "Site", "Grok")
	if err != nil || objectOut(t, steps[1], "Status").GetStructValue().Fields["name"].GetStringValue() != "Persatuan Bangsa" {
		t.Errorf("grok status: %s, %v", ran(steps), err)
	}
}

type fakeClaude struct {
	claudev1connect.UnimplementedClaudeServiceHandler
	*fakeRemote
}

func (f fakeClaude) Ask(_ context.Context, req *connect.Request[claudev1.AskRequest]) (*connect.Response[claudev1.AskResponse], error) {
	f.claude = req.Msg
	return connect.NewResponse(&claudev1.AskResponse{Text: "**Jakarta** dan Surabaya", Incognito: true}), nil
}

func (fakeClaude) GetStatus(context.Context, *connect.Request[claudev1.GetStatusRequest]) (*connect.Response[claudev1.GetStatusResponse], error) {
	return connect.NewResponse(&claudev1.GetStatusResponse{Status: &claudev1.Status{SignedIn: true, Name: "sease", Plan: "Free"}}), nil
}

func TestClaudeAskBrowser(t *testing.T) {
	f, env := remote(t)
	steps, err := run(t, env, "claude-ask-browser", "Connection", "1", "Prompt", "Dua kota besar?")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.claude; r.GetPrompt() != "Dua kota besar?" || r.GetWaitSeconds() != 0 || r.GetKeep() {
		t.Errorf("request = %v", r)
	}
	if textOut(t, steps[1], "Answer") != "**Jakarta** dan Surabaya" {
		t.Errorf("Answer = %q", textOut(t, steps[1], "Answer"))
	}
	steps, err = run(t, env, "social-status", "Connection", "1", "Site", "Claude")
	if err != nil || objectOut(t, steps[1], "Status").GetStructValue().Fields["plan"].GetStringValue() != "Free" {
		t.Errorf("claude status: %s, %v", ran(steps), err)
	}
}

func TestSiteLists(t *testing.T) {
	_, env := remote(t)
	// Medium's last scheduled story is the latest one; its title is Text.
	steps, err := run(t, env, "last-scheduled-post", "Connection", "1", "Site", "Medium")
	if err != nil || strings.Join(steps[1].Fired, ",") != "Found,Done" || textOut(t, steps[1], "Text") != "Later" {
		t.Fatalf("medium: %s, %v", ran(steps), err)
	}
	// Drafts have no time: Last is the first listed.
	steps, err = run(t, env, "social-posts", "Connection", "1", "Site", "Medium", "List", "Drafts")
	if err != nil || objectOut(t, steps[1], "Last").GetStructValue().Fields["title"].GetStringValue() != "Newest draft" {
		t.Fatalf("medium drafts: %s, %v", ran(steps), err)
	}
	// TikTok's scheduled posts are the ones still ahead.
	steps, err = run(t, env, "social-posts", "Connection", "1", "Site", "TikTok", "List", "Scheduled")
	if err != nil || len(objectOut(t, steps[1], "Posts").GetListValue().Values) != 1 {
		t.Fatalf("tiktok scheduled: %s, %v", ran(steps), err)
	}
	if v := objectOut(t, steps[1], "Last").GetStructValue().Fields["caption"].GetStringValue(); v != "ahead" {
		t.Errorf("tiktok scheduled Last = %q", v)
	}
	if _, err := run(t, env, "social-posts", "Connection", "1", "Site", "X", "List", "Drafts"); err == nil || !strings.Contains(err.Error(), "no drafts") {
		t.Errorf("x drafts: %v", err)
	}
	steps, err = run(t, env, "social-status", "Connection", "1", "Site", "ChatGPT")
	if err != nil || objectOut(t, steps[1], "Status").GetStructValue().Fields["plan"].GetStringValue() != "Free" {
		t.Errorf("chatgpt status: %s, %v", ran(steps), err)
	}
}

type fakeYouTube struct {
	youtubev1connect.UnimplementedYouTubeServiceHandler
	*fakeRemote
}

func (f fakeYouTube) UploadVideo(_ context.Context, req *connect.Request[youtubev1.UploadVideoRequest]) (*connect.Response[youtubev1.UploadVideoResponse], error) {
	f.youtube = req.Msg
	url := "https://youtu.be/abcdefghijk"
	if req.Msg.Short {
		url = "https://youtube.com/shorts/abcdefghijk"
	}
	return connect.NewResponse(&youtubev1.UploadVideoResponse{Video: &youtubev1.Video{Id: "abcdefghijk", Title: req.Msg.Title, Visibility: "Private", Short: req.Msg.Short, Url: url}}), nil
}

func (f fakeYouTube) DeleteVideo(_ context.Context, req *connect.Request[youtubev1.DeleteVideoRequest]) (*connect.Response[youtubev1.DeleteVideoResponse], error) {
	f.ytDelete = req.Msg
	return connect.NewResponse(&youtubev1.DeleteVideoResponse{Video: &youtubev1.Video{Id: "abcdefghijk", Visibility: "Private"}}), nil
}

func (f fakeYouTube) MakePrivate(_ context.Context, req *connect.Request[youtubev1.MakePrivateRequest]) (*connect.Response[youtubev1.MakePrivateResponse], error) {
	f.ytPriv = req.Msg
	return connect.NewResponse(&youtubev1.MakePrivateResponse{Video: &youtubev1.Video{Id: "abcdefghijk", Visibility: "Private"}}), nil
}

// YouTube Upload sends the video, its words and the Kind; without At it is
// Private. YouTube Delete never allows a Public video; YouTube Make Private
// sends the video.
func TestYouTubeSteps(t *testing.T) {
	f, env := remote(t)
	video := filepath.Join(t.TempDir(), "v.mp4")
	steps, err := run(t, env, "youtube-upload", "Connection", "1", "Video", video, "Title", "Uji", "Description", "Deskripsi", "Tags", "a, b", "Kind", "Short")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.youtube; r.GetVideo() != video || r.GetTitle() != "Uji" || r.GetDescription() != "Deskripsi" || strings.Join(r.GetTags(), "|") != "a|b" || !r.GetShort() || r.GetAt() != nil {
		t.Errorf("upload request = %v", r)
	}
	if got := textOut(t, steps[1], "Link"); got != "https://youtube.com/shorts/abcdefghijk" {
		t.Errorf("Link = %q", got)
	}
	if _, err := run(t, env, "youtube-upload", "Connection", "1", "Video", video); err == nil || !strings.Contains(err.Error(), "Title") {
		t.Errorf("no title: %v", err)
	}
	if _, err := run(t, env, "youtube-delete", "Connection", "1", "Video", "https://youtu.be/abcdefghijk"); err != nil {
		t.Fatal(err)
	}
	if r := f.ytDelete; r.GetVideo() != "https://youtu.be/abcdefghijk" || r.GetAllowPublic() {
		t.Errorf("delete request = %v", r)
	}
	if _, err := run(t, env, "youtube-private", "Connection", "1", "Video", "abcdefghijk"); err != nil || f.ytPriv.GetVideo() != "abcdefghijk" {
		t.Errorf("private: %v, %v", f.ytPriv, err)
	}
	if _, err := run(t, env, "youtube-delete", "Connection", "1"); err == nil || !strings.Contains(err.Error(), "Video") {
		t.Errorf("no video: %v", err)
	}
}

// A YouTube video's list in Social Posts, and its day, from Studio's
// content list.
func TestYouTubeList(t *testing.T) {
	for vis, want := range map[string]string{"Scheduled": "Scheduled", "Public": "Published", "Private": "Drafts", "Unlisted": "Drafts", "": "Drafts"} {
		if got := youtubeList(vis); got != want {
			t.Errorf("%q: %s, want %s", vis, got, want)
		}
	}
	if d := youtubeDay("Nov 13, 2026 Scheduled"); !d.Equal(time.Date(2026, 11, 13, 0, 0, 0, 0, time.Local)) {
		t.Errorf("day: %v", d)
	}
	if d := youtubeDay("Draft"); !d.IsZero() {
		t.Errorf("no day: %v", d)
	}
}

type fakeInstagram struct {
	instagramv1connect.UnimplementedInstagramServiceHandler
	*fakeRemote
}

// A post now is shared and found on the profile; one with a time is
// scheduled.
func (f fakeInstagram) CreatePost(_ context.Context, req *connect.Request[instagramv1.CreatePostRequest]) (*connect.Response[instagramv1.CreatePostResponse], error) {
	f.ig = req.Msg
	if req.Msg.At != nil {
		return connect.NewResponse(&instagramv1.CreatePostResponse{Kind: "post", Scheduled: true, At: req.Msg.At}), nil
	}
	return connect.NewResponse(&instagramv1.CreatePostResponse{Kind: "post", Post: &instagramv1.Post{Url: "https://www.instagram.com/p/DXe0abc/", Code: "DXe0abc", Kind: "post", Caption: req.Msg.Caption}}), nil
}

// One post scheduled in Business Suite.
func (fakeInstagram) ListScheduled(context.Context, *connect.Request[instagramv1.ListScheduledRequest]) (*connect.Response[instagramv1.ListScheduledResponse], error) {
	return connect.NewResponse(&instagramv1.ListScheduledResponse{Posts: []*instagramv1.Post{
		{Kind: "post", Caption: "Besok pagi", When: "26 November 09:00", At: timestamppb.New(time.Date(2026, 11, 26, 2, 0, 0, 0, time.UTC))},
	}}), nil
}

func (f fakeInstagram) DeletePost(_ context.Context, req *connect.Request[instagramv1.DeletePostRequest]) (*connect.Response[instagramv1.DeletePostResponse], error) {
	f.igDelete = req.Msg
	return connect.NewResponse(&instagramv1.DeletePostResponse{Post: &instagramv1.Post{Url: "https://www.instagram.com/p/DXe0abc/", Code: "DXe0abc", Caption: "Senja"}}), nil
}

func (f fakeInstagram) DeleteScheduled(_ context.Context, req *connect.Request[instagramv1.DeleteScheduledRequest]) (*connect.Response[instagramv1.DeleteScheduledResponse], error) {
	f.igUnsched = req.Msg
	return connect.NewResponse(&instagramv1.DeleteScheduledResponse{Post: &instagramv1.Post{Caption: req.Msg.Caption, When: "26 November 09:00"}}), nil
}

func (fakeInstagram) ListPosts(context.Context, *connect.Request[instagramv1.ListPostsRequest]) (*connect.Response[instagramv1.ListPostsResponse], error) {
	day := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	return connect.NewResponse(&instagramv1.ListPostsResponse{Posts: []*instagramv1.Post{
		{Code: "pinned", Caption: "Pinned, older", At: timestamppb.New(day.Add(-30 * 24 * time.Hour)), Pinned: true},
		{Code: "new", Caption: "Newest", At: timestamppb.New(day)},
		{Code: "old", Caption: "Older", At: timestamppb.New(day.Add(-24 * time.Hour))},
	}}), nil
}

// Instagram Post sends Media with the Caption and now when At is empty, a
// markdown Text with no Media, and At, on the minute, when there is one: it
// is then scheduled, and has no Link yet.
func TestInstagramPost(t *testing.T) {
	f, env := remote(t)
	dir := t.TempDir()
	one, two := filepath.Join(dir, "1.jpg"), filepath.Join(dir, "2.mp4")
	for _, p := range []string{one, two} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	steps, err := run(t, env, "instagram-post", "Connection", "1", "Media", one+"\n\n"+two+"\n", "Caption", "Senja #fotografi", "AI Label", "Yes")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.ig; len(r.GetMedia()) != 2 || r.GetMedia()[1].GetFile() != two || r.GetCaption() != "Senja #fotografi" || !r.GetNow() || r.GetAt() != nil || !r.GetAiLabel() {
		t.Errorf("request = %v", r)
	}
	if got := textOut(t, steps[1], "Link"); got != "https://www.instagram.com/p/DXe0abc/" {
		t.Errorf("Link = %q", got)
	}
	if _, err := run(t, env, "instagram-post", "Connection", "1", "Caption", "no media"); err == nil || !strings.Contains(err.Error(), "Media") {
		t.Errorf("no media: %v", err)
	}
	if _, err := run(t, env, "instagram-post", "Connection", "1", "Media", filepath.Join(dir, "gone.jpg")); err == nil || !strings.Contains(err.Error(), "not there") {
		t.Errorf("a missing file: %v", err)
	}
	md := "Senja\n\n![Laut](" + filepath.ToSlash(one) + ")"
	if _, err := run(t, env, "instagram-post", "Connection", "1", "Format", "Markdown", "Text", md); err != nil {
		t.Fatal(err)
	}
	if r := f.ig; r.GetMarkdown() != md || len(r.GetMedia()) != 0 || !r.GetNow() {
		t.Errorf("markdown request = %v", r)
	}
	before := time.Now()
	steps, err = run(t, env, "instagram-post", "Connection", "1", "Media", one, "At", "+1d")
	if err != nil {
		t.Fatal(err)
	}
	if at := f.ig.GetAt().AsTime(); f.ig.GetNow() || at.Before(before.Add(24*time.Hour)) || at.Second() != 0 {
		t.Errorf("with At, the request = %v", f.ig)
	}
	if !objectOut(t, steps[1], "Post").GetStructValue().Fields["scheduled"].GetBoolValue() || textOut(t, steps[1], "Link") != "" {
		t.Errorf("with At: Post %v, Link %q", objectOut(t, steps[1], "Post"), textOut(t, steps[1], "Link"))
	}
}

// Social Posts lists Instagram's published posts; Last is the newest, not the
// pinned one on top. Instagram has nothing scheduled.
func TestInstagramLists(t *testing.T) {
	_, env := remote(t)
	steps, err := run(t, env, "social-posts", "Connection", "1", "Site", "Instagram", "List", "Published")
	if err != nil || len(objectOut(t, steps[1], "Posts").GetListValue().Values) != 3 {
		t.Fatalf("instagram published: %s, %v", ran(steps), err)
	}
	if v := objectOut(t, steps[1], "Last").GetStructValue().Fields["code"].GetStringValue(); v != "new" {
		t.Errorf("Last = %q", v)
	}
	if _, err := run(t, env, "social-posts", "Connection", "1", "Site", "Instagram", "List", "Drafts"); err == nil || !strings.Contains(err.Error(), "no drafts") {
		t.Errorf("instagram drafts: %v", err)
	}
	// Business Suite's scheduled posts: Last Scheduled Post finds them.
	steps, err = run(t, env, "last-scheduled-post", "Connection", "1", "Site", "Instagram")
	if err != nil || strings.Join(steps[1].Fired, ",") != "Found,Done" || textOut(t, steps[1], "Text") != "Besok pagi" {
		t.Fatalf("instagram last scheduled: %s, %v", ran(steps), err)
	}
}

// Instagram Delete sends a published post's link, or a scheduled post's
// caption and time; it needs one or the other.
func TestInstagramDelete(t *testing.T) {
	f, env := remote(t)
	steps, err := run(t, env, "instagram-delete", "Connection", "1", "Post", "https://www.instagram.com/p/DXe0abc/")
	if err != nil {
		t.Fatal(err)
	}
	if f.igDelete.GetPost() != "https://www.instagram.com/p/DXe0abc/" || objectOut(t, steps[1], "Post").GetStructValue().Fields["code"].GetStringValue() != "DXe0abc" {
		t.Errorf("published: request %v, Post %v", f.igDelete, objectOut(t, steps[1], "Post"))
	}
	if _, err := run(t, env, "instagram-delete", "Connection", "1"); err == nil || !strings.Contains(err.Error(), "Post") {
		t.Errorf("no post: %v", err)
	}
	if _, err := run(t, env, "instagram-delete", "Connection", "1", "List", "Scheduled", "Caption", "Besok", "At", "2026-11-26T09:00"); err != nil {
		t.Fatal(err)
	}
	if r := f.igUnsched; r.GetCaption() != "Besok" || !r.GetAt().AsTime().Equal(time.Date(2026, 11, 26, 9, 0, 0, 0, time.Local)) {
		t.Errorf("scheduled: request %v", r)
	}
	if _, err := run(t, env, "instagram-delete", "Connection", "1", "List", "Scheduled"); err == nil || !strings.Contains(err.Error(), "Caption") {
		t.Errorf("no caption or time: %v", err)
	}
}
