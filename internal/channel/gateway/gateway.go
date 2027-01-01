// Package gateway is a channel adapter for a chat service whose bot receives
// over a websocket gateway and sends through an HTTP API. It receives messages
// from private conversations and from the service's group channels and threads,
// hands each to the layer with the service's own sender id and, for a group
// channel or a thread, the conversation's id, and sends pao's output to the
// conversations the layer names. Which conversations are served is the layer's to
// say (ADR-0058).
//
// The service is spoken to through a maintained client library. Both endpoints
// are configuration, the library's own logging and error text are never passed
// on, and the credential never appears in a log line or an error.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	model "github.com/disgoorg/disgo/discord"
	gw "github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Defaults and bounds for the options.
const (
	// DefaultMessageLimit is the longest message the service takes from a bot,
	// in UTF-16 code units, and the most the option may say.
	DefaultMessageLimit = 2000
	minMessageLimit     = 100
	maxResponse         = 4 << 20
	requestTimeout      = 20 * time.Second
	// retryOpen is how long Run waits before opening the gateway again after
	// the service closed it for good, such as for a refused credential.
	retryOpen = time.Minute
)

// intents are the events the gateway is asked for: messages in group channels
// and in private conversations, and their text. The text of a group channel's
// messages is an intent the service makes a bot's owner turn on; without it the
// gateway is closed with a code that says so (see closeReason).
var intents = []gw.Intents{gw.IntentGuildMessageReactions, gw.IntentDirectMessageReactions, gw.IntentGuildMessages, gw.IntentDirectMessages, gw.IntentMessageContent}

// Adapter is the provider.
type Adapter struct {
	name     string
	channels []string
	token    string
	h        adapter.Handler
	limit    int
	api      rest.Rest
	files    *http.Client // reads attachments, which the service serves without the credential
	gate     gw.Gateway
	// openRetry is how long Run waits before opening again; retryOpen but in tests.
	openRetry time.Duration

	mu       sync.Mutex
	self     snowflake.ID            // the bot's own user id, from the gateway's ready event; 0 before it
	last     map[string]core.Target  // the agent or tag each sender last addressed, by conversation and sender
	private  map[string]snowflake.ID // each person's private conversation, by their sender id
	channel  map[string]bool         // ids known to be group channels or threads, not people
	runCtx   context.Context         // the context Run was given, nil before Run
	shown    map[string][]shown      // the copies with buttons, by pao message id
	refs     map[string]string       // attachments' addresses, by the reference handed to the layer
	refOrder []string                // the keys of refs, oldest first
	nextRef  uint64
	order    []string   // the keys of shown, oldest first
	shutdown chan error // the gateway closed for good, with why
}

// New builds the adapter from its spec. The options are: api (required), the
// service's HTTP API base URL with its version; gateway (required), the
// gateway's websocket URL; and message_limit, the longest message sent, in
// characters.
func New(spec adapter.Spec, h adapter.Handler) (adapter.Adapter, error) {
	return newAdapter(spec, h)
}

// CheckOptions validates a provider's options as New does, without a credential
// and without the network.
func CheckOptions(o map[string]any) error {
	_, err := options(o)
	return err
}

// settings are the options, validated.
type settings struct {
	api, gateway string
	limit        int
}

func options(o map[string]any) (settings, error) {
	api, _ := o["api"].(string)
	if u, err := url.Parse(api); api == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return settings{}, errors.New(`option "api" is required: the service's http or https API URL`)
	}
	gate, _ := o["gateway"].(string)
	if u, err := url.Parse(gate); gate == "" || err != nil || (u.Scheme != "wss" && u.Scheme != "ws") || u.Host == "" || u.RawQuery != "" {
		return settings{}, errors.New(`option "gateway" is required: the service's ws or wss gateway URL, without a query`)
	}
	limit, err := intOption(o, "message_limit", DefaultMessageLimit)
	if err != nil {
		return settings{}, err
	}
	if limit < minMessageLimit || limit > DefaultMessageLimit {
		return settings{}, fmt.Errorf(`option "message_limit" must be %d to %d`, minMessageLimit, DefaultMessageLimit)
	}
	for k := range o {
		switch k {
		case "api", "gateway", "message_limit":
		default:
			return settings{}, fmt.Errorf("unknown option %q", k)
		}
	}
	return settings{api: strings.TrimSuffix(api, "/"), gateway: gate, limit: limit}, nil
}

