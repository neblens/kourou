package admin

import (
	"net/http"
	"testing"

	"go.opentelemetry.io/otel/log/logtest"
)

func TestAccessRecordNamesTheClientCertificateSubject(t *testing.T) {
	p := newPKI(t)
	logs := logtest.NewRecorder()
	p.cfg.Logs = logs
	server := startServer(t, p.cfg)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: p.clientConfig(&p.client)}}
	t.Cleanup(client.CloseIdleConnections)

	res, err := client.Get(server.URL + "/admin/organisations")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()

	var subjects []string
	for _, records := range logs.Result() {
		for _, r := range records {
			if r.Body.AsString() != "request" {
				continue
			}
			for _, kv := range r.Attributes {
				if kv.Key == "client_cert" {
					subjects = append(subjects, kv.Value.AsString())
				}
			}
		}
	}
	if want := p.client.cert.Subject.String(); len(subjects) != 1 || subjects[0] != want {
		t.Fatalf("client_cert in access records = %v, want [%s]", subjects, want)
	}
}
