package guiro

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// server is a `guiro serve` process started by this SDK.
type server struct {
	bin       string
	cmd       *exec.Cmd
	url       string
	port      int
	pid       int
	token     string
	stateFile string
	stderr    *lineWriter
	done      chan struct{} // closed when the process has exited
	waitErr   error
}

type readyLine struct {
	Event     string `json:"event"`
	URL       string `json:"url"`
	Port      int    `json:"port"`
	PID       int    `json:"pid"`
	StateFile string `json:"state_file"`
}

// startServer runs `guiro serve --port P --exit-with <pid>` and waits for
// its ready line (contracts.md §10.1, §11.2).
func startServer(ctx context.Context, bin string, r *resolved, opts *Options) (*server, error) {
	port := r.port
	if r.freePort {
		port = 0
	}
	args := []string{"serve", "--port", strconv.Itoa(port), "--exit-with", strconv.Itoa(os.Getpid())}
	if opts.Fixture != "" {
		args = append(args, "--fixture", opts.Fixture)
	}
	args = append(args, opts.Args...)

	s := &server{bin: bin, done: make(chan struct{})}
	ready := make(chan string, 1)
	s.stderr = newLineWriter(60, opts.Log, nil)
	stdout := newLineWriter(4, nil, func(line string) {
		select {
		case ready <- line:
		default:
		}
	})
	// Not CommandContext: the server outlives the context of Start.
	s.cmd = exec.Command(bin, args...)
	if r.token != "" {
		// Not `--token`: every user of the computer sees a command line.
		s.cmd.Env = append(os.Environ(), "GUIRO_TOKEN="+r.token)
	}
	s.cmd.Stdout = stdout
	s.cmd.Stderr = s.stderr
	// Applications the server launches may inherit its pipes; do not let
	// them keep Wait from returning.
	s.cmd.WaitDelay = 2 * time.Second
	if err := s.cmd.Start(); err != nil {
		return nil, sdkError(CodeServerStartFailed, fmt.Sprintf("cannot run %s: %v", bin, err),
			"check that the file is a guiro binary for this OS and is executable, or set GUIRO_BIN", err)
	}
	go func() {
		s.waitErr = s.cmd.Wait()
		close(s.done)
	}()

	timer := time.NewTimer(r.startTO)
	defer timer.Stop()
	var line string
	select {
	case line = <-ready:
	case <-s.done:
		select { // the ready line and the exit may race
		case line = <-ready:
		default:
			return nil, s.exitError()
		}
	case <-timer.C:
		s.kill()
		return nil, sdkError(CodeServerStartFailed,
			fmt.Sprintf("%s serve printed no ready line in %v", bin, r.startTO),
			"raise GUIRO_START_TIMEOUT_MS if the machine is slow; server log: "+s.logTail(), nil)
	case <-ctx.Done():
		s.kill()
		return nil, sdkError(CodeServerStartFailed, "waiting for the server: "+ctx.Err().Error(), "", ctx.Err())
	}
	var rl readyLine
	if err := json.Unmarshal([]byte(line), &rl); err != nil || rl.Event != "listening" || rl.URL == "" {
		s.kill()
		return nil, sdkError(CodeServerStartFailed,
			fmt.Sprintf("%s serve printed %q instead of the ready line", bin, line),
			"is "+bin+" guiro "+Version+"? Set GUIRO_BIN to a matching binary", err)
	}
	s.url, s.port, s.pid, s.stateFile = strings.TrimRight(rl.URL, "/"), rl.Port, rl.PID, rl.StateFile
	s.token = r.token
	if s.token == "" && s.stateFile != "" {
		st, err := readStateFile(s.stateFile)
		if err != nil {
			s.kill()
			return nil, sdkError(CodeServerStartFailed, "cannot read the token of the started server: "+err.Error(),
				"pass Options.Token (or GUIRO_TOKEN) to give the server a token", err)
		}
		s.token = st.Token
	}
	return s, nil
}

// exitError explains a server that exited before it was ready. Its last
// stderr line is a §6 error (port_in_use, usage, ...).
func (s *server) exitError() *Error {
	code := -1
	if s.cmd.ProcessState != nil {
		code = s.cmd.ProcessState.ExitCode()
	}
	last := s.stderr.last()
	var w wireError
	if last != "" && json.Unmarshal([]byte(last), &w) == nil && w.Error != "" {
		e := w.toError(0)
		if e.Code == CodePortInUse {
			return e
		}
		return &Error{Code: CodeServerStartFailed, Cause: e,
			Message: fmt.Sprintf("%s serve exited with code %d", s.bin, code)}
	}
	return sdkError(CodeServerStartFailed, fmt.Sprintf("%s serve exited with code %d", s.bin, code),
		"server log: "+s.logTail(), s.waitErr)
}

func (s *server) logTail() string {
	t := s.stderr.tail()
	if t == "" {
		return "(empty)"
	}
	return t
}

func (s *server) kill() {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	<-s.done
}

// stop asks the server to shut down and kills it if it is still running
// after 5 s.
func (s *server) stop(ctx context.Context, c *Client) error {
	select {
	case <-s.done:
		return nil
	default:
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := c.call(sctx, http.MethodPost, "/v1/shutdown", nil, nil, 0)
	cancel()
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	select {
	case <-s.done:
		return nil
	case <-t.C:
		s.kill()
		if err != nil {
			return sdkError(CodeInternal, "the server did not stop on shutdown and was killed", "", err)
		}
		return nil
	}
}

// lineWriter splits a process stream into lines, keeps the last few and
// passes each to an optional writer and callback.
type lineWriter struct {
	mu    sync.Mutex
	keep  int
	lines []string
	buf   bytes.Buffer
	out   io.Writer
	each  func(string)
}

func newLineWriter(keep int, out io.Writer, each func(string)) *lineWriter {
	return &lineWriter{keep: keep, out: out, each: each}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.out != nil {
		_, _ = w.out.Write(p)
	}
	w.buf.Write(p)
	for {
		i := bytes.IndexByte(w.buf.Bytes(), '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf.Next(i+1)), "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		w.lines = append(w.lines, line)
		if len(w.lines) > w.keep {
			w.lines = w.lines[len(w.lines)-w.keep:]
		}
		if w.each != nil {
			w.each(line)
		}
	}
	return len(p), nil
}

func (w *lineWriter) last() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if rest := strings.TrimSpace(w.buf.String()); rest != "" {
		return rest
	}
	if len(w.lines) == 0 {
		return ""
	}
	return w.lines[len(w.lines)-1]
}

func (w *lineWriter) tail() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	lines := w.lines
	if len(lines) > 10 {
		lines = lines[len(lines)-10:]
	}
	s := strings.Join(lines, "\n")
	if rest := strings.TrimSpace(w.buf.String()); rest != "" {
		s += "\n" + rest
	}
	return strings.TrimSpace(s)
}