func intOption(o map[string]any, key string, def int) (int, error) {
	v, ok := o[key]
	if !ok {
		return def, nil
	}
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case uint64:
		return int(n), nil
	case float64:
		if n == float64(int(n)) {
			return int(n), nil
		}
	}
	return 0, fmt.Errorf("option %q must be a whole number", key)
}

func newAdapter(spec adapter.Spec, h adapter.Handler) (*Adapter, error) {
	set, err := options(spec.Options)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(spec.Credential) == "" {
		return nil, errors.New("the provider has no credential")
	}
	a := &Adapter{
		name: spec.Name, channels: spec.Channels, token: spec.Credential, h: h, limit: set.limit,
		openRetry: retryOpen, last: map[string]core.Target{}, private: map[string]snowflake.ID{},
		channel: map[string]bool{}, shutdown: make(chan error, 1), shown: map[string][]shown{},
		refs: map[string]string{}, files: &http.Client{Timeout: fetchTimeout},
	}
	quiet := slog.New(&libraryLog{provider: spec.Name, token: spec.Credential})
	client := &http.Client{Timeout: requestTimeout, Transport: capped{next: http.DefaultTransport, max: maxResponse}}
	a.api = rest.New(rest.NewClient(spec.Credential,
		rest.WithURL(set.api), rest.WithHTTPClient(client), rest.WithLogger(quiet),
		rest.WithRateLimiterConfigOpts(rest.WithRateLimiterLogger(quiet)),
	))
	dialer := *websocket.DefaultDialer
	dialer.ReadBufferSize, dialer.WriteBufferSize = 1<<14, 1<<14
	a.gate = gw.New(spec.Credential, a.event, a.closed,
		gw.WithURL(set.gateway), gw.WithIntents(intents...), gw.WithLogger(quiet),
		gw.WithDialer(&dialer), gw.WithCompression(gw.CompressionNone),
	)
	return a, nil
}

// Channels are the channels the provider carries, each the layer's channel.
func (a *Adapter) Channels() []comm.Channel {
	out := make([]comm.Channel, 0, len(a.channels))
	for _, c := range a.channels {
		out = append(out, &Face{a: a, name: c})
	}
	return out
}

var (
	_ comm.NativeSender  = (*Face)(nil)
	_ comm.ActionChannel = (*Face)(nil)
	_ adapter.Fetcher    = (*Adapter)(nil)
	_ adapter.Announcer  = (*Adapter)(nil)
)

// Face is one channel the provider carries (ADR-0058 point 1): it sends the
// channel's messages through the provider's one connection.
type Face struct {
	a    *Adapter
	name string
}

// Name is the channel's name.
func (f *Face) Name() string { return f.name }

// DeliversPrivately says the channel sends each message only to the
// conversations the layer picks for it (comm.PrivateChannel).
func (f *Face) DeliversPrivately() {}

var _ comm.PrivateChannel = (*Face)(nil)

// Send hands a message to the conversations the layer names for the channel.
func (f *Face) Send(ctx context.Context, m core.Message) error {
	_, err := f.SendNative(ctx, m)
	return err
}

// SendNative is Send, returning the native id of the first piece sent to each
// conversation, so a reply to it can be found again.
func (f *Face) SendNative(ctx context.Context, m core.Message) ([]string, error) {
	return f.a.sendNative(ctx, f.name, m)
}

// CloseActions removes the buttons from every copy of message id the provider
// showed, on any of its channels; a second call for the same id does nothing.
func (f *Face) CloseActions(ctx context.Context, id, outcome string) error {
	return f.a.CloseActions(ctx, id, outcome)
}

// Announce sends text to one conversation, by the id the layer knows it by: a
// person's private conversation by their sender id, a group channel or a thread
// by its own id. The text is marked as pao's.
func (a *Adapter) Announce(ctx context.Context, conversation, text string) error {
	for _, p := range pieces(markdownless(core.FromPao(text)), a.limit) {
		if _, _, err := a.send(ctx, conversation, p, nil); err != nil {
			return err
		}
	}
	return nil
}

