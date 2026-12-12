package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/web"
)

type listed struct {
	ID string `json:"id"`
}

func pageOf(next string, ids ...string) web.Page[listed] {
	items := []listed{}
	for _, id := range ids {
		items = append(items, listed{id})
	}
	return web.Page[listed]{Items: items, Next: next}
}

func listPage(t *testing.T, url, key string) web.Page[listed] {
	t.Helper()
	res := call(t, http.MethodGet, url, key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[web.Page[listed]](t, res)
}

func seedRows(t *testing.T, sql string, args ...any) {
	t.Helper()
	if err := postgres.SeedTestRows(context.Background(), testDatabaseURL, sql, args...); err != nil {
		t.Fatal(err)
	}
}

type apiList struct {
	name        string
	path        func(t *testing.T, server *httptest.Server, key string) string
	body        func(name string) any
	newestFirst bool
}

var apiLists = []apiList{
	{
		name: "models",
		path: func(_ *testing.T, server *httptest.Server, _ string) string { return server.URL + "/v1/models" },
		body: func(name string) any { return map[string]any{"name": name, "builds": everyBuild()} },
	},
	{
		name: "versions",
		path: func(t *testing.T, server *httptest.Server, key string) string {
			return versionsURL(server, newModel(t, server, key, "detector"))
		},
		body:        func(name string) any { return map[string]string{"name": name} },
		newestFirst: true,
	},
}

func (l apiList) add(t *testing.T, key, path string) string {
	t.Helper()
	res := call(t, http.MethodPost, path, key, l.body(uniqueName()))
	wantStatus(t, res, http.StatusCreated)
	return decode[listed](t, res).ID
}

func (l apiList) seed(t *testing.T, key, path string, n int) []string {
	t.Helper()
	var ids []string
	for range n {
		ids = append(ids, l.add(t, key, path))
	}
	if l.newestFirst {
		slices.Reverse(ids)
	}
	return ids
}

func TestAListChangedBetweenTwoPagesNeitherSkipsNorRepeatsAnItem(t *testing.T) {
	server := newServer(t)
	for _, l := range apiLists {
		t.Run(l.name, func(t *testing.T) {
			org := newTenant(t)
			path := l.path(t, server, org.key)
			ids := l.seed(t, org.key, path, 3)
			first := listPage(t, path+"?limit=2", org.key)
			wantStatus(t, call(t, http.MethodDelete, path+"/"+ids[1], org.key, nil), http.StatusNoContent)
			added := l.add(t, org.key, path)

			second := listPage(t, path+"?limit=2&after="+first.Next, org.key)

			want := pageOf("", ids[2], added)
			if l.newestFirst {
				want = pageOf("", ids[2])
			}
			if got, want := []web.Page[listed]{first, second}, []web.Page[listed]{pageOf(ids[1], ids[0], ids[1]), want}; !reflect.DeepEqual(got, want) {
				t.Fatalf("pages = %+v, want %+v", got, want)
			}
		})
	}
}

func TestALimitAboveTheCapReturnsAPageNoLargerThanTheCap(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	ids := make([]string, 1001)
	for i := range ids {
		ids[i] = uuid.NewV7().String()
	}
	slices.Sort(ids)
	seedRows(t, "INSERT INTO api.models (id, organization_id, name, slug, builds) SELECT id, $1, 'model-' || id, 'model-' || id, '[]' FROM unnest($2::uuid[]) id", org.id, ids)

	got := listPage(t, server.URL+"/v1/models?limit=5000", org.key)

	if want := pageOf(ids[999], ids[:1000]...); !reflect.DeepEqual(got, want) {
		t.Fatalf("page of %d items with next %q, want the first 1000 items and the 1000th as next", len(got.Items), got.Next)
	}
}

func TestAMalformedPageQueryIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	queries := []string{"limit=0", "limit=ten", "after=not-an-id", "after=" + strings.ToUpper(uuid.NewV7().String())}
	for _, l := range apiLists {
		path := l.path(t, server, org.key)
		for _, query := range queries {
			t.Run(l.name+" "+query, func(t *testing.T) {
				res := call(t, http.MethodGet, path+"?"+query, org.key, nil)

				wantStatus(t, res, http.StatusBadRequest)
			})
		}
	}
}

func TestAnAfterKeyFromAnotherOrganizationReturnsOnlyTheCallersItems(t *testing.T) {
	server := newServer(t)
	for _, l := range apiLists {
		t.Run(l.name, func(t *testing.T) {
			own, other := newTenant(t), newTenant(t)
			ownPath, otherPath := l.path(t, server, own.key), l.path(t, server, other.key)
			older := l.add(t, own.key, ownPath)
			foreign := l.add(t, other.key, otherPath)
			newer := l.add(t, own.key, ownPath)

			got := listPage(t, ownPath+"?after="+foreign, own.key)

			want := pageOf("", newer)
			if l.newestFirst {
				want = pageOf("", older)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("page = %+v, want %+v", got, want)
			}
		})
	}
}
