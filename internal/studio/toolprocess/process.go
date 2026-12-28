// Package toolprocess owns Studio tool processes and their private stdio streams.
package toolprocess

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type stdio struct{ in, out *os.File }

func (s stdio) Read(p []byte) (int, error)  { return s.out.Read(p) }
func (s stdio) Write(p []byte) (int, error) { return s.in.Write(p) }
func (s stdio) Close() error {
	_ = s.in.Close()
	return s.out.Close()
}

// Process owns an adapter or language server and the processes it starts.
type Process struct {
	stream stdio
	kill   func()
	done   chan struct{}
	err    error // published by done
}

// Config names an explicitly selected local executable, without a shell.
type Config struct {
	Command string
	Args    []string
	Dir     string
	Env     []string
}

func Start(config Config) (*Process, error) {
	if !filepath.IsAbs(config.Command) || !filepath.IsAbs(config.Dir) {
		return nil, errors.New("tool requires absolute executable and working directory paths")
	}
	childIn, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer childIn.Close()
	out, childOut, err := os.Pipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	defer childOut.Close()
	stream := stdio{in, out}
	cmd := exec.Command(config.Command, config.Args...)
	cmd.Dir, cmd.Env = config.Dir, toolEnvironment(config.Env)
	cmd.Stdin, cmd.Stdout = childIn, childOut
	// Child stderr is not protocol data. Discard it instead of putting
	// potentially sensitive tool output in the Studio log.
	cmd.Stderr, cmd.WaitDelay = io.Discard, time.Second
	kill, err := startProcess(cmd)
	if err != nil {
		stream.Close()
		return nil, err
	}
	p := &Process{stream: stream, kill: kill, done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		p.kill() // also ends any descendants left after natural exit
		close(p.done)
	}()
	return p, nil
}

func (p *Process) Read(data []byte) (int, error)  { return p.stream.Read(data) }
func (p *Process) Write(data []byte) (int, error) { return p.stream.Write(data) }
func (p *Process) Done() <-chan struct{}          { return p.done }

// Wait reports the process exit after it has been reaped.
func (p *Process) Wait() error { <-p.done; return p.err }

// Close ends the tool and its owned descendants, then reaps it. It does not
// signal an unrelated process that a tool may have attached to.
func (p *Process) Close() error {
	p.kill()
	err := p.stream.Close()
	<-p.done
	return err
}

func toolEnvironment(extra []string) []string {
	env := make([]string, 0, 16+len(extra))
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(key) {
		case "PATH", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "WINDIR",
			"TEMP", "TMP", "TMPDIR", "LANG", "LC_ALL", "XDG_CACHE_HOME", "XDG_CONFIG_HOME":
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}
