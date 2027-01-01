// Package bot is a channel adapter for a chat service that offers a bot HTTP API
// with long polling. It is the pilot adapter of ADR-0019: it receives messages from
// private and group conversations, hands each to the layer with the service's own
// sender id and, for a group, the conversation's id, and sends pao's output to the
// humans the layer names. Which groups are served is the layer's to say (ADR-0028). A message's actions are shown as
// buttons under it; a press comes back to the layer as the command the button
// carries, and the buttons are closed when the layer says the message is settled
// (ADR-0027).
//
// The API is spoken through a maintained client library. The endpoint, with the
// token's place in it, is configuration, and the library's own error text is never
// passed on: errors are described in the adapter's words, and the credential never
// appears in a log line or an error.
package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	api "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/adapter"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Defaults for the options.
const (
	DefaultPollTimeout  = 30 * time.Second
	DefaultMessageLimit = 4000
	maxPollTimeout      = 60 * time.Second
	minMessageLimit     = 100
	// maxMessageLimit is the longest message the service takes, in UTF-16 code
	// units.
	maxMessageLimit = 4096
	maxResponse     = 4 << 20
	// maxPayload is the most a button can carry, in bytes. An action whose
	// command is longer gets no button; it stays a typed command.
	maxPayload = 64
	// maxPressAnswer is the longest answer to a press, in characters.
	maxPressAnswer = 200
	// pressAnsweredPrivately is the answer to a press whose reply was sent to the
	// presser's private chat instead.
	pressAnsweredPrivately = "done: the answer is in your private chat with the bot"
	// maxShown is how many messages' buttons are kept for closing. Past it, the
	// oldest are forgotten, and a press on one decides nothing anyway.
	maxShown = 256
)

// The client library builds every request URL as <server>/bot<token>/<method>, so
// the endpoint template has to end that way; what comes before it is the server.
const endpointSuffix = "/bot{token}/{method}"

// Bot is the adapter.
type Bot struct {
	// name is the provider's name; channels are the channels it carries.
	name     string
	channels []string
	token    string
	h        adapter.Handler
	poll     time.Duration
	limit    int
	api      *api.Bot

	self int64 // the bot's own user id, read from its credential; 0 if unknown
	// fetchLimit is the largest file the service hands the bot, 0 where pao
	// does not know it.
	fetchLimit int64

	mu     sync.Mutex
	last   map[string]core.Target // the agent or tag each sender last addressed, by conversation and sender
	runCtx context.Context        // the context Run was given, nil before Run
	shown  map[string][]shown     // the copies with buttons, by pao message id
	order  []string               // the keys of shown, oldest first
}

// shown is one copy of a message that carries buttons: where it is, and its text,
// to show again with the outcome when it is closed.
type shown struct {
	chat int64
	id   int
	text string
	ents []models.MessageEntity
}

// New builds the adapter from its spec. The options are: endpoint (required), a URL
// template ending in /bot{token}/{method}; poll_timeout, in seconds; and
// message_limit, the longest message sent, in UTF-16 code units.
func New(spec adapter.Spec, h adapter.Handler) (adapter.Adapter, error) {
	return newBot(spec, h)
}

// CheckOptions validates a channel's options as New does, without a credential
// and without the network.
func CheckOptions(o map[string]any) error {
	_, err := options(o)
	return err
}

// settings are the options, validated.
type settings struct {
	server string
	poll   time.Duration
	limit  int
}

func options(o map[string]any) (settings, error) {
	ep, _ := o["endpoint"].(string)
	server, ok := strings.CutSuffix(ep, endpointSuffix)
	if !ok || strings.Contains(server, "{token}") || strings.Contains(server, "{method}") {
		return settings{}, errors.New(`option "endpoint" is required: a URL ending in ` + endpointSuffix)
	}
	if u, err := url.Parse(server); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return settings{}, errors.New(`option "endpoint" is not an http or https URL`)
	}
	poll, err := intOption(o, "poll_timeout", int(DefaultPollTimeout/time.Second))
	if err != nil {
		return settings{}, err
	}
	if poll < 0 || time.Duration(poll)*time.Second > maxPollTimeout {
		return settings{}, fmt.Errorf(`option "poll_timeout" must be 0 to %d seconds`, int(maxPollTimeout/time.Second))
	}
	limit, err := intOption(o, "message_limit", DefaultMessageLimit)
	if err != nil {
		return settings{}, err
	}
	if limit < minMessageLimit || limit > maxMessageLimit {
		return settings{}, fmt.Errorf(`option "message_limit" must be %d to %d`, minMessageLimit, maxMessageLimit)
	}
	for k := range o {
		switch k {
		case "endpoint", "poll_timeout", "message_limit":
		default:
			return settings{}, fmt.Errorf("unknown option %q", k)
		}
	}
	return settings{server: server, poll: time.Duration(poll) * time.Second, limit: limit}, nil
}

