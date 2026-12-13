package admin

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/operator"
)

type operatorAdmin struct {
	pki
	url string
}

func newOperatorAdmin(t *testing.T) operatorAdmin {
	t.Helper()
	p := newPKI(t)
	return operatorAdmin{p, startServer(t, p.cfg).URL}
}

func (a operatorAdmin) as(t *testing.T, client issued) testAdmin {
	t.Helper()
	return a.adminAs(t, a.url, client)
}

func certPEM(i ...issued) string {
	var out []byte
	for _, cert := range i {
		out = append(out, pem.EncodeToMemory(certBlock(cert))...)
	}
	return string(out)
}

func (a operatorAdmin) registerOperator(t *testing.T, certificate string) response {
	t.Helper()
	return a.as(t, a.client).call(t, http.MethodPost, "/admin/operators", map[string]string{"certificate": certificate})
}

func (a operatorAdmin) listed(t *testing.T, name string) []operator.Operator {
	t.Helper()
	all := listAll[operator.Operator](t, a.as(t, a.client), "/admin/operators")
	return slices.DeleteFunc(all, func(o operator.Operator) bool { return o.Name != name })
}

func TestOnlyARegisteredUnrevokedCertificateIsServed(t *testing.T) {
	a := newOperatorAdmin(t)
	bob := a.ca.issueClient(t, mldsaKey(t))
	a.register(t, bob)
	wantStatus(t, a.as(t, bob).call(t, http.MethodGet, "/admin/organizations", nil), http.StatusOK)

	unregistered := a.as(t, a.ca.issueClient(t, mldsaKey(t))).call(t, http.MethodGet, "/admin/organizations", nil)
	wantStatus(t, a.as(t, a.client).call(t, http.MethodDelete, "/admin/operators/"+bob.cert.Subject.CommonName, nil), http.StatusNoContent)
	revoked := a.as(t, bob).call(t, http.MethodGet, "/admin/organizations", nil)

	for _, res := range []response{unregistered, revoked} {
		if res.status != http.StatusUnauthorized || len(res.body) != 0 {
			t.Fatalf("answer = %d %q, want 401 with an empty body", res.status, res.body)
		}
	}
}

func TestRegisteredOperatorAnswersItsWholeShapeAndIsListed(t *testing.T) {
	a := newOperatorAdmin(t)
	bob := a.ca.issueClient(t, mldsaKey(t))
	name := bob.cert.Subject.CommonName

	res := a.registerOperator(t, certPEM(bob))

	wantStatus(t, res, http.StatusCreated)
	got := decode[map[string]any](t, res)
	createdAt, _ := got["created_at"].(string)
	want := map[string]any{"name": name, "fingerprint": operator.Fingerprint(bob.cert.Raw), "created_at": createdAt, "revoked_at": nil}
	if _, err := time.Parse(time.RFC3339Nano, createdAt); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("operator = %v, want %v with a creation time", got, want)
	}
	if listed := a.listed(t, name); len(listed) != 1 || listed[0].Fingerprint != want["fingerprint"] {
		t.Fatalf("listed = %+v, want the registered operator", listed)
	}
}

func TestRegisteringTheSameCertificateTwiceSucceedsWithoutADuplicate(t *testing.T) {
	a := newOperatorAdmin(t)
	bob := a.ca.issueClient(t, mldsaKey(t))
	wantStatus(t, a.registerOperator(t, certPEM(bob)), http.StatusCreated)

	wantStatus(t, a.registerOperator(t, certPEM(bob)), http.StatusCreated)

	if listed := a.listed(t, bob.cert.Subject.CommonName); len(listed) != 1 {
		t.Fatalf("listed = %+v, want one operator", listed)
	}
}

func TestCertificatesThatCannotNameAnOperatorAreRefused(t *testing.T) {
	a := newOperatorAdmin(t)
	leaf := func(usage x509.ExtKeyUsage, notAfter time.Time) issued {
		return issue(t, &a.ca, mldsaKey(t), &x509.Certificate{
			Subject:     pkix.Name{CommonName: "op-leaf"},
			KeyUsage:    x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{usage},
			NotBefore:   notAfter.Add(-time.Hour),
			NotAfter:    notAfter,
		})
	}
	tests := []struct {
		name        string
		certificate string
	}{
		{"another CA", certPEM(newCA(t, mldsaKey(t)).issueClient(t, mldsaKey(t)))},
		{"ECDSA key", certPEM(a.ca.issueClient(t, ecdsaKey(t)))},
		{"expired", certPEM(leaf(x509.ExtKeyUsageClientAuth, time.Now().Add(-time.Minute)))},
		{"server auth only", certPEM(leaf(x509.ExtKeyUsageServerAuth, time.Now().Add(time.Hour)))},
		{"two certificates", certPEM(a.ca.issueClient(t, mldsaKey(t)), a.ca.issueClient(t, mldsaKey(t)))},
		{"garbage", "not a certificate"},
		{"common name no operator name", certPEM(a.ca.issueClientNamed(t, mldsaKey(t), "a b"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := a.registerOperator(t, tt.certificate)

			wantStatus(t, res, http.StatusBadRequest)
		})
	}
}

func TestRegisteringOverAnActiveNameOrARevokedCertificateIsAConflict(t *testing.T) {
	a := newOperatorAdmin(t)
	bob := a.ca.issueClient(t, mldsaKey(t))
	a.register(t, bob)
	revoked := a.ca.issueClient(t, mldsaKey(t))
	a.register(t, revoked)
	wantStatus(t, a.as(t, a.client).call(t, http.MethodDelete, "/admin/operators/"+revoked.cert.Subject.CommonName, nil), http.StatusNoContent)
	tests := []struct {
		name        string
		certificate issued
	}{
		{"another certificate under an active name", a.ca.issueClientNamed(t, mldsaKey(t), bob.cert.Subject.CommonName)},
		{"revoked certificate", revoked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := a.registerOperator(t, certPEM(tt.certificate))

			wantStatus(t, res, http.StatusConflict)
		})
	}
}

