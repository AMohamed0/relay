package desktop

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// ChatEvent carries the next changes to a conversation a view is following.
type ChatEvent struct {
	View    string        `json:"view"`
	Updates []chat.Update `json:"updates"`
	// Problem says why something the person did in this view failed.
	Problem string `json:"problem"`
}

// Chats shows sessions' conversations in the window and carries what the
// person does in them back to the provider. It passes on exactly what the
// person did: a message they wrote, the answer they clicked, a stop. It never
// answers for them. Closing a view never stops a provider.
type Chats struct {
	Backend *Backend

	mu     sync.Mutex
	closed bool
	views  map[string]*conversation
	bg     sync.WaitGroup
}

// conversation is one view's connection to a session's host.
type conversation struct {
	// session is the Relay session the view shows.
	session string
	conn    net.Conn
	writing sync.Mutex
	replies sync.Map
	done    chan struct{}
}

// ErrParked means the session handed its work to another, which is now the
// only one that writes in the folder.
var ErrParked = errors.New("This session is parked: its work was handed to another session. Bring the work back before sending it a message.")

// How often the window is told while a provider writes. A reply arrives a few
// characters at a time, so appends are coalesced at ~60Hz while discrete items
// and state transitions flush immediately.
const (
	chatInterval = 16 * time.Millisecond
	chatBatch    = 256
	// hostWait is how long a session's host is given to start listening.
	hostWait = 10 * time.Second
)

// Open starts a view of a session's conversation and returns the view's ID.
// The first event for that ID carries the whole conversation as it is.
func (c *Chats) Open(ctx context.Context, session string) (string, error) {
	if _, err := c.Backend.Store.Session(ctx, session); err != nil {
		return "", err
	}
	var live []terminal.Terminal
	if err := c.Backend.withCore(ctx, func(client *terminal.Client) error {
		var err error
		live, err = client.List(ctx, map[string]string{terminal.LabelSession: session})
		return err
	}); err != nil {
		return "", err
	}
	if len(live) == 0 {
		return "", errors.New("this session's program is not running")
	}
	path := chat.Socket(c.Backend.Launcher.Chats(), session)
	var conn net.Conn
	// A session that has only just started may not be listening yet.
	wait := 10 * time.Millisecond
	for deadline := time.Now().Add(hostWait); ; {
		var err error
		conn, err = (&net.Dialer{}).DialContext(ctx, "unix", path)
		if err == nil {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return "", errors.New("this session's conversation could not be reached")
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", errors.New("this session's conversation could not be reached")
		case <-timer.C:
		}
		wait = min(wait*2, 100*time.Millisecond)
	}
	// A successful dial alone does not mean this copy of Relay was
	// accepted. Hosts close unauthorized connections before the snapshot.
	in := bufio.NewScanner(conn)
	in.Buffer(make([]byte, 64<<10), 64<<20)
	_ = conn.SetReadDeadline(time.Now().Add(hostWait))
	var first chat.Update
	if !in.Scan() || json.Unmarshal(in.Bytes(), &first) != nil || first.Snapshot == nil {
		conn.Close()
		if err := in.Err(); err != nil {
			return "", fmt.Errorf("could not read the conversation: %w", err)
		}
		return "", errors.New("the session closed the connection before sending its history. Reopen Relay from the location where you started this session")
	}
	_ = conn.SetReadDeadline(time.Time{})
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		conn.Close()
		return "", err
	}
	id := hex.EncodeToString(random[:])
	one := &conversation{session: session, conn: conn, done: make(chan struct{})}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		conn.Close()
		return "", errors.New("Relay is shutting down")
	}
	if c.views == nil {
		c.views = map[string]*conversation{}
	}
	c.views[id] = one
	c.mu.Unlock()
	go func() {
		c.Backend.Emit(ChatUpdated, ChatEvent{View: id, Updates: []chat.Update{first}})
		c.follow(id, one, in)
	}()
	return id, nil
}

