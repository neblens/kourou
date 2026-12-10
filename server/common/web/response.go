package web

import (
	"io"
	"net/http"

	"github.com/felixge/httpsnoop"
)

type response struct {
	code    int
	bytes   int64
	failure error
}

func (res *response) track(w http.ResponseWriter) http.ResponseWriter {
	return httpsnoop.Wrap(w, httpsnoop.Hooks{
		WriteHeader: func(next httpsnoop.WriteHeaderFunc) httpsnoop.WriteHeaderFunc {
			return func(code int) {
				if res.code == 0 {
					res.code = code
				}
				next(code)
			}
		},
		Write: func(next httpsnoop.WriteFunc) httpsnoop.WriteFunc {
			return func(p []byte) (int, error) {
				n, err := next(p)
				res.wrote(int64(n), err)
				return n, err
			}
		},
		WriteString: func(next httpsnoop.WriteStringFunc) httpsnoop.WriteStringFunc {
			return func(s string) (int, error) {
				n, err := next(s)
				res.wrote(int64(n), err)
				return n, err
			}
		},
		ReadFrom: func(next httpsnoop.ReadFromFunc) httpsnoop.ReadFromFunc {
			return func(src io.Reader) (int64, error) {
				n, err := next(src)
				res.wrote(n, err)
				return n, err
			}
		},
	})
}

func (res *response) wrote(n int64, err error) {
	if res.code == 0 {
		res.code = http.StatusOK
	}
	res.bytes += n
	if err != nil && res.failure == nil {
		res.failure = err
	}
}

func (res *response) status() int {
	if res.code == 0 {
		return http.StatusOK
	}
	return res.code
}
