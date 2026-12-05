package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	apiBase      = "http://docker/v1.45"
	maxStderr    = 1 << 20
	maxError     = 4 << 10
	removeTime   = 30 * time.Second
	cannotRun    = 125
	notRunnable  = 126
	notFound     = 127
	killed       = 137
	terminated   = 143
	runnerLabel  = "kourou.runner"
	nobody       = "65534:65534"
	nanosPerCPU  = 1_000_000_000
	stderrStream = 2
	frameHeader  = 8
	logMaxSize   = "1m"
)

type Engine struct {
	client *http.Client
	image  string
	volume string
	user   string
}

func New(socket, image, volume string) *Engine {
	var dialer net.Dialer
	user := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	if os.Getuid() == 0 {
		user = nobody
	}
	return &Engine{image: image, volume: volume, user: user, client: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
	}}}
}

type logConfig struct {
	Type   string
	Config map[string]string
}

type volumeOptions struct {
	Subpath string
}

type mount struct {
	Type          string
	Source        string
	Target        string
	ReadOnly      bool
	VolumeOptions volumeOptions
}

type hostConfig struct {
	Mounts         []mount
	NetworkMode    string
	ReadonlyRootfs bool
	CapDrop        []string
	SecurityOpt    []string
	Memory         int64
	MemorySwap     int64
	NanoCpus       int64
	PidsLimit      int64
	LogConfig      logConfig
}

type containerConfig struct {
	Image           string
	User            string
	Labels          map[string]string
	NetworkDisabled bool
	HostConfig      hostConfig
}

func (e *Engine) Run(ctx context.Context, job string, limits model.Limits) error {
	err := e.run(ctx, job, limits)
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("run %s: %w", e.image, ctx.Err())
	}
	return err
}

func (e *Engine) run(ctx context.Context, job string, limits model.Limits) error {
	id, err := e.create(ctx, job, limits)
	if err != nil {
		return err
	}
	// shortcut: a runner left by a crashed worker stays until removed by hand, prune containers labelled kourou.runner once that happens.
	defer e.remove(ctx, id)
	if err := e.call(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil); err != nil {
		return err
	}
	var exit struct {
		StatusCode int
		Error      *struct{ Message string }
	}
	if err := e.call(ctx, http.MethodPost, "/containers/"+id+"/wait", nil, &exit); err != nil {
		return err
	}
	if exit.Error != nil && exit.Error.Message != "" {
		return fmt.Errorf("wait for runner: %s", exit.Error.Message)
	}
	if exit.StatusCode == 0 {
		return nil
	}
	var inspected struct{ State struct{ OOMKilled bool } }
	if err := e.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, &inspected); err != nil {
		return err
	}
	if inspected.State.OOMKilled {
		return fmt.Errorf("%w: over its memory limit", model.ErrRunnerFailed)
	}
	if slices.Contains([]int{cannotRun, notRunnable, notFound, killed, terminated}, exit.StatusCode) {
		return fmt.Errorf("runner stopped by the install with status %d", exit.StatusCode)
	}
	stderr, err := e.stderr(ctx, id)
	if err != nil {
		return err
	}
	return model.RunnerStopped(exit.StatusCode, stderr)
}

func (e *Engine) create(ctx context.Context, job string, limits model.Limits) (string, error) {
	config := containerConfig{
		Image:           e.image,
		User:            e.user,
		Labels:          map[string]string{runnerLabel: "true"},
		NetworkDisabled: true,
		HostConfig: hostConfig{
			Mounts: []mount{
				{Type: "volume", Source: e.volume, Target: "/in", ReadOnly: true, VolumeOptions: volumeOptions{Subpath: job + "/in"}},
				{Type: "volume", Source: e.volume, Target: "/out", VolumeOptions: volumeOptions{Subpath: job + "/out"}},
			},
			NetworkMode:    "none",
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges"},
			Memory:         limits.Memory,
			MemorySwap:     limits.Memory,
			NanoCpus:       limits.CPUs * nanosPerCPU,
			PidsLimit:      limits.Pids,
			LogConfig:      logConfig{Type: "json-file", Config: map[string]string{"max-size": logMaxSize}},
		},
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := e.call(ctx, http.MethodPost, "/containers/create", config, &created); err != nil {
		return "", err
	}
	return created.ID, nil
}

func (e *Engine) stderr(ctx context.Context, id string) ([]byte, error) {
	req, err := newRequest(ctx, http.MethodGet, "/containers/"+id+"/logs?stderr=1", nil)
	if err != nil {
		return nil, err
	}
	res, err := e.send(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	stderr := &capped{limit: maxStderr}
	if err := demux(res.Body, stderr); err != nil {
		return nil, fmt.Errorf("read runner stderr: %w", err)
	}
	return stderr.buf.Bytes(), nil
}

func demux(r io.Reader, stderr io.Writer) error {
	var header [frameHeader]byte
	for {
		if _, err := io.ReadFull(r, header[:]); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		w := io.Discard
		if header[0] == stderrStream {
			w = stderr
		}
		if _, err := io.CopyN(w, r, int64(binary.BigEndian.Uint32(header[4:]))); err != nil {
			return err
		}
	}
}

type capped struct {
	buf   bytes.Buffer
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	c.buf.Write(p[:min(len(p), max(0, c.limit-c.buf.Len()))])
	return len(p), nil
}

func (e *Engine) remove(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTime)
	defer cancel()
	if err := e.call(ctx, http.MethodDelete, "/containers/"+id+"?force=1", nil, nil); err != nil {
		slog.Error("remove runner", "id", id, "error", err)
	}
}

func (e *Engine) call(ctx context.Context, method, path string, body, into any) error {
	req, err := newRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	res, err := e.send(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if into == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(into); err != nil {
		return fmt.Errorf("decode docker %s %s: %w", method, path, err)
	}
	return nil
}

func newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode docker %s %s: %w", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, apiBase+path, reader)
	if err != nil {
		return nil, fmt.Errorf("docker %s %s: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (e *Engine) send(req *http.Request) (*http.Response, error) {
	res, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker %s %s: %w", req.Method, req.URL.Path, err)
	}
	if res.StatusCode >= http.StatusBadRequest {
		defer func() { _ = res.Body.Close() }()
		message, _ := io.ReadAll(io.LimitReader(res.Body, maxError))
		return nil, fmt.Errorf("docker %s %s: %s: %s", req.Method, req.URL.Path, res.Status, bytes.TrimSpace(message))
	}
	return res, nil
}