// follow carries the host's updates to the window until the view ends.
func (c *Chats) follow(id string, one *conversation, in *bufio.Scanner) {
	type told struct {
		chat.Update
		Reply *chat.Reply `json:"reply"`
	}
	lines := make(chan told)
	go func() {
		defer close(lines)
		for in.Scan() {
			var line told
			if json.Unmarshal(in.Bytes(), &line) == nil {
				select {
				case lines <- line:
				case <-one.done:
					return
				}
			}
		}
	}()
	var batch []chat.Update
	var appendID string
	var appendText, appendOutput strings.Builder
	var appendCount int
	var timer *time.Timer
	var tick <-chan time.Time
	sealAppend := func() {
		if appendID == "" {
			return
		}
		batch = append(batch, chat.Update{Append: &chat.Append{
			ID:     appendID,
			Text:   appendText.String(),
			Output: appendOutput.String(),
		}})
		appendID = ""
		appendText.Reset()
		appendOutput.Reset()
		appendCount = 0
	}
	flush := func() {
		sealAppend()
		if len(batch) > 0 {
			c.Backend.Emit(ChatUpdated, ChatEvent{View: id, Updates: batch})
			batch = nil
		}
		if timer != nil {
			timer.Stop()
		}
		timer, tick = nil, nil
	}
	for {
		select {
		case line, open := <-lines:
			if !open {
				flush()
				c.Close(id)
				c.Backend.Emit(ChatEnded, id)
				return
			}
			if line.Reply != nil {
				flush()
				if target, ok := one.replies.Load(line.Reply.Request); ok {
					select {
					case target.(chan chat.Reply) <- *line.Reply:
					default:
					}
				} else if line.Reply.Problem != "" {
					c.Backend.Emit(ChatUpdated, ChatEvent{View: id, Problem: line.Reply.Problem})
				}
				continue
			}
			if line.Update.Append != nil {
				if appendID != "" && appendID != line.Update.Append.ID {
					sealAppend()
				}
				appendID = line.Update.Append.ID
				appendText.WriteString(line.Update.Append.Text)
				appendOutput.WriteString(line.Update.Append.Output)
				appendCount++
				if len(batch)+appendCount >= chatBatch {
					flush()
				} else if timer == nil {
					timer = time.NewTimer(chatInterval)
					tick = timer.C
				}
				continue
			}
			// Discrete updates (new items, user echoes, state changes, asks) flush immediately.
			sealAppend()
			batch = append(batch, line.Update)
			flush()
		case <-tick:
			flush()
		}
	}
}

// do sends one command from the person to the session's host.
func (c *Chats) do(view string, command chat.Command) error {
	c.mu.Lock()
	one := c.views[view]
	c.mu.Unlock()
	if one == nil {
		return errors.New("this conversation is no longer open: open the session again")
	}
	return one.send(command)
}

// send writes one command to the host.
func (one *conversation) send(command chat.Command) error {
	line, err := json.Marshal(command)
	if err != nil {
		return err
	}
	one.writing.Lock()
	defer one.writing.Unlock()
	_ = one.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = one.conn.Write(append(line, '\n'))
	return err
}

// Why a command that asked for its outcome has none.
var (
	errClosed     = errors.New("the conversation closed")
	errUnanswered = errors.New("the session's host did not answer")
)

// ask sends one command to the host and waits for its outcome. A command the
// host turns down is an error, in the host's own words.
func (one *conversation) ask(ctx context.Context, command chat.Command) (chat.Reply, error) {
	command.Request = rand.Text()
	reply := make(chan chat.Reply, 1)
	one.replies.Store(command.Request, reply)
	defer one.replies.Delete(command.Request)
	if err := one.send(command); err != nil {
		return chat.Reply{}, err
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case told := <-reply:
		if told.Problem != "" {
			return chat.Reply{}, errors.New(told.Problem)
		}
		return told, nil
	case <-one.done:
		return chat.Reply{}, errClosed
	case <-wait.Done():
		return chat.Reply{}, errUnanswered
	}
}

// Send gives the provider a message the person wrote. A parked session
// takes none: its conversation can be read, and its provider is not told to
// carry on beside the session that holds the work now.
func (c *Chats) Send(ctx context.Context, view, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("write a message first")
	}
	if err := c.submit(ctx, view, chat.Command{Op: chat.OpSend, Text: text}); err != nil {
		return err
	}
	c.remember(ctx, view, text)
	c.touchView(ctx, view)
	return nil
}

// remember adds what the person sent through a view to the provider's history.
func (c *Chats) remember(ctx context.Context, view, text string) {
	c.mu.Lock()
	one := c.views[view]
	c.mu.Unlock()
	if one != nil {
		c.Backend.remember(ctx, one.session, text)
	}
}

// touch records recent interaction with a session and informs the window
// asynchronously so message submission never waits on a session refresh.
func (c *Chats) touch(ctx context.Context, session string) {
	if session == "" {
		return
	}
	_ = c.Backend.Store.TouchSession(ctx, session, time.Now())
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.bg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.bg.Done()
		tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = (&Sessions{Backend: c.Backend}).tell(tctx, session)
	}()
}

func (c *Chats) touchView(ctx context.Context, view string) {
	c.mu.Lock()
	one := c.views[view]
	c.mu.Unlock()
	if one != nil {
		c.touch(ctx, one.session)
	}
}

