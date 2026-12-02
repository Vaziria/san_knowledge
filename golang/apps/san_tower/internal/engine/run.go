package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"

	bridge "github.com/wargasipil/san_ai_bridge"
	v1 "github.com/wargasipil/san_tower/gen/san/tower/v1"
	"github.com/wargasipil/san_tower/internal/moviemov"
	"github.com/wargasipil/san_tower/internal/store"
)

// MaxSteps is the most steps one run runs, against a loop of links.
const MaxSteps = 1000

// ErrBadStart is returned when a run cannot start from the step it was given.
var ErrBadStart = errors.New("cannot start there")

// Env is what steps reach outside their graph.
type Env struct {
	// Connection looks up a connection by id: a step's Connection setting.
	Connection func(id uint32) (store.Connection, error)
	// AddConnection adds a connection, as the Connections page does: a
	// bot Telegram Create Bot made.
	AddConnection func(c store.Connection) (store.Connection, error)
	// Publish publishes data on a topic of the tower's broker and returns
	// the event's id (Publish to Topic).
	Publish func(ctx context.Context, topic string, data []byte) (uint64, error)
	// TelegramAPI is where the Bot API answers, telegram.API when empty.
	TelegramAPI string
	// GitHubAPI is where GitHub's REST API answers, github.API when empty.
	GitHubAPI string
	// MovieMov keeps the MovieMov connections' tokens from run to run, so
	// a step does not log in each time (moviemov.go). Nil: each step logs
	// in for itself.
	MovieMov *moviemov.Sessions
	// SSH are the shells SSH Session steps keep open (ssh.go), and
	// KeepHostKey keeps a server's host key in its SSH connection when the
	// connection has none yet (store.KeepSSHHostKey).
	SSH         *SSHShells
	KeepHostKey func(connectionID uint32, key string) error
	// BinanceURL is where Binance answers, whatever a connection's network:
	// a fake in tests. Empty: the network's own.
	BinanceURL string
	// Exness keeps the Exness connections' clients from run to run
	// (exness.go). Nil: each step makes its own.
	Exness *ExnessClients
	// TelegramMessages lists the messages a Telegram bot connection got,
	// newest first: of every chat, or of one (Telegram Messages).
	TelegramMessages func(connectionID uint32, chat string, limit int) ([]store.TelegramMessage, error)
	// WhatsAppSend sends text to a chat as a WhatsApp connection's account
	// and returns the message's id (WhatsApp Send).
	WhatsAppSend func(ctx context.Context, connectionID uint32, chat, text, file string) (string, error)
	// Storage looks up a storage by id, with its absolute path: a step's
	// Storage setting.
	Storage func(id uint32) (store.Storage, error)
	// Knowledge looks up a knowledge by id, with its storage: a Knowledge
	// Base step's Knowledge setting.
	Knowledge func(id uint32) (store.Knowledge, error)
	// DataDir is the tower's data folder, absolute, with /: where File
	// Path's relative names are when no storage is picked.
	DataDir string
	// Logged gets the lines each step logged, with their types, as the
	// step is recorded: for the Log Event steps of other workflows.
	Logged func(step *v1.Step, lines []string, levels []v1.LogLevel)
	// Live gets each line a step logs with call.log as it comes, long
	// before the step is recorded: a running run's lines (live.go).
	Live func(step *v1.Step, line string, level v1.LogLevel)
	// Ack acks a queued run's event now (the Ack step, queue.go); nil for a
	// run that was not queued.
	Ack func() error
	// ChatLink and SetChatLink read and keep the link of a Browser Chat
	// Session's chat on a site (browserchat.go).
	ChatLink    func(session, site string) (string, error)
	SetChatLink func(session, site, link string) error
	// Workflow is the id of the workflow the run is of: a Claude Chat
	// Session step's conversation is its own in that workflow.
	Workflow uint32
	// Run is the run's id; RunBatch counts its batch (store.RunBatch, the
	// Queue Progress step).
	Run      uint32
	RunBatch func(workflow, run uint32) (done, waiting int, err error)
	// ChatSend keeps a Tower Chat Send's text in the chat of the Chat page
	// that chat names, its id or its name, as this run's (towerchat.go).
	ChatSend func(chat, text string, markdown bool) (chatMessage, error)
	// TelegramTalk opens a conversation of a Telegram Form step (step, in
	// run run) with user in chat of bot connection conn: their messages and
	// taps come to it until it is closed (telegramform.go). TelegramCommands
	// are the commands of the active Telegram Command steps on a bot.
	TelegramTalk     func(conn uint32, chat, user int64, run uint32, step string) (*tgConv, error)
	TelegramCommands func(conn uint32) []string
	// OpenAIReply answers the OpenAI API request this run is for (OpenAI
	// Reply; openai.go), with text or tool calls: a note to log when the
	// answer is not sent (a second one, or a request no longer waiting), an
	// error when no request started the run.
	OpenAIReply func(answer bridge.Answer) (note string, err error)
	// FindWorkflow looks up a workflow by name, and RunWorkflow runs it
	// from its trigger, Manual first, with data, waits for the run and
	// records it (Workflow Tool).
	FindWorkflow func(name string) (store.Workflow, error)
	RunWorkflow  func(ctx context.Context, id uint32, data []byte) (store.Run, error)
	// ServeTools makes tools reachable by a claude command it starts, over
	// MCP (Claude Ask (CLI)'s Tools; toolserver.go): the --mcp-config to
	// give claude, and done to call once claude has ended.
	ServeTools func(c *call, tools *shellTools) (config string, done func(), err error)
}