// Run keeps the gateway open until ctx is done. The library reconnects and
// resumes a dropped connection on its own; a close the service means for good,
// such as a refused credential or an intent not turned on, is logged with why
// and the gateway is opened again after a pause, so the node is not stopped by
// it and the operator sees it in the log.
func (a *Adapter) Run(ctx context.Context) error {
	a.mu.Lock()
	a.runCtx = ctx
	a.mu.Unlock()
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a.gate.Close(stop)
	}()
	for {
		// A close told while the gateway was failing to open, or about the
		// connection before this one, is not about the one opened now.
		select {
		case <-a.shutdown:
		default:
		}
		if err := a.gate.Open(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			slog.Error("channel gateway could not be opened", "provider", a.name, "error", a.closeReason(err))
		} else {
			select {
			case <-ctx.Done():
				return nil
			case err := <-a.shutdown:
				slog.Error("channel gateway was closed", "provider", a.name, "error", a.closeReason(err))
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(a.openRetry):
		}
	}
}

// closed is told when the gateway is closed and the library will not reconnect
// on its own. A close Run made itself, as it stops, is not news.
func (a *Adapter) closed(_ gw.Gateway, err error) {
	a.mu.Lock()
	ctx := a.runCtx
	a.mu.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return
	}
	select {
	case a.shutdown <- err:
	default:
	}
}

// closeReason is why the gateway was closed, in the adapter's words: for the
// codes an operator can act on, what to do.
func (a *Adapter) closeReason(err error) error {
	var ce *websocket.CloseError
	if errors.As(err, &ce) {
		switch ce.Code {
		case 4004:
			return errors.New("the service refused the credential")
		case 4013, 4014:
			return errors.New("the service refused the intents asked for: turn on the bot's message content intent in the service's settings")
		}
		return fmt.Errorf("closed by the service with code %d", ce.Code)
	}
	return a.describe(err)
}

// event acts on one gateway event. The library hands events over one at a
// time, in order, which keeps a sender's messages in order, as the sticky
// address depends on.
func (a *Adapter) event(_ gw.Gateway, _ gw.EventType, _ int, e gw.EventData) {
	switch ev := e.(type) {
	case gw.EventReady:
		a.mu.Lock()
		a.self = ev.User.ID
		a.mu.Unlock()
	case gw.EventMessageReactionAdd:
		a.reaction(ev.UserID, ev.ChannelID, ev.MessageID, ev.GuildID != nil, ev.Emoji, false)
	case gw.EventMessageReactionRemove:
		a.reaction(ev.UserID, ev.ChannelID, ev.MessageID, ev.GuildID != nil, ev.Emoji, true)
	case gw.EventMessageCreate:
		a.handle(a.context(), ev.Message)
	case gw.EventInteractionCreate:
		if ci, ok := ev.Interaction.(model.ComponentInteraction); ok {
			a.press(a.context(), ci)
		}
	}
}

// context is the context Run was given, or the background before Run.
func (a *Adapter) context() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.runCtx == nil {
		return context.Background()
	}
	return a.runCtx
}

const usage = "address an agent: /pao agent <name> <message>, or see /pao help."

// handle acts on one message. A message a person wrote is considered, from a
// private conversation or a group channel alike; the layer decides whether its
// conversation is served. The service's own notices (someone joined, a message
// was pinned, a thread was started) are not messages to a bot, and nor is the
// bot's own message coming back to it. Another bot's message, or one posted
// through a webhook, is handed to the layer to be recorded and is never
// answered, so two bots cannot talk to each other through pao.
func (a *Adapter) handle(ctx context.Context, m model.Message) {
	if m.Type != model.MessageTypeDefault && m.Type != model.MessageTypeReply {
		return
	}
	a.mu.Lock()
	self := a.self
	a.mu.Unlock()
	if m.Author.ID == 0 || m.Author.ID == self {
		return
	}
	group := m.GuildID != nil
	conv := m.ChannelID.String()
	sender := m.Author.ID.String()
	a.mu.Lock()
	if group {
		a.channel[conv] = true
	} else {
		a.private[sender] = m.ChannelID
	}
	a.mu.Unlock()

	if m.Content == "" && len(m.Attachments) == 0 && len(m.StickerItems) == 0 {
		return
	}
	in := comm.ChannelInbound{
		Provider: a.name, Sender: sender, SenderName: nameOf(m.Author),
		Native: native(m.ChannelID, m.ID), Raw: truncate(m.Content, 4096),
	}
	if group {
		in.Group, in.Conversation = true, conv
	}
	replied := false
	if r := m.MessageReference; r != nil && r.Type == model.MessageReferenceTypeDefault && r.MessageID != nil {
		ch := m.ChannelID
		if r.ChannelID != nil {
			ch = *r.ChannelID
		}
		in.ReplyNative, replied = native(ch, *r.MessageID), true
	}
	automated := m.Author.Bot || m.Author.System || m.WebhookID != nil

	if len(m.Attachments) > 0 || len(m.StickerItems) > 0 {
		a.media(ctx, m, conv, sender, automated, in)
		return
	}
	claim, isClaim := cutCommand(m.Content, "/claim")
	switch rest, isRegister := cutCommand(m.Content, "/register"); {
	case isClaim && !automated:
		// A claim is made in the conversation it claims, a server's channel
		// included (ADR-0083). Its token is never kept, even in the record.
		in.Claim, in.Text, in.Raw = true, strings.TrimSpace(claim), ""
	case isRegister && !automated:
		in.Registration, in.Text = true, strings.TrimSpace(rest)
		if group {
			// A secret said in a group is never kept or tried, even in the record
			// of a denial (ADR-0028 point 3).
			in.Text, in.Raw = "", ""
		}
	default:
		// A /pao command names its own target, or none; the layer reads it. Any
		// other text goes where the sender last addressed here, unless it answers
		// a message.
		in.Text = m.Content
		if !replied {
			a.mu.Lock()
			in.Target = a.last[lastKey(conv, sender)]
			a.mu.Unlock()
		}
	}
	a.deliver(ctx, conv, sender, automated, in)
}

