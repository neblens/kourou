package s3

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
)

const (
	connectTimeout       = 5 * time.Second
	callTimeout          = 20 * time.Second
	firstResponseTimeout = 10 * time.Second
	stallTimeout         = time.Minute
)

var (
	errStalled = errors.New("the storage stopped reading or answering")

	httpClient    = newHTTPClient(0)
	defaultLimits = limits{call: callTimeout, stall: stallTimeout, download: newHTTPClient(firstResponseTimeout)}
)

type limits struct {
	call, stall time.Duration
	download    aws.HTTPClient
}

func newHTTPClient(firstResponse time.Duration) aws.HTTPClient {
	return awshttp.NewBuildableClient().
		WithDialerOptions(func(d *net.Dialer) { d.Timeout = connectTimeout }).
		WithTransportOptions(func(t *http.Transport) {
			t.TLSHandshakeTimeout = connectTimeout
			t.ResponseHeaderTimeout = firstResponse
		}).
		Freeze()
}

type stallGuard struct {
	io.Reader
	timer *time.Timer
	limit time.Duration
}

func (g stallGuard) Read(p []byte) (int, error) {
	g.timer.Stop()
	defer g.timer.Reset(g.limit)
	return g.Reader.Read(p)
}

func guardStall(ctx context.Context, body io.Reader, limit time.Duration) (guarded context.Context, r io.Reader, stop func()) {
	guarded, cancel := context.WithCancelCause(ctx)
	timer := time.AfterFunc(limit, func() { cancel(errStalled) })
	return guarded, stallGuard{Reader: body, timer: timer, limit: limit}, func() { timer.Stop(); cancel(nil) }
}