// Execute runs a graph from its trigger step trigger, as if the trigger got
// data, and returns what each step did, in order. The trigger fires its
// event outputs; a step runs when an event link from a fired output reaches
// it, then fires its own. A data input takes the value of the output linked
// to it: from a step that already ran, from a pure step run then, or, for an
// unlinked field input, the value typed in the step. The first step that
// fails ends the run with its error, unless its Failed output is linked: then
// that fires, with the error as its Error output, and the run goes on. A
// step's In Progress output fires as it starts: what it links to runs first.
// Steps reach connections through env.
func Execute(ctx context.Context, g *v1.Graph, trigger string, data []byte, env Env) ([]*v1.StepRun, error) {
	x := newExecution(ctx, g, env)
	defer x.removeTemp()
	st := x.steps[trigger]
	if st == nil {
		return nil, fmt.Errorf("%w: no step %s", ErrBadStart, trigger)
	}
	k := byKind[st.GetKind()]
	if k == nil || k.trigger == nil {
		return nil, fmt.Errorf("%w: step %s is not a trigger", ErrBadStart, trigger)
	}
	start := time.Now()
	outputs, fired, err := k.trigger(st, data)
	x.record(st, &call{outputs: outputs, fired: fired}, start, err)
	if err != nil {
		return x.runs, fmt.Errorf("%s: %w", k.Title, err)
	}
	x.values[trigger] = outputs
	return x.runs, x.drain(x.next(trigger, fired))
}

// drain runs the steps in queue, and those their fired outputs link to, until
// none is left or one fails.
func (x *execution) drain(queue []hop) error {
	for len(queue) > 0 {
		h := queue[0]
		queue = queue[1:]
		if x.budget--; x.budget < 0 {
			return fmt.Errorf("the run went past %d steps: do the links make a loop?", MaxSteps)
		}
		if err := x.ctx.Err(); err != nil {
			return err
		}
		fired, err := x.call(h.step, h.via)
		if err != nil {
			return err
		}
		queue = append(queue, x.next(h.step, fired)...)
	}
	return nil
}

// hop is a step an event link reaches, and the event input it reaches.
type hop struct{ step, via string }

