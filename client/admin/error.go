package admin

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
)

type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

func answerError(res *http.Response) *Error {
	var body struct {
		Error string `json:"error"`
	}
	if json.NewDecoder(res.Body).Decode(&body) != nil {
		body.Error = ""
	}
	return &Error{Status: res.StatusCode, Message: cmp.Or(body.Error, http.StatusText(res.StatusCode), fmt.Sprintf("status %d", res.StatusCode))}
}
