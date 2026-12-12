package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestReview13SIGTERM(t *testing.T) {
	if os.Getenv("FEDISPAN_SIGNAL_CHILD") == "serve" {
		os.Args = []string{"fedispan", "init"}
		if err := run(); err != nil {
			t.Fatal(err)
		}
		os.Args = []string{"fedispan", "serve"}
		if err := run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires disposable Redis")
	}
	dir := t.TempDir()
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	local := listener.Addr().String()
	listener.Close()
	data, err := json.Marshal(map[string]any{"listen": local, "base_url": "https://relay.example", "redis_addr": addr, "redis_prefix": fmt.Sprintf("signal-%d", time.Now().UnixNano()), "workers": 1})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestReview13SIGTERM$")
	cmd.Dir = dir
	cmd.Env = []string{"FEDISPAN_SIGNAL_CHILD=serve"}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	for {
		select {
		case err := <-exited:
			t.Fatal("early shutdown", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+local+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "relay.example"
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
	}
	if err = cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err = <-exited; err != nil {
		t.Fatal("shutdown failed", err)
	}
	if conn, err := net.DialTimeout("tcp", local, time.Second); err == nil {
		conn.Close()
		t.Fatal("listener remains open")
	}
}