func TestARevokedNameTakesANewCertificate(t *testing.T) {
	a := newOperatorAdmin(t)
	bob := a.ca.issueClient(t, mldsaKey(t))
	name := bob.cert.Subject.CommonName
	a.register(t, bob)
	wantStatus(t, a.as(t, a.client).call(t, http.MethodDelete, "/admin/operators/"+name, nil), http.StatusNoContent)

	res := a.registerOperator(t, certPEM(a.ca.issueClientNamed(t, mldsaKey(t), name)))

	wantStatus(t, res, http.StatusCreated)
	if listed := a.listed(t, name); len(listed) != 2 || listed[0].RevokedAt == nil || listed[1].RevokedAt != nil {
		t.Fatalf("listed = %+v, want the revoked operator then the new one", listed)
	}
}

func renewPath(name string) string {
	return "/admin/operators/" + name + "/certificate"
}

func TestAnOperatorRenewingItselfKeepsItsNameAndItsOldCertificateIsRefused(t *testing.T) {
	a := newOperatorAdmin(t)
	bob := a.ca.issueClient(t, mldsaKey(t))
	name := bob.cert.Subject.CommonName
	a.register(t, bob)
	renewed := a.ca.issueClientNamed(t, mldsaKey(t), name)

	res := a.as(t, bob).call(t, http.MethodPut, renewPath(name), map[string]string{"certificate": certPEM(renewed)})

	wantStatus(t, res, http.StatusOK)
	if got := decode[operator.Operator](t, res); got.Name != name || got.Fingerprint != operator.Fingerprint(renewed.cert.Raw) || got.RevokedAt != nil {
		t.Fatalf("operator = %+v, want %s active with the new certificate", got, name)
	}
	wantStatus(t, a.as(t, bob).call(t, http.MethodGet, "/admin/organizations", nil), http.StatusUnauthorized)
	wantStatus(t, a.as(t, renewed).call(t, http.MethodGet, "/admin/organizations", nil), http.StatusOK)
	if listed := a.listed(t, name); len(listed) != 2 || listed[0].RevokedAt == nil || listed[1].Fingerprint != operator.Fingerprint(renewed.cert.Raw) || listed[1].RevokedAt != nil {
		t.Fatalf("listed = %+v, want the revoked certificate then the renewed one under %s", listed, name)
	}
}

func TestARefusedRenewalLeavesTheCallerActive(t *testing.T) {
	a := newOperatorAdmin(t)
	tests := []struct {
		name   string
		target func(bob issued) (string, issued)
		status int
	}{
		{"another operator's name", func(issued) (string, issued) {
			alice := a.ca.issueClient(t, mldsaKey(t))
			a.register(t, alice)
			return alice.cert.Subject.CommonName, a.ca.issueClientNamed(t, mldsaKey(t), alice.cert.Subject.CommonName)
		}, http.StatusForbidden},
		{"a certificate naming another operator", func(bob issued) (string, issued) {
			return bob.cert.Subject.CommonName, a.ca.issueClient(t, mldsaKey(t))
		}, http.StatusBadRequest},
		{"the caller's own certificate", func(bob issued) (string, issued) {
			return bob.cert.Subject.CommonName, bob
		}, http.StatusConflict},
		{"a revoked certificate of the same name", func(bob issued) (string, issued) {
			name := bob.cert.Subject.CommonName
			revoked := a.ca.issueClientNamed(t, mldsaKey(t), name)
			if _, err := a.cfg.Operators.Register(t.Context(), name+"-old", operator.Fingerprint(revoked.cert.Raw)); err != nil {
				t.Fatal(err)
			}
			wantStatus(t, a.as(t, a.client).call(t, http.MethodDelete, "/admin/operators/"+name+"-old", nil), http.StatusNoContent)
			return name, revoked
		}, http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bob := a.ca.issueClient(t, mldsaKey(t))
			a.register(t, bob)
			target, cert := tt.target(bob)

			res := a.as(t, bob).call(t, http.MethodPut, renewPath(target), map[string]string{"certificate": certPEM(cert)})

			wantStatus(t, res, tt.status)
			wantStatus(t, a.as(t, bob).call(t, http.MethodGet, "/admin/organizations", nil), http.StatusOK)
		})
	}
}

func TestRevokingOneselfOrAnUnknownOperatorIsRefused(t *testing.T) {
	a := newOperatorAdmin(t)
	tests := []struct {
		name   string
		target string
		status int
	}{
		{"the caller's own certificate", a.client.cert.Subject.CommonName, http.StatusConflict},
		{"unknown name", "ghost", http.StatusNotFound},
		{"name outside the rule", "a%20b", http.StatusNotFound},
		{"invalid UTF-8", "%ff", http.StatusNotFound},
		{"NUL", "%00", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := a.as(t, a.client).call(t, http.MethodDelete, "/admin/operators/"+tt.target, nil)

			wantStatus(t, res, tt.status)
		})
	}
}