type execution struct {
	ctx    context.Context
	env    Env
	steps  map[string]*v1.Step
	in     map[string]map[string]*v1.Link   // target step, input socket: the link into it
	ins    map[string]map[string][]*v1.Link // the same, every link: a tool input takes several
	out    map[string]map[string][]*v1.Link // source step, output socket: the links from it
	values map[string]map[string]proto.Message
	busy   map[string]bool // pure steps being run, against a loop of data links
	runs   []*v1.StepRun
	budget int
	// failed is the error of the last step whose Failed output fired, for
	// Fail Run.
	failed error
	// memo is what each step keeps from one of its runs to the next in
	// this run (call.memo), by step id: a Telegram Form's answers, when a
	// refusal brings the run back to it.
	memo map[string]map[string]any
	// temp is the run's own folder (call.tempDir), made when a step asks
	// for it and removed when the run ends; "" until then.
	temp string
}

func newExecution(ctx context.Context, g *v1.Graph, env Env) *execution {
	x := &execution{
		ctx:    ctx,
		env:    env,
		steps:  make(map[string]*v1.Step),
		in:     make(map[string]map[string]*v1.Link),
		ins:    make(map[string]map[string][]*v1.Link),
		out:    make(map[string]map[string][]*v1.Link),
		values: make(map[string]map[string]proto.Message),
		busy:   make(map[string]bool),
		budget: MaxSteps,
		memo:   make(map[string]map[string]any),
	}
	for _, st := range g.GetSteps() {
		x.steps[st.GetId()] = st
	}
	for _, l := range g.GetLinks() {
		if x.in[l.GetTarget()] == nil {
			x.in[l.GetTarget()] = make(map[string]*v1.Link)
		}
		x.in[l.GetTarget()][l.GetTargetSocket()] = l
		if x.ins[l.GetTarget()] == nil {
			x.ins[l.GetTarget()] = make(map[string][]*v1.Link)
		}
		x.ins[l.GetTarget()][l.GetTargetSocket()] = append(x.ins[l.GetTarget()][l.GetTargetSocket()], l)
		if x.out[l.GetSource()] == nil {
			x.out[l.GetSource()] = make(map[string][]*v1.Link)
		}
		x.out[l.GetSource()][l.GetSourceSocket()] = append(x.out[l.GetSource()][l.GetSourceSocket()], l)
	}
	return x
}

// next lists the steps the fired outputs of step id link to, each with the
// input the link reaches.
func (x *execution) next(id string, fired []string) []hop {
	var hops []hop
	for _, socket := range fired {
		for _, l := range x.out[id][socket] {
			if x.steps[l.GetTarget()] != nil {
				hops = append(hops, hop{l.GetTarget(), l.GetTargetSocket()})
			}
		}
	}
	return hops
}

// tempDir is the run's own folder, made on first use in the data folder's
// tmp (the system's when the run has none) and removed when the run ends:
// for files a step gets that only the run needs, such as a Telegram Form's
// photos.
func (x *execution) tempDir() (string, error) {
	if x.temp != "" {
		return x.temp, nil
	}
	parent := os.TempDir()
	if x.env.DataDir != "" {
		parent = filepath.Join(filepath.FromSlash(x.env.DataDir), runTempDir)
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, fmt.Sprintf("run-%d-", x.env.Run))
	if err != nil {
		return "", err
	}
	x.temp = dir
	return dir, nil
}

// runTempDir is where in the data folder runs have their own folders.
const runTempDir = "tmp"

func (x *execution) removeTemp() {
	if x.temp != "" {
		_ = os.RemoveAll(x.temp)
	}
}

