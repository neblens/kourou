package admin

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/web"
)

func listAll[T any](t *testing.T, a testAdmin, path string) []T {
	t.Helper()
	all := []T{}
	query := url.Values{}
	for {
		res := a.call(t, http.MethodGet, path+"?"+query.Encode(), nil)
		wantStatus(t, res, http.StatusOK)
		p := decode[web.Page[T]](t, res)
		all = append(all, p.Items...)
		if p.Next == "" {
			return all
		}
		query.Set("after", p.Next)
	}
}

func seedRows(t *testing.T, sql string, args ...any) {
	t.Helper()
	if err := postgres.SeedTestRows(context.Background(), testDatabaseURL, sql, args...); err != nil {
		t.Fatal(err)
	}
}

type adminList struct {
	name     string
	key      string
	path     func(t *testing.T, a testAdmin) string
	add      func(t *testing.T, a testAdmin, path string) string
	badAfter []string
}

func (l adminList) page(t *testing.T, a testAdmin, path string) web.Page[string] {
	t.Helper()
	res := a.call(t, http.MethodGet, path, nil)
	wantStatus(t, res, http.StatusOK)
	listed := decode[web.Page[map[string]any]](t, res)
	keys := web.Page[string]{Items: []string{}, Next: listed.Next}
	for _, item := range listed.Items {
		key, _ := item[l.key].(string)
		keys.Items = append(keys.Items, key)
	}
	return keys
}

func keyPage(next string, keys ...string) web.Page[string] {
	return web.Page[string]{Items: append([]string{}, keys...), Next: next}
}

var (
	badIDs     = []string{"not-an-id", strings.ToUpper(uuid.NewV7().String())}
	adminLists = []adminList{
		{
			name:     "organizations",
			key:      "id",
			path:     func(*testing.T, testAdmin) string { return "/admin/organizations" },
			add:      func(t *testing.T, a testAdmin, _ string) string { return a.newTenant(t).id },
			badAfter: badIDs,
		},
		{
			name: "service accounts",
			key:  "id",
			path: func(t *testing.T, a testAdmin) string { return accountsPath(a.newTenant(t)) },
			add: func(t *testing.T, a testAdmin, path string) string {
				res := a.call(t, http.MethodPost, path, map[string]string{"name": "pipeline"})
				wantStatus(t, res, http.StatusCreated)
				return decode[struct{ ID string }](t, res).ID
			},
			badAfter: badIDs,
		},
		{
			name: "locations",
			key:  "id",
			path: func(*testing.T, testAdmin) string { return locationsPath },
			add: func(t *testing.T, a testAdmin, path string) string {
				res := a.call(t, http.MethodPost, path, declaration(newLocationName()))
				wantStatus(t, res, http.StatusCreated)
				return decode[struct{ ID string }](t, res).ID
			},
			badAfter: badIDs,
		},
		{
			name: "operators",
			key:  "fingerprint",
			path: func(*testing.T, testAdmin) string { return "/admin/operators" },
			add: func(t *testing.T, _ testAdmin, _ string) string {
				o, err := testConfig.Operators.Register(t.Context(), "op-"+strings.ToLower(rand.Text()), operator.Fingerprint([]byte(rand.Text())))
				if err != nil {
					t.Fatal(err)
				}
				return o.Fingerprint
			},
			badAfter: []string{"not-hex", strings.Repeat("A", 64), strings.Repeat("a", 63), strings.Repeat("a", 64)},
		},
	}
)

func TestAnAdminListGrownBetweenTwoPagesNeitherSkipsNorRepeatsAnItem(t *testing.T) {
	a := newAdmin(t)
	for _, l := range adminLists {
		t.Run(l.name, func(t *testing.T) {
			path := l.path(t, a)
			anchor := l.add(t, a, path)
			var keys []string
			for range 3 {
				keys = append(keys, l.add(t, a, path))
			}
			first := l.page(t, a, path+"?limit=2&after="+anchor)
			added := l.add(t, a, path)

			second := l.page(t, a, path+"?limit=2&after="+first.Next)

			if got, want := []web.Page[string]{first, second}, []web.Page[string]{keyPage(keys[1], keys[0], keys[1]), keyPage("", keys[2], added)}; !reflect.DeepEqual(got, want) {
				t.Fatalf("pages = %+v, want %+v", got, want)
			}
		})
	}
}

func TestAMalformedAdminPageQueryIsRefused(t *testing.T) {
	a := newAdmin(t)
	for _, l := range adminLists {
		path := l.path(t, a)
		queries := []string{"limit=0", "limit=ten"}
		for _, after := range l.badAfter {
			queries = append(queries, "after="+after)
		}
		for _, query := range queries {
			t.Run(l.name+" "+query, func(t *testing.T) {
				res := a.call(t, http.MethodGet, path+"?"+query, nil)

				wantStatus(t, res, http.StatusBadRequest)
			})
		}
	}
}
