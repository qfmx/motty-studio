package delve

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"motty/internal/studio/dap"
)

// Never take a PID from the environment. Even the crash probe only ever
// debugs a disposable child built and started by this test.
func TestDelveDetachSafety(t *testing.T) {
	command := os.Getenv("STUDIO_TEST_DLV")
	if command == "" {
		t.Skip("set STUDIO_TEST_DLV")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "heartbeat.exe")
	if out, err := exec.Command("go", "build", "-gcflags=all=-N -l", "-o", exe, "./testdata/heartbeat").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	cfg, err := New(command, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"paused", "running", "inspect", "cancel", "crash"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, exe)
			stdout, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { child.Process.Kill(); child.Wait() }()
			beat := make(chan byte, 1)
			go func() {
				defer close(beat)
				var b [1]byte
				for {
					if _, err := io.ReadFull(stdout, b[:]); err != nil {
						return
					}
					select {
					case beat <- b[0]:
					default:
					}
				}
			}()
			alive := func() bool {
				select {
				case _, ok := <-beat:
					return ok
				case <-time.After(3 * time.Second):
					return false
				}
			}
			if !alive() {
				t.Fatal("no initial heartbeat")
			}
			targets, err := cfg.Processes(ctx, uint32(child.Process.Pid))
			if err != nil || len(targets) != 1 {
				t.Fatal(targets, err)
			}
			target := targets[0]
			rounds := 1
			if mode == "paused" || mode == "running" {
				rounds = 10
			}
			for i := 0; i < rounds; i++ {
				stream, err := cfg.connect(ctx)
				if err != nil {
					t.Fatal(err)
				}
				wake := make(chan struct{}, 1)
				var sets []dap.SourceBreakpoints
				if mode == "inspect" {
					source, err := filepath.Abs("testdata/heartbeat/main.go")
					if err != nil {
						t.Fatal(err)
					}
					sets = []dap.SourceBreakpoints{{Path: source, Points: []dap.SourceBreakpoint{{Line: 11}}}}
				}
				s, err := cfg.attachLocal(ctx, stream, target, sets, func() {
					select {
					case wake <- struct{}{}:
					default:
					}
				})
				if err != nil {
					stream.Close()
					t.Fatal(err)
				}
				for {
					st := s.Snapshot()
					if st.Phase == dap.Failed || st.Phase == dap.Ended {
						t.Fatalf("attach: %+v", st)
					}
					if mode == "cancel" && st.Phase == dap.Configuring {
						break
					}
					if st.Configured && st.Stop != nil {
						break
					}
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-wake:
					}
				}
				if mode == "inspect" {
					old := s.Snapshot().Stop
					if err := s.Control(ctx, dap.Continue, old.ThreadID); err != nil {
						t.Fatal(err)
					}
					for {
						st := s.Snapshot()
						if st.Stop != nil && st.Stop.ID != old.ID {
							stack, err := s.StackTrace(ctx, st.Stop.ID, st.Stop.ThreadID, 0)
							if err != nil || len(stack.Items) == 0 || stack.Items[0].Line != 11 {
								t.Fatal(st, stack, err)
							}
							v, err := s.Evaluate(ctx, st.Stop.ID, stack.Items[0].ID, "tick", "watch")
							if err != nil || v.Type != "int" {
								t.Fatal(v, err)
							}
							break
						}
						select {
						case <-ctx.Done():
							t.Fatal(ctx.Err())
						case <-wake:
						}
					}
				}
				if mode == "running" {
					if err := s.Control(ctx, dap.Continue, s.Snapshot().Stop.ThreadID); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "crash" {
					stream.process.Close()
				}
				if err := s.Close(ctx); err != nil {
					t.Fatal(err)
				}
				if mode != "crash" && s.Snapshot().Phase != dap.Ended {
					t.Fatal(s.Snapshot())
				}
				select {
				case <-stream.process.Done():
				default:
					t.Fatal("Delve still running")
				}
				if current, err := cfg.process(target.PID); err != nil || current != target || !alive() || !alive() {
					if mode == "crash" {
						if AttachBlocker() == "" {
							t.Fatal("unsafe attach enabled")
						}
						t.Log("UNSAFE: heartbeat lost on adapter job close; keep Attach disabled")
						return
					}
					t.Fatal("heartbeat not restored")
				}
			}
			t.Logf("heartbeat resumed after %d %s detach(es)", rounds, mode)
		})
	}
}
