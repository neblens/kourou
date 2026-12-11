package admin

import (
	"net/http"
	"time"

	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/server/common/web"
)

const maxCertificateBody = 32 << 10

type certificateRequest struct {
	Certificate string `json:"certificate"`
}

func (a routes) registerOperator(w http.ResponseWriter, r *http.Request) error {
	var req certificateRequest
	if err := web.DecodeJSONUpTo(w, r, &req, maxCertificateBody); err != nil {
		return err
	}
	name, fingerprint, err := operator.CheckCertificate([]byte(req.Certificate), a.clientCAs, time.Now())
	if err != nil {
		return err
	}
	o, err := a.Operators.Register(r.Context(), name, fingerprint)
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusCreated, o)
	return nil
}

func (a routes) listOperators(w http.ResponseWriter, r *http.Request) error {
	list, err := a.Operators.List(r.Context())
	if err != nil {
		return err
	}
	web.WriteJSON(w, r, http.StatusOK, list)
	return nil
}

func (a routes) revokeOperator(w http.ResponseWriter, r *http.Request) error {
	if err := operator.Revoke(r.Context(), a.Operators, r.PathValue("name"), operator.Fingerprint(r.TLS.PeerCertificates[0].Raw)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