// call runs a step, reached by its event input via ("" for a pure step run
// for its outputs), and returns the event outputs it fired. A linked In
// Progress output fires first: the steps it links to run, to the end of
// their branch, before the step does. A step that fails with its Failed
// output linked fires Failed, with Error the error, and is recorded with its
// error; one without ends the run. A step that runs again in the run (a
// link back to it) has its new outputs read afresh by the pure steps.
func (x *execution) call(id, via string) ([]string, error) {
	st := x.steps[id]
	k := byKind[st.GetKind()]
	if k == nil {
		return nil, fmt.Errorf("step %s: unknown kind %q", id, st.GetKind())
	}
	progress := k.output(InProgress, Event) >= 0 && len(x.out[id][InProgress]) > 0
	if progress {
		if err := x.drain(x.next(id, []string{InProgress})); err != nil {
			return nil, err
		}
	}
	c := &call{ctx: x.ctx, env: x.env, step: st, inputs: make(map[string]proto.Message), outputs: make(map[string]proto.Message), failed: x.failed, via: via}
	if x.memo[id] == nil {
		x.memo[id] = make(map[string]any)
	}
	c.memo = x.memo[id]
	c.tempDir = x.tempDir
	c.linked = func(output string) bool { return len(x.out[id][output]) > 0 }
	c.inLinked = func(input string) bool { return x.in[id][input] != nil }
	c.back = func(input string) (proto.Message, error) {
		l := x.in[id][input]
		if l == nil {
			return nil, nil
		}
		if _, ran := x.values[l.GetSource()]; !ran {
			name := x.steps[l.GetSource()].GetKind()
			if k := byKind[name]; k != nil {
				name = k.Title
			}
			return nil, fmt.Errorf("input %s comes from %s, which did not run in this item's branch", input, name)
		}
		return x.values[l.GetSource()][l.GetSourceSocket()], nil
	}
	// A loop's outputs, and the error of a step in its branch, which ends
	// the run as it would anywhere else: it is not this step's.
	var looped []string
	var branchErr error
	c.each = func(output string) error {
		if !slices.Contains(looped, output) {
			looped = append(looped, output)
		}
		x.values[id] = c.outputs
		x.forget(id)
		// What comes back is this item's, or nothing.
		for _, input := range k.back {
			if l := x.in[id][input]; l != nil {
				delete(x.values, l.GetSource())
			}
		}
		if err := x.drain(x.next(id, []string{output})); err != nil {
			branchErr = err
			return err
		}
		return nil
	}
	start := time.Now()
	err := x.run(k, st, c)
	var r *v1.StepRun
	switch {
	case branchErr != nil:
		r = x.record(st, c, start, nil)
		r.Fired = append(slices.Clone(looped), r.Fired...)
		return nil, branchErr
	case err == nil:
		r = x.record(st, c, start, nil)
	case k.output(Failed, Event) >= 0 && len(x.out[id][Failed]) > 0:
		c.fired, c.outputs = []string{Failed}, map[string]proto.Message{ErrorOutput: stringValue(err.Error())}
		x.failed = fmt.Errorf("%s: %w", k.Title, err)
		r = x.record(st, c, start, err)
		r.Fired = c.fired
	default:
		x.record(st, c, start, err)
		return nil, fmt.Errorf("%s: %w", k.Title, err)
	}
	// Shown as fired; their steps already ran.
	r.Fired = append(slices.Clone(looped), r.Fired...)
	if progress {
		r.Fired = append([]string{InProgress}, r.Fired...)
	}
	if _, again := x.values[id]; again {
		x.forget(id)
	}
	x.values[id] = c.outputs
	return c.fired, nil
}

// forget drops the values of the pure steps that read, through data links,
// from step id, and of those that read from them, so that each item of a
// loop works them out again from its own outputs.
func (x *execution) forget(id string) {
	for target, ins := range x.in {
		for _, l := range ins {
			if l.GetSource() != id {
				continue
			}
			k := byKind[x.steps[target].GetKind()]
			if _, ran := x.values[target]; ran && k != nil && k.pure() {
				delete(x.values, target)
				x.forget(target)
			}
		}
	}
}

