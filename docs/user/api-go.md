# The Go library

Store models and their builds in a Kourou install from a Go program, or from a shell with the [kourou CLI](api-cli.md).

You need the install's URL and a service account key (`kou_` followed by 64 hex characters), both from your Kourou operator.

## Install

- Kourou is not published as a release yet, so use the package `github.com/neblens/kourou/client/kourou` from a Go workspace holding a clone of `https://github.com/neblens/kourou`, with Go 1.27 or later.
- Its types come from `github.com/neblens/kourou/core/domain/model`.

## Connect

```go
c, err := kourou.New(kourou.Config{URL: "https://kourou.example.com", Key: os.Getenv("KOUROU_KEY")})
```

- `New` refuses a URL that is not `https`, except `http` to `localhost`, `127.0.0.1` or `::1`, and a malformed key.
- The client never follows a redirect, so your key never reaches another host.
- `Config.HTTP` takes your own `*http.Client`, for a proxy or a private CA.

## Store a model

```go
m, err := c.CreateModel(ctx, "Defect detector", []model.DeclaredBuild{
	{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}},
})
v, err := c.CreateVersion(ctx, m.ID, "1.4.0")

f, err := os.Open("model.onnx")
defer f.Close()
st, err := f.Stat()
b, err := c.UploadBuild(ctx, m.ID, v.ID, kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8"}, f, st.Size())
```

- A model declares the builds it accepts when created, and they never change.
- Runtimes are `onnxruntime`, `litert` and `executorch`, and quantizations `fp32` (the default), `fp16`, `int8` and `int4`.
- A version holds at most one build per runtime and quantization.
- Kourou never opens your file: it stores it as is and checks its SHA-256 on arrival.
- `UploadBuild` computes the SHA-256 when `NewBuild.SHA256` is empty, reading the file once before sending it.
- `NewBuild.UploadLifetime` sets how long the upload stays resumable, 24 hours by default, from 1 hour to 30 days.

## Rate limits

- When the API answers `429`, every call waits `Retry-After`, 1 second when missing, and retries up to 3 times.
- After the last retry the call returns the `429` as a `*kourou.Error`.
- A `429` asking to wait over a minute is returned at once, with its wait in `RetryAfter`.
- Cancel `ctx` to stop the wait.

## Uploads that get cut

- `UploadBuild` retries a dropped connection or a busy server on its own, picking up from the last byte received.
- After 3 attempts with no progress it returns a `*kourou.UploadError` whose `BuildID` names the unfinished build.
- `ResumeUpload` takes that ID and the same file and sends only what is missing, and `CancelUpload` drops it.
- `UploadState` returns how far an upload got and when it expires.
- Cancel `ctx` to stop an upload: it stays resumable until it expires.

```go
var cut *kourou.UploadError
if errors.As(err, &cut) {
	b, err = c.ResumeUpload(ctx, m.ID, v.ID, cut.BuildID, f, st.Size())
}
```

## Download a build

```go
file, err := c.Download(ctx, modelID, versionID, buildID)
defer file.Body.Close()
_, err = io.Copy(dst, file.Body)
```

- `file.Size` and `file.SHA256` describe the build before you read it.
- Reading `file.Body` to its end fails when the bytes do not match the build's SHA-256, so check the error of the last read.

## Give a device a download link

```go
l, err := c.DownloadLink(ctx, modelID, versionID, buildID, time.Hour)
```

- `l.URL` is absolute and `l.ExpiresAt` is when it stops starting downloads, and the device needs no key.
- A lifetime of 0 means the server default, 1 hour, and otherwise it runs from 1 minute to 24 hours in whole seconds.
- The link opens only that build, and a download that started before it expires finishes.
- A device resumes a dropped download on the same link with a `Range` header.

## Models, versions and tags

- `Models(ctx, nil)` lists every model, and `Models(ctx, &model.Tag{Key: "team", Value: "vision"})` only those carrying that tag.
- `Model`, `Version` and `Versions` read one model, one version with its builds, or a model's versions.
- `SetTag` and `RemoveTag` change a model's tags, one value per key and at most 20 tags.
- `KeyStorage` returns the storage used and `StorageLimit` per value of a tag key, limited values no model carries included, and `TagStorage` per model carrying one tag, see Storage for what counts.
- `TagStorage` also returns `StorageLimit` and `RemainingStorage`, both `-1` when the tag is unlimited.
- `SetTagLimit(ctx, model.Tag, limit)` sets a tag's storage limit in bytes, or `-1` for unlimited, and a limit under `-1` or a new limit past the organisation's 1000 fails with a `*kourou.Error` of `Status` 400.
- An upload that would pass the limit of a tag its model carries fails with a `*kourou.Error` of `Status` 413 naming the tag.
- `DeleteModel`, `DeleteVersion` and `DeleteBuild` delete at once, and the files leave the storage in the background.

## Storage

- `Storage(ctx)` returns a `model.OrganisationStorage` with `UsedStorage`, `StorageLimit` and `RemainingStorage` in bytes.
- `StorageLimit` and `RemainingStorage` are `-1` when your operator set no limit.
- An upload that would pass the limit fails with a `*kourou.Error` of `Status` 413, and nothing is stored.

## Subscriptions

```go
s, err := c.CreateSubscription(ctx, "https://hooks.example.com/kourou")
list, err := c.ListSubscriptions(ctx)
err = c.DeleteSubscription(ctx, s.ID)
```

- `CreateSubscription` returns a `subscription.Subscription` whose `Secret` signs the deliveries and is set only on this call, so save it.
- `ListSubscriptions` returns them oldest first, with an empty `Secret`.
- A URL that is not `https`, or an 11th subscription, fails with a `*kourou.Error` of `Status` 400, and a missing subscription with `Status` 404 on delete.
- Kourou sends a signed `POST` to each subscribed URL every time a build is stored, see [API.md](../API.md#deliveries) for the body and how to verify it.

## Errors

- A request the API refuses returns a `*kourou.Error` carrying the HTTP `Status` and the API's `Message`.
- The statuses and their reasons are in [API.md](../API.md#errors).
