// Package ui is the terminal: output streams, color and yes/no questions.
package ui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

type Term struct {
	Out, Err io.Writer
	In       io.Reader
	Color    bool
	// Width is the terminal's width in columns; 0 when unknown or not a terminal, where long
	// lines are left alone.
	Width int
	// Interactive is true when questions can be answered. Without it every Confirm is "no":
	// unattended runs must opt in with -y.
	Interactive bool

	rd *bufio.Reader
}

// Stdio is the process's real terminal.
func Stdio() *Term {
	return &Term{Out: os.Stdout, Err: os.Stderr, In: os.Stdin,
		Color: colorEnabled(isTTY(os.Stdout), os.Getenv), Interactive: isTTY(os.Stdin),
		Width: termWidth(os.Stdout)}
}

// colorEnabled follows https://no-color.org: any non-empty NO_COLOR turns color off, as does
// TERM=dumb. Without a terminal there is no color either.
func colorEnabled(tty bool, getenv func(string) string) bool {
	return tty && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func (t *Term) Paint(s string, code int) string {
	if !t.Color {
		return s
	}
	return fmt.Sprintf("\033[%dm%s\033[0m", code, s)
}

func (t *Term) Bold(s string) string { return t.Paint(s, 1) }

func (t *Term) Printf(format string, a ...any) { fmt.Fprintf(t.Out, format, a...) }
func (t *Term) Println(a ...any)               { fmt.Fprintln(t.Out, a...) }
func (t *Term) Errorln(a ...any)               { fmt.Fprintln(t.Err, a...) }

// Confirm asks a yes/no question; anything but "y" (or no terminal) is no.
func (t *Term) Confirm(prompt string) bool {
	if !t.Interactive || t.In == nil {
		return false
	}
	if t.rd == nil {
		t.rd = bufio.NewReader(t.In)
	}
	if f, ok := t.In.(*os.File); ok {
		// Drop what reached the terminal before the question: an Enter pressed during a
		// build, or bytes the terminal sent to the program that just ran.
		flushInput(f)
		t.rd.Discard(t.rd.Buffered())
	}
	for {
		fmt.Fprintf(t.Out, "%s [y/N] ", prompt)
		line, err := t.rd.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return true
		case "", "n", "no":
			return false
		}
		if err != nil {
			return false
		}
		fmt.Fprintf(t.Out, "Answer y or n (got %q).\n", strings.TrimSpace(line))
	}
}