// run gets a step's data inputs into c and runs it.
func (x *execution) run(k *kind, st *v1.Step, c *call) error {
	if k.run == nil {
		return errors.New("this kind of step cannot run yet")
	}
	for _, s := range k.stepInputs(st) {
		if s.Type == Event || slices.Contains(k.back, s.Name) {
			continue
		}
		if s.Type == Tool {
			v, err := x.tools(st, s)
			if err != nil {
				return err
			}
			c.inputs[s.Name] = v
			continue
		}
		v, err := x.input(st, s)
		if err != nil {
			return err
		}
		if v != nil {
			c.inputs[s.Name] = v
		}
	}
	return k.run(c)
}

// input is the value of one data input of st, nil when nothing comes.
func (x *execution) input(st *v1.Step, s *v1.Socket) (proto.Message, error) {
	l := x.in[st.GetId()][s.Name]
	if l == nil {
		if s.Field {
			return stringValue(st.GetValues()[s.Name]), nil
		}
		return nil, nil
	}
	return x.from(l, s)
}

// tools is a tool input's value: the tool of each step linked to it (the
// user, 2026-10-29: the tools connected to an AI step are the ones it may
// use), as a list, in the order of the links.
func (x *execution) tools(st *v1.Step, s *v1.Socket) (proto.Message, error) {
	list := &structpb.ListValue{}
	for _, l := range x.ins[st.GetId()][s.Name] {
		v, err := x.from(l, s)
		if err != nil {
			return nil, err
		}
		if tool, ok := v.(*structpb.Value); ok {
			list.Values = append(list.Values, tool)
		}
	}
	return structpb.NewListValue(list), nil
}

// from is the value link l brings to input s, with its step run first when
// it is a pure one that has not run.
func (x *execution) from(l *v1.Link, s *v1.Socket) (proto.Message, error) {
	src := x.steps[l.GetSource()]
	if src == nil {
		return nil, nil
	}
	if _, ran := x.values[src.GetId()]; !ran {
		k := byKind[src.GetKind()]
		if k == nil || !k.pure() {
			name := src.GetKind()
			if k != nil {
				name = k.Title
			}
			return nil, fmt.Errorf("input %s comes from %s, which has not run before this step", s.Name, name)
		}
		if x.busy[src.GetId()] {
			return nil, fmt.Errorf("input %s: the data links make a loop", s.Name)
		}
		x.busy[src.GetId()] = true
		_, err := x.call(src.GetId(), "")
		delete(x.busy, src.GetId())
		if err != nil {
			return nil, err
		}
	}
	return x.values[src.GetId()][l.GetSourceSocket()], nil
}

// record adds what a step did to the run, a failed one without the outputs
// it fired, and returns it.
func (x *execution) record(st *v1.Step, c *call, start time.Time, err error) *v1.StepRun {
	if c.dropped > 0 {
		c.logs = append([]string{fmt.Sprintf("(%d earlier lines left out)", c.dropped)}, c.logs...)
		c.levels = append([]v1.LogLevel{v1.LogLevel_LOG_LEVEL_UNSPECIFIED}, c.levels...)
	}
	r := &v1.StepRun{
		StepId:    st.GetId(),
		Kind:      st.GetKind(),
		Fired:     c.fired,
		Logs:      c.logs,
		LogLevels: c.levels,
		Duration:  durationpb.New(time.Since(start)),
	}
	if err != nil {
		r.Error = err.Error()
		r.Fired = nil
	}
	for name, v := range c.outputs {
		a, aerr := anypb.New(v)
		if aerr != nil {
			continue
		}
		if r.Outputs == nil {
			r.Outputs = make(map[string]*anypb.Any)
		}
		r.Outputs[name] = a
	}
	x.runs = append(x.runs, r)
	if x.env.Logged != nil && len(c.logs) > 0 {
		x.env.Logged(st, c.logs, c.levels)
	}
	return r
}
