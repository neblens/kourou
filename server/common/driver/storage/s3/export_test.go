package s3

import "time"

func (b *Bucket) WithLimits(call, stall, firstResponse time.Duration) *Bucket {
	return &Bucket{name: b.name, client: b.client, limits: limits{call: call, stall: stall, download: newHTTPClient(firstResponse)}}
}
