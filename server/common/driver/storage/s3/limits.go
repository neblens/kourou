package s3

import (
	"context"
	"errors"
	"fmt"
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

	maxAnswerBytes   = 64 << 10
	maxUploadIDBytes = 1 << 10
	maxETagBytes     = 128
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
	transport := awshttp.NewBuildableClient().
		WithDialerOptions(func(d *net.Dialer) { d.Timeout = connectTimeout }).
		WithTransportOptions(func(t *http.Transport) {
			t.TLSHandshakeTimeout = connectTimeout
			t.ResponseHeaderTimeout = firstResponse
			t.MaxResponseHeaderBytes = maxAnswerBytes
		}).
		GetTransport()
	// a storage location's server may belong to a client, so it never sends Kourou elsewhere
	return &http.Client{
		Transport:     cappedAnswers{transport},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type cappedAnswers struct{ http.RoundTripper }

func (c cappedAnswers) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := c.RoundTripper.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	streamed := req.Method == http.MethodGet && res.StatusCode >= http.StatusOK && res.StatusCode < http.StatusMultipleChoices
	if !streamed {
		res.Body = http.MaxBytesReader(nil, res.Body, maxAnswerBytes)
	}
	return res, nil
}

func bounded(name, value string, most int) (string, error) {
	if len(value) > most {
		return "", fmt.Errorf("%s of %d bytes, larger than %d", name, len(value), most)
	}
	return value, nil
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