func newBot(spec adapter.Spec, h adapter.Handler) (*Bot, error) {
	set, err := options(spec.Options)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(spec.Credential) == "" {
		return nil, errors.New("the provider has no credential")
	}
	b := &Bot{
		name: spec.Name, channels: spec.Channels, token: spec.Credential, h: h,
		poll: set.poll, limit: set.limit, last: map[string]core.Target{},
		shown: map[string][]shown{}, self: selfID(spec.Credential),
		fetchLimit: fetchLimitOf(set.server),
	}
	client := &http.Client{
		Timeout:   b.poll + 15*time.Second,
		Transport: capped{next: http.DefaultTransport, max: maxResponse},
	}
	// One worker handling each update before taking the next keeps a sender's
	// messages in order, which the sticky address depends on. The library asks for
	// a long poll one second shorter than the timeout it is given.
	b.api, err = api.New(spec.Credential,
		api.WithServerURL(set.server),
		api.WithHTTPClient(b.poll+time.Second, client),
		api.WithSkipGetMe(),
		api.WithAllowedUpdates(api.AllowedUpdates{"message", "callback_query", "message_reaction"}),
		api.WithWorkers(1),
		api.WithNotAsyncHandlers(),
		api.WithUpdatesChannelCap(0),
		api.WithDefaultHandler(func(ctx context.Context, _ *api.Bot, u *models.Update) { b.handle(ctx, u) }),
		api.WithErrorsHandler(b.pollFailed),
	)
	if err != nil {
		return nil, b.describe(err)
	}
	return b, nil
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

// Channels are the channels the provider carries, each the layer's channel.
func (b *Bot) Channels() []comm.Channel {
	out := make([]comm.Channel, 0, len(b.channels))
	for _, c := range b.channels {
		out = append(out, b.For(c))
	}
	return out
}

// For is the provider's channel named channel: what it sends goes to the
// conversations the layer names for that channel.
func (b *Bot) For(channel string) *Face { return &Face{b: b, name: channel} }

// Announce sends text to one conversation, by the id the layer knows it by: a
// person's private conversation by their sender id, a group by its id, a topic
// by the group's and the topic's together. The text is marked as pao's.
func (b *Bot) Announce(ctx context.Context, conversation, text string) error {
	at, err := parseAddr(conversation)
	if err != nil {
		return err
	}
	_, err = b.send(ctx, at, piece{text: core.FromPao(text)}, nil)
	return err
}

// Face is one channel the provider carries (ADR-0058 point 1): it sends the
// channel's messages through the provider's one connection.
type Face struct {
	b    *Bot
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
	return f.b.sendNative(ctx, f.name, m)
}

// CloseActions removes the buttons from every copy of message id the provider
// showed, on any of its channels; a second call for the same id does nothing.
func (f *Face) CloseActions(ctx context.Context, id, outcome string) error {
	return f.b.CloseActions(ctx, id, outcome)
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

// describe turns an error from the client library into the adapter's own words: the
// kind of failure and what the service said about it, never the library's text,
// the request URL or the token.
func (b *Bot) describe(err error) error {
	var (
		many    *api.TooManyRequestsError
		migrate *api.MigrateError
		ue      *url.Error
	)
	var msg string
	switch {
	case errors.Is(err, errTooLarge):
		msg = "the service's answer was too large"
	case errors.As(err, &many):
		msg = fmt.Sprintf("rate limited, retry after %d seconds", many.RetryAfter)
	case errors.As(err, &migrate):
		msg = "bad request: the chat moved"
	case errors.As(err, &ue):
		msg = "transport: " + ue.Err.Error()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		msg = "cancelled"
	default:
		msg = "the service's answer could not be used"
		for _, k := range []error{api.ErrorUnauthorized, api.ErrorForbidden, api.ErrorNotFound, api.ErrorConflict, api.ErrorBadRequest} {
			if errors.Is(err, k) {
				msg = k.Error()
				if _, said, ok := strings.Cut(err.Error(), k.Error()+", "); ok {
					msg += ": " + truncate(maskCredential(said, b.token), 200)
				}
				break
			}
		}
	}
	return errors.New(maskCredential(msg, b.token))
}

// Mask before shortening a service response so a cut cannot expose a token prefix.
func maskCredential(msg, token string) string {
	if token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "***")
}

// pollFailed logs a failed poll. The library retries it with a growing pause, and
// honours a pause the service asks for. Nothing is logged once Run is stopping.
func (b *Bot) pollFailed(err error) {
	b.mu.Lock()
	ctx := b.runCtx
	b.mu.Unlock()
	if ctx != nil && ctx.Err() != nil {
		return
	}
	slog.Warn("channel poll failed", "provider", b.name, "error", b.describe(err))
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// nameOf is the name the service shows for a person: their first and last
// name, and their handle if they have one. It is for the operator to read in
// the record of a rejection, and decides nothing.
func nameOf(u *models.User) string {
	if u == nil {
		return ""
	}
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if u.Username != "" {
		name = strings.TrimSpace(name + " @" + u.Username)
	}
	return truncate(name, 128)
}

func native(chat int64, msg int) string {
	return strconv.FormatInt(chat, 10) + ":" + strconv.Itoa(msg)
}

// selfID reads the bot's own user id from its credential, which the service
// issues as "<id>:<secret>". It is 0 when the credential is not of that form.
func selfID(credential string) int64 {
	head, _, ok := strings.Cut(credential, ":")
	if !ok {
		return 0
	}
	id, err := strconv.ParseInt(head, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// lastKey is where a sender's last address is kept: per sender and per
// conversation, so an address made in a group does not steer what the same person
// types privately (ADR-0028 point 4), nor one made in a topic what they type in
// another (ADR-0038 point 12).
func lastKey(at addr, sender string) string {
	return at.String() + "\x00" + sender
}

// addr is where a message is sent: a chat, and within a group split into topics,
// a topic of it. A zero topic is the chat itself: a private chat, a group without
// topics, or the general topic of a group with them.
type addr struct {
	chat  int64
	topic int
}

// String is the conversation's id as the layer knows it: the chat's id, or for a
// topic the chat's and the topic's together (ADR-0038 point 9).
func (a addr) String() string {
	chat := strconv.FormatInt(a.chat, 10)
	if a.topic == 0 {
		return chat
	}
	return comm.TopicConversation(chat, strconv.Itoa(a.topic))
}

// parseAddr reads a conversation's id as the layer gives it.
func parseAddr(s string) (addr, error) {
	chat, topic := s, ""
	if g, t, ok := comm.SplitTopic(s); ok {
		chat, topic = g, t
	}
	c, err := strconv.ParseInt(chat, 10, 64)
	if err != nil {
		return addr{}, fmt.Errorf("destination %q is not a chat id", s)
	}
	a := addr{chat: c}
	if topic != "" {
		if a.topic, err = strconv.Atoi(topic); err != nil || a.topic <= 0 {
			return addr{}, fmt.Errorf("destination %q does not name a topic by its id", s)
		}
	}
	return a, nil
}

// addrOf is where a message was written. The service gives a message a thread id
// in other cases too, such as a reply inside a group without topics; only a
// message it marks as written in a topic is that topic's (ADR-0038 point 9).
func addrOf(m *models.Message) addr {
	a := addr{chat: m.Chat.ID}
	if m.Chat.Type != models.ChatTypePrivate && m.IsTopicMessage && m.MessageThreadID > 0 {
		a.topic = m.MessageThreadID
	}
	return a
}

// Run polls for updates until ctx is done, handling each before the next. An update
// is confirmed when the next poll is made, so a restart does not replay what was
// handled; the one being handled when the node died may not be replayed either.
func (b *Bot) Run(ctx context.Context) error {
	b.mu.Lock()
	b.runCtx = ctx
	b.mu.Unlock()
	b.api.Start(ctx)
	return nil
}

const usage = "address an agent: /pao agent <name> <message>, or see /pao help."

// handle acts on one update. A text from a person is considered, from a private
// conversation or a group alike; the layer decides whether a group is served. In
// a group, the service's reports that the conversation moved to a new id, and that
// someone joined it, go to the layer too, to be recorded. Anything else without a
// person or text is not a message to a bot.
func (b *Bot) handle(ctx context.Context, u *models.Update) {
	if u == nil {
		return
	}
	if r := u.MessageReaction; r != nil {
		b.reactions(ctx, r)
		return
	}
	if u.CallbackQuery != nil {
		b.press(ctx, u.CallbackQuery)
		return
	}
	m := u.Message
	if m == nil {
		return
	}
	group := m.Chat.Type != models.ChatTypePrivate
	if group && b.notice(ctx, m) {
		return
	}
	if m.From == nil || m.From.IsBot || m.From.ID == 0 {
		return
	}
	media := mediaOf(m)
	if m.Text == "" && media == "" {
		return
	}
	sender := strconv.FormatInt(m.From.ID, 10)
	at := addrOf(m)
	in := comm.ChannelInbound{Provider: b.name, Sender: sender, SenderName: nameOf(m.From), Native: native(m.Chat.ID, m.ID), Raw: truncate(m.Text, 4096)}
	if group {
		in.Group, in.Conversation = true, at.String()
	}
	if m.ReplyToMessage != nil {
		in.ReplyNative = native(m.Chat.ID, m.ReplyToMessage.ID)
	}

	if media != "" {
		// What it is, and its caption, but never its content: the layer decides
		// whether it is admitted before anything is done with it (ADR-0045
		// point 5). A caption is never read as a command or a registration.
		in.Media, in.Text = media, m.Caption
		in.Attachment, in.Size, in.Seconds = attachmentAndLength(m)
		in.Raw = truncate("["+media+"] "+m.Caption, 4096)
		b.deliver(ctx, at, group, m.From.ID, sender, in)
		return
	}

	if rest, ok := cutCommand(m.Text, "/claim"); ok {
		// A claim is made in the conversation it claims, a group's included
		// (ADR-0083). Its token is never kept, even in the record.
		in.Claim, in.Text, in.Raw = true, strings.TrimSpace(rest), ""
	} else if rest, ok := cutCommand(m.Text, "/register"); ok {
		in.Registration, in.Text = true, strings.TrimSpace(rest)
		if group {
			// A secret said in a group is never kept or tried, even in the record
			// of a denial (ADR-0028 point 3).
			in.Text, in.Raw = "", ""
		}
	} else {
		// A /pao command names its own target, or none; the layer reads it. Any other
		// text goes where the sender last addressed here, unless it answers a message.
		in.Text = m.Text
		if m.ReplyToMessage == nil {
			b.mu.Lock()
			in.Target = b.last[lastKey(at, sender)]
			b.mu.Unlock()
		}
	}
	b.deliver(ctx, at, group, m.From.ID, sender, in)
}

// deliver hands an inbound to the layer and answers as the layer says.
func (b *Bot) deliver(ctx context.Context, at addr, group bool, from int64, sender string, in comm.ChannelInbound) {
	res, err := b.h.ReceiveFromChannel(ctx, in)
	switch {
	case errors.Is(err, comm.ErrRecord):
		slog.Error("channel could not record a rejected inbound", "provider", b.name, "error", err)
	case errors.Is(err, core.ErrNoTarget):
		b.reply(ctx, at, usage)
	case err != nil:
		b.reply(ctx, at, truncate(err.Error(), 400))
	default:
		if res.Addressed != nil && res.Delivery != nil {
			b.mu.Lock()
			b.last[lastKey(at, sender)] = *res.Addressed
			b.mu.Unlock()
		}
		if res.File != nil {
			b.deliverFile(ctx, at, group, from, res)
			return
		}
		if res.Private {
			b.deliverPrivate(ctx, at, group, from, res.Reply)
			return
		}
		if res.Reply != "" {
			b.reply(ctx, at, res.Reply)
		}
	}
}

// deliverFile sends a command's file to the sender alone (ADR-0052 point 1): in
// their private chat with the bot, also when the command was typed in a group.
// Nothing is said in a group but a failure, which names no file.
func (b *Bot) deliverFile(ctx context.Context, at addr, group bool, from int64, res comm.ChannelResult) {
	to := at
	if group {
		to = addr{chat: from}
	}
	if err := b.sendFile(ctx, to, res.File, res.Reply); err != nil {
		slog.Warn("channel could not send a file", "provider", b.name, "error", err)
		if group {
			b.reply(ctx, at, fileNotSentPrivately)
			return
		}
		b.reply(ctx, at, "the file could not be sent: "+err.Error())
	}
}

// deliverPrivate sends a reply meant for the sender alone (ADR-0101) to their
// private chat with the bot, also when the command was typed in a group, with no
// link preview, so the service fetches nothing it names. Nothing is said in a
// group but a failure, which carries none of the reply.
func (b *Bot) deliverPrivate(ctx context.Context, at addr, group bool, from int64, text string) {
	to := at
	if group {
		to = addr{chat: from}
	}
	if err := b.sendPrivate(ctx, to, text); err != nil {
		b.reply(ctx, at, replyNotSentPrivately)
	}
}

// sendPrivate posts text marked as pao's, with no formatting and no link
// preview.
func (b *Bot) sendPrivate(ctx context.Context, to addr, text string) error {
	off := true
	_, err := b.api.SendMessage(ctx, &api.SendMessageParams{ChatID: to.chat, MessageThreadID: to.topic, Text: core.FromPao(text),
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: &off}})
	if err != nil {
		slog.Warn("channel could not send a private reply", "provider", b.name, "error", b.describe(err))
	}
	return err
}

// notice hands the layer a group's service report, if m is one, and reports whether
// it was: the conversation moving to a new id, or people joining it. Who joined is
// known only where the service reports it; someone added without a report is not
// seen (ADR-0028 point 5).
func (b *Bot) notice(ctx context.Context, m *models.Message) bool {
	chat := strconv.FormatInt(m.Chat.ID, 10)
	var ins []comm.ChannelInbound
	switch {
	case m.MigrateToChatID != 0:
		ins = append(ins, comm.ChannelInbound{Sender: chat, Conversation: chat, MovedTo: strconv.FormatInt(m.MigrateToChatID, 10)})
	case m.MigrateFromChatID != 0:
		from := strconv.FormatInt(m.MigrateFromChatID, 10)
		ins = append(ins, comm.ChannelInbound{Sender: from, Conversation: from, MovedTo: chat})
	case len(m.NewChatMembers) > 0:
		for _, u := range m.NewChatMembers {
			if u.ID == 0 || u.ID == b.self {
				continue
			}
			ins = append(ins, comm.ChannelInbound{Sender: strconv.FormatInt(u.ID, 10), SenderName: nameOf(&u), Conversation: chat, Join: true})
		}
	default:
		return false
	}
	for _, in := range ins {
		in.Provider, in.Group = b.name, true
		if _, err := b.h.ReceiveFromChannel(ctx, in); err != nil {
			slog.Error("channel could not record a rejected inbound", "provider", b.name, "error", err)
		}
	}
	return true
}

// mediaOf names the kind of a message that carries something other than
// text, or "" for one that carries only text, or nothing a person sent.
func mediaOf(m *models.Message) string {
	switch {
	case m.Voice != nil:
		return "voice note"
	case m.Audio != nil:
		return "audio file"
	case len(m.Photo) > 0:
		return "photo"
	case m.Video != nil:
		return "video"
	case m.VideoNote != nil:
		return "video note"
	case m.Animation != nil:
		return "animation"
	case m.Document != nil:
		return "file"
	case m.Sticker != nil:
		return "sticker"
	case m.Location != nil || m.Venue != nil:
		return "location"
	case m.Contact != nil:
		return "contact"
	case m.Poll != nil:
		return "poll"
	case m.Dice != nil:
		return "dice"
	case m.Story != nil:
		return "story"
	}
	return ""
}

// cutCommand reports whether text is the command, alone or followed by a space and
// more, and returns the rest. The command may carry the bot's own name after an "@",
// as a chat client writes it in a group.
func cutCommand(text, cmd string) (string, bool) {
	head, tail, _ := strings.Cut(text, " ")
	if head == cmd || strings.HasPrefix(head, cmd+"@") {
		return tail, true
	}
	return "", false
}

// fitsPressAnswer reports whether a reply fits the brief notice a press is
// answered with: one line of at most maxPressAnswer characters.
func fitsPressAnswer(s string) bool {
	return !strings.Contains(s, "\n") && utf8.RuneCountInString(s) <= maxPressAnswer
}

// reply answers in a conversation with a line of pao's own, marked as pao's.
func (b *Bot) reply(ctx context.Context, at addr, text string) {
	if _, err := b.send(ctx, at, piece{text: core.FromPao(text)}, nil); err != nil {
		slog.Warn("channel could not reply", "provider", b.name, "error", err)
	}
}

// send posts one message to a chat, or to a topic of it, with buttons when keys is
// set, and returns the service's id for it. A chat itself is sent to with no topic
// named, as before topics (ADR-0038 point 11). If the service refuses a formatted
// message as a bad request, the same text is sent again as plain text, so a
// message is never lost to its formatting (ADR-0050 point 5).
func (b *Bot) send(ctx context.Context, at addr, p piece, keys models.ReplyMarkup) (int, error) {
	params := &api.SendMessageParams{ChatID: at.chat, MessageThreadID: at.topic, Text: p.text, Entities: p.ents, ReplyMarkup: keys}
	m, err := b.api.SendMessage(ctx, params)
	if err != nil && len(p.ents) > 0 && errors.Is(err, api.ErrorBadRequest) {
		slog.Warn("channel's formatting was refused, sending the message as plain text", "provider", b.name, "error", b.describe(err))
		params.Entities = nil
		m, err = b.api.SendMessage(ctx, params)
	}
	if err != nil {
		return 0, b.describe(err)
	}
	return m.ID, nil
}

// sendNative sends a channel's message to the conversations the layer names for
// it, returning the native id of the first piece sent to each. The message's
// actions are buttons under its last piece, in a group as in a private
// conversation.
func (b *Bot) sendNative(ctx context.Context, channel string, m core.Message) ([]string, error) {
	var natives []string
	var errs []error
	keys := keyboard(m.Actions)
	for _, to := range b.h.Destinations(channel, m) {
		at, err := parseAddr(to)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		pieces := pieces(b.compose(channel, m, to), b.limit)
		for i, p := range pieces {
			var markup models.ReplyMarkup
			if keys != nil && i == len(pieces)-1 {
				markup = keys
			}
			id, err := b.send(ctx, at, p, markup)
			if err != nil {
				errs = append(errs, err)
				break
			}
			if i == 0 {
				natives = append(natives, native(at.chat, id))
			}
			if markup != nil {
				b.remember(m.ID, shown{chat: at.chat, id: id, text: p.text, ents: p.ents})
			}
		}
	}
	return natives, errors.Join(errs...)
}

// line is the text a message is shown as in a conversation: its sender's name
// before it, except for that conversation's default agent, which speaks as the
// channel's own voice (ADR-0023 point 5, ADR-0038 point 5).
func (b *Bot) line(channel string, m core.Message, conversation string) string {
	if agent, ok := b.h.DefaultAgentIn(channel, conversation); ok && agent == m.Sender && m.Label == "" {
		return m.Text
	}
	return m.Shown()
}

// split cuts text into pieces of at most limit UTF-16 code units, as the
// service counts, at a line or word boundary where there is one.
func split(text string, limit int) []string {
	r := []rune(text)
	var out []string
	for _, c := range cuts(r, limit) {
		out = append(out, string(r[c[0]:c[1]]))
	}
	return out
}

// cuts are where split cuts r: the start and end of each piece, with the spaces
// and line breaks at a cut left out of both pieces. A piece is at most limit
// UTF-16 code units and never ends inside a character.
func cuts(r []rune, limit int) [][2]int {
	blank := func(c rune) bool { return c == ' ' || c == '\n' }
	var out [][2]int
	s := 0
	for {
		hard, n := s, 0
		for hard < len(r) && n+utf16.RuneLen(r[hard]) <= limit {
			n += utf16.RuneLen(r[hard])
			hard++
		}
		if hard == len(r) {
			break
		}
		cut := hard
		for i := hard; i > s+(hard-s)/2; i-- {
			if r[i] == '\n' {
				cut = i
				break
			}
			if r[i] == ' ' && cut == hard {
				cut = i
			}
		}
		end := cut
		for end > s && blank(r[end-1]) {
			end--
		}
		out = append(out, [2]int{s, end})
		s = cut
		for s < len(r) && blank(r[s]) {
			s++
		}
	}
	if s < len(r) || len(out) == 0 {
		out = append(out, [2]int{s, len(r)})
	}
	return out
}

// maxDocument is the largest file the adapter sends. The service takes more,
// but a larger upload may not finish within the client's timeout.
const maxDocument = 20 << 20

// errFileTooLarge is a file past maxDocument.
var errFileTooLarge = fmt.Errorf("it is larger than this channel carries (%d MB)", maxDocument>>20)

// fileNotSentPrivately is said in a group when a file asked for there could not
// reach the sender's private chat: it names no file.
const replyNotSentPrivately = "the answer could not be sent to you privately; start a private chat with the bot and ask again."

const fileNotSentPrivately = "the file could not be sent to you privately; start a private chat with the bot and ask again."

// sendFile posts f to a chat as a document, with caption under it, marked as
// pao's.
func (b *Bot) sendFile(ctx context.Context, at addr, f *chatapi.File, caption string) error {
	if len(f.Data) > maxDocument {
		return errFileTooLarge
	}
	_, err := b.api.SendDocument(ctx, &api.SendDocumentParams{
		ChatID: at.chat, MessageThreadID: at.topic,
		Document: &models.InputFileUpload{Filename: f.Name, Data: bytes.NewReader(f.Data)},
		Caption:  core.FromPao(caption),
	})
	if err != nil {
		return b.describe(err)
	}
	return nil
}

// keyboard draws actions as one row of buttons, each carrying its command. An
// action without a label, or whose command does not fit in a button, gets none.
// It is nil when no action gets a button.
func keyboard(actions []core.Action) *models.InlineKeyboardMarkup {
	var row []models.InlineKeyboardButton
	for _, a := range actions {
		if a.Label == "" || a.Command == "" || len(a.Command) > maxPayload {
			continue
		}
		row = append(row, models.InlineKeyboardButton{Text: a.Label, CallbackData: a.Command})
	}
	if len(row) == 0 {
		return nil
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{row}}
}

// remember keeps a copy with buttons for closing, forgetting the oldest message
// past maxShown.
func (b *Bot) remember(id string, c shown) {
	if id == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.shown[id]; !ok {
		b.order = append(b.order, id)
		if len(b.order) > maxShown {
			delete(b.shown, b.order[0])
			b.order = b.order[1:]
		}
	}
	b.shown[id] = append(b.shown[id], c)
}

// CloseActions removes the buttons from every copy of message id and shows the
// outcome under its text. A message whose buttons were not shown here, or were
// already closed, is left alone.
func (b *Bot) CloseActions(ctx context.Context, id, outcome string) error {
	b.mu.Lock()
	copies := b.shown[id]
	delete(b.shown, id)
	for i, k := range b.order {
		if k == id {
			b.order = append(b.order[:i:i], b.order[i+1:]...)
			break
		}
	}
	b.mu.Unlock()
	var errs []error
	for _, c := range copies {
		text, kept := closed(c.text, outcome, b.limit)
		_, err := b.api.EditMessageText(ctx, &api.EditMessageTextParams{
			ChatID: c.chat, MessageID: c.id, Text: text, Entities: within(c.ents, units(kept)),
			ReplyMarkup: &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{}},
		})
		if err != nil {
			errs = append(errs, b.describe(err))
		}
	}
	return errors.Join(errs...)
}

// closed is a copy's text with its outcome under it, kept within limit UTF-16
// code units, and the part of the copy's own text that was kept, which its
// formatting may cover.
func closed(text, outcome string, limit int) (string, string) {
	tail := "\n\n— " + outcome
	if units(text)+units(tail) <= limit {
		return text + tail, text
	}
	r := []rune(text)
	room := limit - units(tail) - 1
	n, i := 0, 0
	for i < len(r) && n+utf16.RuneLen(r[i]) <= room {
		n += utf16.RuneLen(r[i])
		i++
	}
	kept := string(r[:i])
	return kept + "…" + tail, kept
}

// press hands a button press to the layer as the command the button carries,
// from the service's authenticated sender of the press, and answers the press
// with the layer's reply, which only the presser sees (ADR-0027 points 4 and 5).
//
// The answer to a press is a notice the service shows briefly over the chat, one
// short line. A reply that does not fit one, such as an agent list, is sent in
// full as a message to the presser's private chat with the bot, and the notice
// says where it went. A reply that cannot be sent there falls back to the notice,
// cut short.
func (b *Bot) press(ctx context.Context, q *models.CallbackQuery) {
	answer := ""
	defer func() {
		answer = core.FromPao(answer)
		if !fitsPressAnswer(answer) {
			if _, err := b.send(ctx, addr{chat: q.From.ID}, piece{text: answer}, nil); err != nil {
				slog.Warn("channel could not send a press's answer to the presser's private chat", "provider", b.name, "error", err)
			} else {
				answer = core.FromPao(pressAnsweredPrivately)
			}
		}
		if _, err := b.api.AnswerCallbackQuery(ctx, &api.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: truncate(answer, maxPressAnswer),
		}); err != nil {
			slog.Warn("channel could not answer a press", "provider", b.name, "error", b.describe(err))
		}
	}()
	if q.From.IsBot || q.From.ID == 0 || q.Data == "" {
		return
	}
	in := comm.ChannelInbound{
		Provider: b.name, Sender: strconv.FormatInt(q.From.ID, 10), SenderName: nameOf(&q.From),
		Text: q.Data, Raw: truncate(q.Data, 4096), Press: true,
	}
	var where *models.Chat
	switch {
	case q.Message.Message != nil:
		where = &q.Message.Message.Chat
	case q.Message.InaccessibleMessage != nil:
		where = &q.Message.InaccessibleMessage.Chat
	}
	switch {
	case where != nil:
		if q.Message.Message != nil {
			in.Pressed = native(where.ID, q.Message.Message.ID)
		}
		if where.Type != models.ChatTypePrivate {
			at := addr{chat: where.ID}
			if q.Message.Message != nil {
				at = addrOf(q.Message.Message)
			}
			in.Group, in.Conversation = true, at.String()
		}
	default:
		// A press on no message the service names cannot be placed; it is
		// treated as a group's, which is recorded and decides nothing.
		in.Group = true
	}
	res, err := b.h.ReceiveFromChannel(ctx, in)
	switch {
	case errors.Is(err, comm.ErrRecord):
		slog.Error("channel could not record a rejected inbound", "provider", b.name, "error", err)
	case err != nil:
		answer = err.Error()
	case res.Private:
		// a press's answer is a short notice; the reply goes to the presser's
		// private chat
		if b.sendPrivate(ctx, addr{chat: q.From.ID}, res.Reply) != nil {
			answer = replyNotSentPrivately
		} else {
			answer = pressAnsweredPrivately
		}
	case res.File != nil:
		// A file goes to the presser's private chat, whoever else saw the
		// button (ADR-0052 point 4).
		if err := b.sendFile(ctx, addr{chat: q.From.ID}, res.File, res.Reply); err != nil {
			slog.Warn("channel could not send a file", "provider", b.name, "error", err)
			answer = "the file could not be sent to your private chat with the bot: " + err.Error()
		} else {
			answer = pressAnsweredPrivately
		}
	default:
		answer = res.Reply
	}
}

func (b *Bot) reactions(ctx context.Context, r *models.MessageReactionUpdated) {
	if r.User == nil || r.User.IsBot || r.User.ID == 0 {
		return
	}
	in := comm.ChannelInbound{Provider: b.name, Sender: strconv.FormatInt(r.User.ID, 10), Native: native(r.Chat.ID, r.MessageID)}
	if r.Chat.Type != models.ChatTypePrivate {
		in.Group = true
		in.Conversation = strconv.FormatInt(r.Chat.ID, 10)
	}
	for i, set := range [][]models.ReactionType{r.OldReaction, r.NewReaction} {
		in.RemoveReaction = i == 0
		for _, item := range set {
			if e := item.ReactionTypeEmoji; e != nil && e.Emoji != "" {
				in.Reaction = e.Emoji
				_, _ = b.h.ReceiveFromChannel(ctx, in)
			}
		}
	}
}

func (f *Face) ReactNative(ctx context.Context, key, emoji string) error {
	chat, msg, _ := strings.Cut(key, ":")
	c, e1 := strconv.ParseInt(chat, 10, 64)
	id, e2 := strconv.Atoi(msg)
	if e1 != nil || e2 != nil {
		return errors.New("invalid reaction target")
	}
	const kind = models.ReactionTypeTypeEmoji
	ok, err := f.b.api.SetMessageReaction(ctx, &api.SetMessageReactionParams{ChatID: c, MessageID: id, Reaction: []models.ReactionType{{Type: kind, ReactionTypeEmoji: &models.ReactionTypeEmoji{Type: kind, Emoji: emoji}}}})
	if err != nil || !ok {
		return errors.New("platform refused reaction")
	}
	return nil
}
