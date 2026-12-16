package dev

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/BawNer/welsip/pkg/compiler"
)

// Options configures `welsip dev`.
type Options struct {
	ProjectDir string
	Addr       string
}

type childProc struct {
	cmd    *exec.Cmd
	addr   string
	result *compiler.CompileResult
}

// Run starts the incremental compiler, watcher, and zero-downtime DevProxy.
func Run(ctx context.Context, opts Options) error {
	cfg, err := compiler.LoadConfig(opts.ProjectDir)
	if err != nil {
		return err
	}
	listenAddr := opts.Addr
	if listenAddr == "" {
		listenAddr = cfg.Addr
	}

	dt := NewDevTools()
	proxy := NewDevProxy()
	proxy.SetDevTools(dt)
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           proxy,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		slog.Info("welsip dev proxy listening", "addr", listenAddr, "devtools", "http://localhost"+listenAddr+"/_welsip/devtools")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("dev proxy error", "err", err)
		}
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	var current *childProc
	defer func() {
		if current != nil {
			stopChild(current)
		}
	}()

	reload := func(reason string) {
		start := time.Now()
		slog.Info("welsip dev rebuilding", "reason", reason)
		proxy.SetReloading()
		dt.SetReloading(reason)

		next, err := compileAndStart(ctx, opts.ProjectDir, cfg.OutDir)
		elapsed := time.Since(start).Milliseconds()
		if err != nil {
			slog.Error("welsip dev reload failed", "err", err)
			proxy.AbortReload(err)
			dt.SetError(err, elapsed, reason)
			return
		}

		u, _ := url.Parse("http://" + next.addr)
		proxy.SwapTarget(u)
		dt.SetReady(next.result.Project, elapsed, next.result.Stats, reason)
		if current != nil {
			stopChild(current)
		}
		current = next
		slog.Info("welsip dev ready", "elapsed_ms", elapsed, "upstream", next.addr)
	}

	// Initial build & start
	reload("initial build")

	// Watch loop
	Watch(ctx, opts.ProjectDir, 150*time.Millisecond, func(files []string) {
		reload(fmt.Sprintf("changed %v", files))
	})

	return nil
}

func compileAndStart(ctx context.Context, projectDir, outDir string) (*childProc, error) {
	res, err := compiler.Compile(projectDir)
	if err != nil {
		return nil, err
	}

	binPath := filepath.Join(projectDir, ".welsip", "bin", "server")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		return nil, err
	}

	pkgTarget := "./" + filepath.ToSlash(filepath.Join(outDir, "cmd/server"))
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", binPath, pkgTarget)
	buildCmd.Dir = projectDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("go build failed: %w\n%s", err, string(out))
	}

	port, err := freePort()
	if err != nil {
		return nil, err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	cmd := exec.Command(binPath)
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), "WELSIP_ADDR="+addr)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start server: %w", err)
	}

	if err := waitForHealth(ctx, addr, 5*time.Second); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}

	return &childProc{cmd: cmd, addr: addr, result: res}, nil
}

func waitForHealth(ctx context.Context, addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 200 * time.Millisecond}
	healthURL := "http://" + addr + "/_welsip/health"

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		resp, err := client.Get(healthURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("server at %s did not become healthy within %s", addr, timeout)
}

func stopChild(c *childProc) {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return
	}
	_ = c.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() {
		done <- c.cmd.Wait()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
		<-done
	}
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