// Slash invokes a provider command explicitly. Typed messages from the core
// cannot enter this path, even if they start with a slash.
func (c *Chats) Slash(ctx context.Context, view, name, args string) error {
	one, err := c.writable(ctx, view)
	if err != nil {
		return err
	}
	cmd := chat.Command{Op: chat.OpSlash, Name: name, Text: args}
	if name == "goal" {
		cmd.Goal = &events.GoalChange{}
		_, err = one.ask(ctx, cmd)
	} else {
		err = one.send(cmd)
	}
	if err != nil {
		return err
	}
	c.touch(ctx, one.session)
	return nil
}

// Warm gets a session's provider ready for one of its own commands, as the
// person has begun to type one. A session that cannot run any is left alone.
func (c *Chats) Warm(ctx context.Context, view string) error {
	if one, err := c.writable(ctx, view); err == nil {
		return one.send(chat.Command{Op: chat.OpWarm})
	}
	return nil
}

// Press passes on what the person clicked in the command screen that is
// open. The host turns it down when the screen has changed since.
func (c *Chats) Press(ctx context.Context, view string, press chat.Press) error {
	one, err := c.writable(ctx, view)
	if err != nil {
		return err
	}
	_, err = one.ask(ctx, chat.Command{Op: chat.OpPress, Press: &press})
	return err
}

// SetGoal is Slash for a goal the person wants another model to check, once,
// when the session says it is met.
func (c *Chats) SetGoal(ctx context.Context, view, goal string) error {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return errors.New("Write the goal first.")
	}
	one, err := c.writable(ctx, view)
	if err != nil {
		return err
	}
	if _, err := c.Backend.Store.WorkerAttempt(ctx, one.session); err == nil {
		return errors.New("This session works for another one, so its goal can’t be checked by another model.")
	} else if !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	intent := &events.GoalChange{Check: true, Since: c.Backend.commitOf(ctx, one.session)}
	_, err = one.ask(ctx, chat.Command{Op: chat.OpSlash, Name: "goal", Text: goal, Goal: intent})
	if errors.Is(err, errUnanswered) {
		return errors.New("Relay could not confirm that the goal was set. Check the conversation before setting it again.")
	}
	if err != nil {
		return err
	}
	c.touch(ctx, one.session)
	return nil
}

// Rewind takes the conversation, the files or both back to before a message
// of the person's, the way the provider's own terminal does. what is one of
// the ways the provider offers.
func (c *Chats) Rewind(ctx context.Context, view, item, what string) error {
	if item == "" {
		return errors.New("pick the message to go back to")
	}
	if err := c.submit(ctx, view, chat.Command{Op: chat.OpRewind, Ask: item, Option: what}); err != nil {
		return err
	}
	c.touchView(ctx, view)
	return nil
}

// Unqueue takes back a message the person sent that still waits for the
// provider's turn to end, so that it is never sent, and returns it for the
// person to change. A host from before this Relay takes it back without
// saying what it was, which returns nil.
func (c *Chats) Unqueue(ctx context.Context, view, id string) (*chat.Draft, error) {
	one, err := c.writable(ctx, view)
	if err != nil {
		return nil, err
	}
	reply, err := one.ask(ctx, chat.Command{Op: chat.OpUnqueue, Name: id})
	switch {
	case errors.Is(err, errClosed):
		return nil, errors.New("the conversation closed before Relay could take the message back")
	case errors.Is(err, errUnanswered):
		return nil, errors.New("Relay could not confirm that the message was taken back. Check the conversation before sending it again.")
	case err != nil || reply.Draft == nil:
		return nil, err
	}
	// The provider was given a workspace file by its full path. The message
	// box names it from the workspace's folder, as it was picked.
	for i := range reply.Draft.Attachments {
		file := &reply.Draft.Attachments[i]
		if file.Kind == "copy" || !filepath.IsAbs(file.Path) {
			continue
		}
		base, err := c.Backend.composerRoot(ctx, "", one.session)
		if err != nil {
			continue
		}
		if inside, err := filepath.Rel(base, file.Path); err == nil {
			file.Path = inside
		}
	}
	return reply.Draft, nil
}

// SteerQueued sends messages waiting in the provider's queue straight into
// the running turn instead of waiting for it to finish.
func (c *Chats) SteerQueued(ctx context.Context, view string) error {
	if err := c.submit(ctx, view, chat.Command{Op: chat.OpSteerQueued}); err != nil {
		return err
	}
	c.touchView(ctx, view)
	return nil
}

// Shell runs a command the person typed after "!" in the message box, the
// way the provider's own terminal runs one. Nothing else in Relay does.
func (c *Chats) Shell(ctx context.Context, view, command string) error {
	if strings.TrimSpace(command) == "" {
		return errors.New("write a command after the exclamation mark")
	}
	if err := c.submit(ctx, view, chat.Command{Op: chat.OpShell, Text: command}); err != nil {
		return err
	}
	c.touchView(ctx, view)
	return nil
}

