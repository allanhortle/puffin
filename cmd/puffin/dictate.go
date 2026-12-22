package main

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/allanhortle/puffin/internal/api"
)

// A box to write a prompt in, for `puffin new --dictate`: what a dictation
// app types lands in it, and the Stream Deck's new key starts the task, or
// Enter does. It needs neither: it is a text box like any other.

// errNothingSaid is the box closed without a prompt.
var errNothingSaid = errors.New("nothing was asked for")

// dictate asks for a prompt, starting from what is given, for a task in
// where. note says why it is asking again.
func dictate(where, start, note string) (string, error) {
	for {
		m := newBox(where, start, note)
		ctx, cancel := context.WithCancel(context.Background())
		p := tea.NewProgram(m, tea.WithAltScreen())
		go listenToDeck(ctx, m.said, func(b api.Box) { p.Send(b) })
		done, err := p.Run()
		cancel()
		if err != nil {
			return "", err
		}
		m = done.(box)
		switch text := m.area.Value(); m.leaving {
		case leaveStart:
			return strings.TrimSpace(text), nil
		case leaveEdit:
			start, note = text, ""
			if edited, err := edit(text); err != nil {
				note = err.Error()
			} else {
				start = edited
			}
		default:
			return "", errNothingSaid
		}
	}
}

// wrote is what the daemon is told of the box.
type wrote struct{ text, pasted bool }

// listenToDeck keeps the daemon and the box in touch until ctx ends. The box
// is as good without, so failing is only a reason to try again: a daemon
// being restarted comes back.
func listenToDeck(ctx context.Context, said <-chan wrote, tell func(api.Box)) {
	c := daemonClient()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case w := <-said:
				_ = c.BoxWrote(ctx, w.text, w.pasted)
			}
		}
	}()
	for ctx.Err() == nil {
		if c.Box(ctx, tell); ctx.Err() == nil {
			tell(api.Box{}) // whatever the microphone was doing, nobody is saying
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

const (
	leaveCancel = iota
	leaveStart
	leaveEdit
)

type box struct {
	area    textarea.Model
	where   string
	note    string
	mic     string
	width   int
	leaving int
	typedAt time.Time // when text last came in
	said    chan wrote
}

func newBox(where, start, note string) box {
	area := textarea.New()
	area.CharLimit, area.MaxHeight = 0, 0
	area.ShowLineNumbers, area.Prompt = false, ""
	area.Placeholder = "What needs doing?"
	area.KeyMap.InsertNewline.SetKeys("alt+enter", "ctrl+j")
	area.SetValue(start)
	area.Focus()
	return box{area: area, where: where, note: note, said: make(chan wrote, 64)}
}

func (m box) Init() tea.Cmd { return textarea.Blink }

// pasteGap is how close behind text an Enter has to be to belong to it: a
// line break in something pasted, and not a finger.
const pasteGap = 15 * time.Millisecond

func (m box) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	pasted := false
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.area.SetWidth(max(10, msg.Width-2))
		m.area.SetHeight(max(1, msg.Height-4))
	case api.Box:
		m.mic = msg.Mic
		if msg.Start && m.written() {
			m.leaving = leaveStart
			return m, tea.Quit
		}
		// The daemon may be a new one, or have just met this box.
		m.say(false)
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "esc", "ctrl+c":
			return m, tea.Quit
		case "ctrl+e":
			m.leaving = leaveEdit
			return m, tea.Quit
		case "enter":
			if time.Since(m.typedAt) < pasteGap {
				m.area.InsertString("\n")
				return m, nil
			}
			if !m.written() {
				return m, nil
			}
			m.leaving = leaveStart
			return m, tea.Quit
		}
		if msg.Type == tea.KeyRunes && !msg.Alt {
			m.typedAt = time.Now()
			// A finger types one letter at a time; more at once has been
			// put there, by a dictation app or a paste.
			if pasted = msg.Paste || len(msg.Runes) > 1; pasted {
				m.note = ""
				m.area.InsertString(m.gap(msg.Runes) + strings.ReplaceAll(string(msg.Runes), "\r", "\n"))
				m.say(true)
				return m, nil
			}
		}
	}
	had := m.written()
	var cmd tea.Cmd
	m.area, cmd = m.area.Update(msg)
	if m.written() != had {
		m.say(false)
	}
	return m, cmd
}

func (m box) written() bool { return strings.TrimSpace(m.area.Value()) != "" }

// gap is the space between what is written and more of it, which a dictation
// app leaves out.
func (m box) gap(more []rune) string {
	info := m.area.LineInfo()
	lines := strings.Split(m.area.Value(), "\n")
	line := []rune(lines[min(m.area.Line(), len(lines)-1)])
	at := min(info.StartColumn+info.ColumnOffset, len(line))
	if at == 0 || len(more) == 0 || unicode.IsSpace(line[at-1]) || unicode.IsSpace(more[0]) || unicode.IsPunct(more[0]) {
		return ""
	}
	return " "
}

func (m box) say(pasted bool) {
	select {
	case m.said <- wrote{m.written(), pasted}:
	default: // no daemon is reading, so none needs telling
	}
}

func (m box) View() string {
	state := ""
	switch {
	case m.mic == api.MicOn:
		state = paint("red", "● listening")
	case m.mic == api.MicTyping:
		state = paint("yellow", "… writing it down")
	case m.note != "":
		state = paint("red", clip(m.note, max(10, m.width-2)))
	}
	help := "enter start · alt-enter new line · ctrl-e editor · esc cancel"
	return " " + paint("bold", "new task") + " " + paint("colour242", "in "+m.where) + "\n " + state + "\n" +
		indent(m.area.View()) + "\n " + paint("colour242", clip(help, max(10, m.width-2)))
}

func indent(s string) string { return " " + strings.ReplaceAll(s, "\n", "\n ") }

func clip(s string, width int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	return string([]rune(s)[:width-1]) + "…"
}