// deliver hands an inbound to the layer and answers as the layer says, in the
// conversation it came from. An automated sender is never answered.
func (a *Adapter) deliver(ctx context.Context, conv, sender string, automated bool, in comm.ChannelInbound) {
	res, err := a.h.ReceiveFromChannel(ctx, in)
	if errors.Is(err, comm.ErrRecord) {
		slog.Error("channel could not record a rejected inbound", "provider", a.name, "error", err)
		return
	}
	if automated {
		return
	}
	reply := conv
	if !in.Group {
		reply = sender
	}
	switch {
	case errors.Is(err, core.ErrNoTarget):
		a.reply(ctx, reply, usage)
	case err != nil:
		a.reply(ctx, reply, truncate(err.Error(), 400))
	default:
		if res.Addressed != nil && res.Delivery != nil {
			a.mu.Lock()
			a.last[lastKey(conv, sender)] = *res.Addressed
			a.mu.Unlock()
		}
		switch {
		case res.File != nil:
			a.deliverFile(ctx, reply, sender, in.Group, res)
		case res.Private:
			a.deliverPrivate(ctx, reply, sender, in.Group, res.Reply)
		case res.Reply != "":
			a.reply(ctx, reply, res.Reply)
		}
	}
}

// deliverFile sends a command's file to the sender alone (ADR-0052 point 1): in
// their private conversation with the bot, also when the command was written in
// a group channel. Nothing is said in a group channel but a failure, which
// names no file.
func (a *Adapter) deliverFile(ctx context.Context, reply, sender string, group bool, res comm.ChannelResult) {
	to := reply
	if group {
		to = sender
	}
	if err := a.sendFile(ctx, to, res.File, res.Reply); err != nil {
		slog.Warn("channel could not send a file", "provider", a.name, "error", err)
		if group {
			a.reply(ctx, reply, fileNotSentPrivately)
			return
		}
		a.reply(ctx, reply, "the file could not be sent: "+err.Error())
	}
}

// deliverPrivate sends a reply meant for the sender alone (ADR-0101) to their
// private conversation with the bot, also when it was asked for in a group
// channel. Nothing is said in a group channel but a failure, which carries none
// of the reply.
func (a *Adapter) deliverPrivate(ctx context.Context, reply, sender string, group bool, text string) {
	to := reply
	if group {
		to = sender
	}
	if err := a.Announce(ctx, to, text); err != nil {
		slog.Warn("channel could not send a private reply", "provider", a.name, "error", err)
		a.reply(ctx, reply, replyNotSentPrivately)
	}
}

const replyNotSentPrivately = "the answer could not be sent to you privately; write to the bot privately and ask again."

func (a *Adapter) reply(ctx context.Context, conversation, text string) {
	if err := a.Announce(ctx, conversation, text); err != nil {
		slog.Warn("channel could not reply", "provider", a.name, "error", err)
	}
}

