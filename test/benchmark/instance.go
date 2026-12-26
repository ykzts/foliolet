package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// instance is a Foliolet process with its own in-memory database and port.
type instance struct {
	cmd     *exec.Cmd
	address string
	client  *http.Client
}

// launch starts a process and returns the time until it reports its address.
func launch(ctx context.Context, binary, seedDirectory, webhookFile string) (*instance, time.Duration, error) {
	cmd := exec.CommandContext(ctx, binary, "serve", "--seed", seedDirectory, "--webhooks", webhookFile, "--addr", "127.0.0.1:0")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, 0, fmt.Errorf("start Foliolet: %w", err)
	}
	line, readErr := bufio.NewReader(stdout).ReadString('\n')
	elapsed := time.Since(started)
	// Without a proxy setting, the transport always connects directly.
	process := &instance{cmd: cmd, client: &http.Client{Transport: &http.Transport{}}}
	address, found := strings.CutPrefix(strings.TrimSpace(line), "FOLIOLET_ADDR=")
	if readErr != nil || !found {
		process.stop()
		return nil, 0, fmt.Errorf("Foliolet did not report its address: %w", errors.Join(readErr, ctx.Err()))
	}
	process.address = address
	return process, elapsed, nil
}

// stop discards the process. Its state is only in memory.
func (i *instance) stop() {
	i.client.CloseIdleConnections()
	_ = i.cmd.Process.Kill()
	_ = i.cmd.Wait()
}

type memory struct {
	resident, peak int64
}

// memory reads the current and highest RSS in bytes. Both are zero on systems
// other than Linux.
func (i *instance) memory() (memory, error) {
	content, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", i.cmd.Process.Pid))
	if errors.Is(err, os.ErrNotExist) {
		return memory{}, nil
	}
	if err != nil {
		return memory{}, err
	}
	var usage memory
	for line := range strings.Lines(string(content)) {
		name, value, _ := strings.Cut(line, ":")
		var target *int64
		switch name {
		case "VmRSS":
			target = &usage.resident
		case "VmHWM":
			target = &usage.peak
		default:
			continue
		}
		kibibytes, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(value), " kB"), 10, 64)
		if err != nil {
			return memory{}, fmt.Errorf("read %s: %w", name, err)
		}
		*target = kibibytes * 1024
	}
	return usage, nil
}

type response struct {
	header  http.Header
	body    []byte
	elapsed time.Duration
}

// send measures one request until the client has read the whole response.
func (i *instance) send(ctx context.Context, method, path string, header map[string]string, body []byte) (response, error) {
	request, err := http.NewRequestWithContext(ctx, method, "http://"+i.address+path, bytes.NewReader(body))
	if err != nil {
		return response{}, err
	}
	for name, value := range header {
		request.Header.Set(name, value)
	}
	started := time.Now()
	reply, err := i.client.Do(request)
	if err != nil {
		return response{}, err
	}
	defer reply.Body.Close()
	content, err := io.ReadAll(reply.Body)
	elapsed := time.Since(started)
	if err != nil {
		return response{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if reply.StatusCode != http.StatusOK && reply.StatusCode != http.StatusNoContent {
		return response{}, fmt.Errorf("%s %s: unexpected HTTP %d: %s", method, path, reply.StatusCode, content)
	}
	return response{header: reply.Header, body: content, elapsed: elapsed}, nil
}

type arrival struct {
	at      time.Time
	payload []byte
	release chan struct{}
}

// receiver holds every webhook request until the benchmark releases it.
type receiver struct {
	server   *http.Server
	url      string
	arrivals chan arrival
}

func listen() (*receiver, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	target := &receiver{url: "http://" + listener.Addr().String(), arrivals: make(chan arrival)}
	target.server = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := arrival{at: time.Now(), release: make(chan struct{})}
		var err error
		if current.payload, err = io.ReadAll(r.Body); err != nil {
			return
		}
		select {
		case target.arrivals <- current:
		case <-r.Context().Done():
			return
		}
		select {
		case <-current.release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})}
	go func() { _ = target.server.Serve(listener) }()
	return target, nil
}

func (target *receiver) close() { _ = target.server.Close() }

// configure writes a subscription to published entries.
func (target *receiver) configure(path string) error {
	content, err := json.Marshal([]map[string]any{{
		"name": "benchmark", "url": target.url,
		"topics":    []string{"ContentManagement.Entry.publish"},
		"timeoutMs": webhookTimeout.Milliseconds(),
	}})
	if err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o600)
}
