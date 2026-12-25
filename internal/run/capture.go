package run

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// maxHeld is how many bytes of output tok holds in memory. Shortening more than that could take
// longer than the command itself. It is a variable for tests.
var maxHeld = 8 << 20

// Streamed is how many bytes of a command's output went on to tok's own stdout and stderr as they
// came. It is above zero only for a command that printed more than maxHeld. Nothing is left to
// show then.
var Streamed int

// output holds what a command prints on stdout and stderr.
type output struct {
	mu       sync.Mutex
	out, err strings.Builder
	taken    bool
}

// take returns what has come so far. Anything later is dropped.
func (o *output) take() (stdout, stderr string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.taken = true
	return o.out.String(), o.err.String()
}

// stream is one of the two streams of an output.
type stream struct {
	*output
	held *strings.Builder
	to   *os.File // where it goes once there is too much to hold
}

func (s stream) Write(p []byte) (int, error) {
	s.mu.Lock()
	switch {
	case s.taken:
	case Streamed > 0:
		Streamed += len(p)
		s.mu.Unlock()
		return s.to.Write(p)
	default:
		s.held.Write(p)
		if size := s.out.Len() + s.err.Len(); size > maxHeld {
			// Where this fails, the next write fails as well.
			_, _ = io.WriteString(os.Stdout, s.out.String())
			_, _ = io.WriteString(os.Stderr, s.err.String())
			s.out.Reset()
			s.err.Reset()
			Streamed = size
		}
	}
	s.mu.Unlock()
	return len(p), nil
}

// pipe carries what a command writes to tok.
type pipe struct {
	r, w *os.File
	end  chan struct{} // closed when nothing more will come
}

func newPipe() (pipe, error) {
	r, w, err := os.Pipe()
	return pipe{r, w, make(chan struct{})}, err
}

// passTo copies what comes through to w. When w refuses it, the command gets a broken pipe.
func (p pipe) passTo(w io.Writer) {
	_, _ = io.Copy(w, p.r)
	p.r.Close()
	close(p.end)
}

// lateOutput is how long tok waits for the rest of the output after a command has ended.
const lateOutput = 2 * time.Second

// stillOpen returns the pipes that another program still holds after that time, such as a server
// which the command has started.
func stillOpen(pipes ...pipe) (open []pipe) {
	late := make(chan struct{})
	defer time.AfterFunc(lateOutput, func() { close(late) }).Stop()
	for _, p := range pipes {
		select {
		case <-p.end:
		case <-late:
		}
		select {
		case <-p.end: // it may have ended as well when the time is up
		default:
			open = append(open, p)
		}
	}
	return open
}

// Drain is the command line of a program that reads its stdin to the end. main sets it to a
// command of tok's own.
var Drain []string

// keepReading leaves a pipe to a program of its own, because tok is about to exit. A server that
// writes to a pipe which nobody reads from would stop with an error.
func keepReading(p pipe) {
	if len(Drain) == 0 {
		return
	}
	c := exec.Command(Drain[0], Drain[1:]...)
	c.Stdin, c.Dir, c.SysProcAttr = p.r, os.TempDir(), inBackground
	if err := c.Start(); err != nil {
		util.AppendErrorLog("run.drain", err)
	}
}