// media hands the layer what a message carries other than text: each
// attachment as its own inbound, by its kind, with the message's text as the
// first one's caption, or a sticker, which carries nothing pao can take. Never
// its content: the layer decides whether it is admitted before anything is
// fetched (ADR-0045 point 5). A caption is never read as a command or a
// registration.
func (a *Adapter) media(ctx context.Context, m model.Message, conv, sender string, automated bool, in comm.ChannelInbound) {
	if len(m.Attachments) == 0 {
		in.Media, in.Text = "sticker", m.Content
		in.Raw = truncate("[sticker] "+m.Content, 4096)
		a.deliver(ctx, conv, sender, automated, in)
		return
	}
	for i, at := range m.Attachments {
		one := in
		one.Media = kindOf(m, at)
		if i == 0 {
			one.Text = m.Content
		}
		one.Attachment, one.Size, one.Seconds = a.attachmentOf(at)
		one.Raw = truncate("["+one.Media+"] "+one.Text, 4096)
		a.deliver(ctx, conv, sender, automated, one)
	}
}

// cutCommand reports whether text is the command, alone or followed by a space
// and more, and returns the rest.
func cutCommand(text, cmd string) (string, bool) {
	head, tail, _ := strings.Cut(text, " ")
	if head == cmd {
		return tail, true
	}
	return "", false
}

// nameOf is the name the service shows for a person: their display name and
// their handle. It is for the operator to read in the record of a rejection,
// and decides nothing.
func nameOf(u model.User) string {
	name := ""
	if u.GlobalName != nil {
		name = *u.GlobalName
	}
	if u.Username != "" {
		name = strings.TrimSpace(name + " @" + u.Username)
	}
	return truncate(name, 128)
}

// native is the service's id for a message as pao keeps it: the conversation's
// id and the message's, since acting on a message names both (ADR-0021 point 3).
func native(channel, msg snowflake.ID) string {
	return channel.String() + ":" + msg.String()
}

// lastKey is where a sender's last address is kept: per sender and per
// conversation, so an address made in a group channel does not steer what the
// same person types privately (ADR-0028 point 4).
func lastKey(conversation, sender string) string {
	return conversation + "\x00" + sender
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// sendNative sends a channel's message to the conversations the layer names for
// it, returning the native id of the first piece sent to each. The message's
// actions are buttons under its last piece (ADR-0027 point 2).
func (a *Adapter) sendNative(ctx context.Context, channel string, m core.Message) ([]string, error) {
	var natives []string
	var errs []error
	keys := buttons(m.Actions)
	for _, to := range a.h.Destinations(channel, m) {
		ps := pieces(a.compose(channel, m, to), a.limit)
		for i, p := range ps {
			var under []model.LayoutComponent
			if i == len(ps)-1 {
				under = keys
			}
			ch, id, err := a.send(ctx, to, p, under)
			if err != nil {
				errs = append(errs, err)
				break
			}
			if i == 0 {
				natives = append(natives, native(ch, id))
			}
			if under != nil {
				a.remember(m.ID, shown{channel: ch, id: id, piece: p})
			}
		}
	}
	return natives, errors.Join(errs...)
}

// line is the text a message is shown as in a conversation: its sender's name
// before it, except for that conversation's default agent, which speaks as the
// channel's own voice (ADR-0023 point 5, ADR-0038 point 5).
func (a *Adapter) line(channel string, m core.Message, conversation string) string {
	if agent, ok := a.h.DefaultAgentIn(channel, conversation); ok && agent == m.Sender && m.Label == "" {
		return m.Text
	}
	return m.Shown()
}

// noMentions is sent with every message: nothing pao sends pings anyone, so an
// agent's words cannot reach a person or a role by naming them.
var noMentions = &model.AllowedMentions{Parse: []model.AllowedMentionType{}}

// send posts one piece to a conversation and returns where it went and the
// service's id for it. If the service refuses the formatted text as a bad
// request, the same words are sent again as plain text, so a message is never
// lost to its formatting (ADR-0050). Buttons, when there are any, go under it.
func (a *Adapter) send(ctx context.Context, conversation string, p piece, under []model.LayoutComponent) (snowflake.ID, snowflake.ID, error) {
	ch, err := a.resolve(ctx, conversation)
	if err != nil {
		return 0, 0, err
	}
	post := func(text string) (*model.Message, error) {
		return a.api.CreateMessage(ch, model.MessageCreate{
			Content: text, AllowedMentions: noMentions, Flags: model.MessageFlagSuppressEmbeds, Components: under,
		}, rest.WithCtx(ctx))
	}
	m, err := post(p.text)
	if err != nil && p.text != p.plain && status(err) == http.StatusBadRequest {
		slog.Warn("channel's formatting was refused, sending the message as plain text", "provider", a.name, "error", a.describe(err))
		m, err = post(p.plain)
	}
	if err != nil {
		return 0, 0, a.describe(err)
	}
	return ch, m.ID, nil
}

// resolve finds the service's conversation for a destination the layer named.
// A person is named by their sender id, and a group channel or a thread by its
// own id; the service's ids never name two things, so the two cannot be
// mistaken for each other. A person's private conversation is opened once and
// remembered. A topic, named as its group's and its own, is its thread. An id
// not yet known to be a channel is first tried as a person;
// the service refuses that for a channel's id, and the id is then a channel.
func (a *Adapter) resolve(ctx context.Context, conversation string) (snowflake.ID, error) {
	thread := false
	if _, topic, ok := comm.SplitTopic(conversation); ok {
		conversation, thread = topic, true
	}
	id, err := snowflake.Parse(conversation)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("destination %q is not a conversation id", conversation)
	}
	if thread {
		return id, nil // a topic is a thread, which is a channel of its own
	}
	a.mu.Lock()
	dm, isPerson := a.private[conversation]
	isChannel := a.channel[conversation]
	a.mu.Unlock()
	switch {
	case isPerson:
		return dm, nil
	case isChannel:
		return id, nil
	}
	ch, err := a.api.CreateDMChannel(id, rest.WithCtx(ctx))
	if err == nil {
		a.mu.Lock()
		a.private[conversation] = ch.ID()
		a.mu.Unlock()
		return ch.ID(), nil
	}
	if s := status(err); s != http.StatusBadRequest && s != http.StatusNotFound {
		return 0, a.describe(err)
	}
	a.mu.Lock()
	a.channel[conversation] = true
	a.mu.Unlock()
	return id, nil
}

