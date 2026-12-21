package kourou

import (
	"net/http"

	"github.com/neblens/kourou/core/domain/model"
)

func download(store model.FileReader, r *http.Request) {
	id := r.PathValue("build_id")
	store.Get(r.Context(), "builds/"+id, 0) // BAD
	if model.ValidID(id) {
		store.Get(r.Context(), "builds/"+id, 0) // GOOD
	}
}

func cancel(store model.Storage, r *http.Request) {
	store.Delete(r.Context(), r.PathValue("key")) // BAD
}