// Mode changes how much the provider may do without asking, to a mode the
// person picked in the window. Nothing else in Relay changes a mode.
func (c *Chats) Mode(ctx context.Context, view, mode string) error {
	return c.submit(ctx, view, chat.Command{Op: chat.OpMode, Name: mode})
}

func (c *Chats) writable(ctx context.Context, view string) (*conversation, error) {
	c.mu.Lock()
	one := c.views[view]
	c.mu.Unlock()
	if one == nil {
		return nil, errors.New("this conversation is no longer open: open the session again")
	}
	if w, err := c.Backend.Store.Work(ctx, one.session); err == nil && w.Holder != "" && w.Holder != one.session {
		return nil, ErrParked
	} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, err
	}
	return one, nil
}

func (c *Chats) submit(ctx context.Context, view string, command chat.Command) error {
	one, err := c.writable(ctx, view)
	if err != nil {
		return err
	}
	return one.send(command)
}

// SendDraft waits for the host to accept the draft, so a refusal leaves the
// text and attachments in the composer. It never answers a provider prompt.
func (c *Chats) SendDraft(ctx context.Context, view string, draft chat.Draft) error {
	if err := draft.Validate(); err != nil {
		return err
	}
	one, err := c.writable(ctx, view)
	if err != nil {
		return err
	}
	if err := c.resolveAttachments(ctx, one.session, &draft); err != nil {
		return err
	}
	var made []string
	if len(draft.Attachments) > 0 {
		session, err := c.Backend.Store.Session(ctx, one.session)
		if err != nil {
			return err
		}
		if made, err = c.Backend.keep(one.session, session.Provider, draft.Attachments); err != nil {
			return errors.Join(err, removeAll(made))
		}
	}
	_, err = one.ask(ctx, chat.Command{Op: chat.OpDraft, Draft: &draft})
	switch {
	case errors.Is(err, errClosed):
		return errors.New("the conversation closed before Relay could confirm delivery")
	case errors.Is(err, errUnanswered):
		return errors.New("Relay could not confirm delivery. Check the conversation before sending again.")
	case err != nil:
		// It was turned down, so the copies made for it are not needed.
		return errors.Join(err, removeAll(made))
	}
	c.Backend.remember(ctx, one.session, draft.Text)
	c.touch(ctx, one.session)
	return nil
}

// Answer gives the provider the answer the person chose for something it
// asked: the option they clicked, what they picked for each question, and
// anything they wrote.
func (c *Chats) Answer(view, ask, option string, answers map[string][]string, text string) error {
	if ask == "" {
		return errors.New("that is not something the provider asked")
	}
	if err := c.do(view, chat.Command{Op: chat.OpAnswer, Ask: ask, Option: option, Answers: answers, Text: text}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c.touchView(ctx, view)
	return nil
}

// Stop ends the turn the provider is in. The provider stays.
func (c *Chats) Stop(view string) error {
	return c.do(view, chat.Command{Op: chat.OpInterrupt})
}

// Close ends a view. The session and its provider carry on.
func (c *Chats) Close(view string) {
	c.mu.Lock()
	one := c.views[view]
	delete(c.views, view)
	c.mu.Unlock()
	if one != nil {
		close(one.done)
		one.conn.Close()
	}
}

// ServiceShutdown closes every view when the app quits.
func (c *Chats) ServiceShutdown() error {
	c.mu.Lock()
	c.closed = true
	views := c.views
	c.views = nil
	c.mu.Unlock()
	for _, one := range views {
		close(one.done)
		one.conn.Close()
	}
	c.bg.Wait()
	return nil
}

// hostRead bounds reading what a session's host shows.
const hostRead = 5 * time.Second

// hostShows reads what a session's host shows now: its state, and what is
// around the message box, background tasks among it.
func (b *Backend) hostShows(ctx context.Context, id string) (chat.Snapshot, error) {
	if b.HostShows != nil {
		return b.HostShows(ctx, id)
	}
	ctx, cancel := context.WithTimeout(ctx, hostRead)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", chat.Socket(b.Launcher.Chats(), id))
	if err != nil {
		return chat.Snapshot{}, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetReadDeadline(deadline)
	// The first thing a host tells is the whole conversation as it is.
	var first chat.Update
	if err := json.NewDecoder(conn).Decode(&first); err != nil {
		return chat.Snapshot{}, err
	}
	if first.Snapshot == nil {
		return chat.Snapshot{}, errors.New("desktop: the session's host said no snapshot first")
	}
	return *first.Snapshot, nil
}