// status is the HTTP status of a refusal from the service, or 0.
func status(err error) int {
	var re *rest.Error
	if errors.As(err, &re) && re.Response != nil {
		return re.Response.StatusCode
	}
	return 0
}

// describe turns an error from the client library into the adapter's own words:
// the kind of failure and what the service said about it, never the library's
// text, the request or the token.
func (a *Adapter) describe(err error) error {
	var (
		re *rest.Error
		ue *url.Error
	)
	var msg string
	switch {
	case errors.Is(err, errTooLarge):
		msg = "the service's answer was too large"
	case errors.As(err, &re):
		code := 0
		if re.Response != nil {
			code = re.Response.StatusCode
		}
		msg = fmt.Sprintf("refused with status %d", code)
		if re.Message != "" {
			msg += ": " + truncate(maskCredential(re.Message, a.token), 200)
		}
	case errors.As(err, &ue):
		msg = "transport: " + ue.Err.Error()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		msg = "cancelled"
	default:
		msg = "the service's answer could not be used"
	}
	return errors.New(maskCredential(msg, a.token))
}

// Mask before shortening a service response so a cut cannot expose a token prefix.
func maskCredential(msg, token string) string {
	if token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "***")
}

// errTooLarge is a response past maxResponse.
var errTooLarge = errors.New("response too large")

// capped bounds how much of a response body is read.
type capped struct {
	next http.RoundTripper
	max  int64
}

func (c capped) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = &cappedBody{ReadCloser: resp.Body, left: c.max}
	return resp, nil
}

type cappedBody struct {
	io.ReadCloser
	left int64
}

func (c *cappedBody) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, errTooLarge
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.ReadCloser.Read(p)
	c.left -= int64(n)
	return n, err
}

func (a *Adapter) reaction(user, ch, msg snowflake.ID, group bool, e model.PartialEmoji, remove bool) {
	if user == 0 || e.Name == nil || *e.Name == "" || e.ID != nil {
		return
	}
	a.mu.Lock()
	self := a.self
	a.mu.Unlock()
	if user == self {
		return
	}
	in := comm.ChannelInbound{Provider: a.name, Sender: user.String(), Native: native(ch, msg), Reaction: *e.Name, RemoveReaction: remove}
	if group {
		in.Group = true
		in.Conversation = ch.String()
	}
	_, _ = a.h.ReceiveFromChannel(a.context(), in)
}

func (f *Face) ReactNative(ctx context.Context, key, emoji string) error {
	ch, msg, _ := strings.Cut(key, ":")
	c, e1 := snowflake.Parse(ch)
	id, e2 := snowflake.Parse(msg)
	if e1 != nil || e2 != nil {
		return errors.New("invalid reaction target")
	}
	if err := f.a.api.AddReaction(c, id, emoji, rest.WithCtx(ctx)); err != nil {
		return errors.New("platform refused reaction")
	}
	return nil
}
