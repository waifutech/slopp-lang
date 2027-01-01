package slopp

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

// The interactive REPL uses golang.org/x/term's line editor: left/right,
// Home/End, Backspace/Delete, Up/Down history, Ctrl-A/E/K/U/W, Ctrl-L.
// The terminal is in raw mode only while a line is being read, so script
// output and @input behave normally in between.

// errCancelled reports Ctrl-C: drop the entry being typed.
var errCancelled = errors.New("cancelled")

// cancelKey is what Ctrl-C is turned into before x/term sees it (x/term
// treats Ctrl-C like Ctrl-D and keeps the half-typed line). BEL (Ctrl-G)
// reaches the AutoCompleteCallback, which clears the line and flags the
// cancel; the following Enter ends the read.
const cancelKey = 0x07

type lineEditor struct {
	fd        int
	t         *term.Terminal
	out       io.Writer
	cancelled bool
}

// newLineEditor returns an editor when in and out are terminals.
func newLineEditor(in io.Reader, out io.Writer) (*lineEditor, bool) {
	inf, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(inf.Fd())) {
		return nil, false
	}
	outf, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(outf.Fd())) {
		return nil, false
	}
	e := &lineEditor{fd: int(inf.Fd()), out: out}
	e.t = term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{ctrlCReader{inf}, out}, "> ")
	e.t.AutoCompleteCallback = func(line string, pos int, key rune) (string, int, bool) {
		if key == cancelKey {
			e.cancelled = true
			return "", 0, true
		}
		return "", 0, false
	}
	return e, true
}

func (e *lineEditor) readLine(prompt string) (string, error) {
	w, h, err := term.GetSize(e.fd)
	if err != nil || w <= 0 || h <= 0 {
		w, h = 80, 24 // size unknown (some ptys report 0x0)
	}
	e.t.SetSize(w, h)
	e.t.SetPrompt(prompt)
	old, err := term.MakeRaw(e.fd)
	if err != nil {
		return "", err
	}
	line, err := e.t.ReadLine()
	term.Restore(e.fd, old)
	if e.cancelled {
		e.cancelled = false
		return "", errCancelled
	}
	if err == io.EOF {
		fmt.Fprintln(e.out)
	}
	return line, err
}

func (e *lineEditor) close() {}

// ctrlCReader turns each Ctrl-C byte into cancelKey + Enter.
type ctrlCReader struct{ r io.Reader }

func (c ctrlCReader) Read(p []byte) (int, error) {
	if len(p) < 2 {
		return c.r.Read(p)
	}
	buf := make([]byte, len(p)/2)
	n, err := c.r.Read(buf)
	j := 0
	for _, b := range buf[:n] {
		if b == 3 {
			p[j], p[j+1] = cancelKey, '\r'
			j += 2
			continue
		}
		p[j] = b
		j++
	}
	return j, err
}
