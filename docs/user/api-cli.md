# The kourou CLI

Store models and their builds in a Kourou install from a shell or a script, or from Go with the [Go library](api-go.md).

You need the install's URL and a service account key (`kou_` followed by 64 hex characters), both from your Kourou operator.

## Install

- Kourou is not published as a release yet, so build from a clone with Go 1.27 or later: `git clone https://github.com/neblens/kourou && cd kourou && go build -o kourou ./client/cmd/kourou`.

## Set up a profile

Save the URL and key as a profile, piping the key so it never appears in your shell history or process list:

```bash
kourou profiles add prod https://kourou.example.com < key.txt
kourou profiles use prod
```

- `profiles add` reads the key from the first line of stdin and refuses to read it from a terminal.
- It never overwrites an existing profile.
- `--profile <name>` picks another profile for one command.
- Profiles live in `$KOUROU_HOME`, else `kourou` in your user config directory (`~/.config/kourou` on Linux), one folder per profile.
- The URL must be `https`, except `http` to `localhost`, `127.0.0.1` or `::1`.

## Store a model

```bash
kourou models create "Defect detector" --build onnxruntime:fp32,int8 --build litert:int8
kourou versions create <model_id> 1.4.0
kourou builds upload <model_id> <version_id> onnxruntime model.onnx --quantization int8
```

- A model declares the builds it accepts when created, as `runtime:quantization[,quantization]`, and they never change.
- Runtimes are `onnxruntime`, `litert` and `executorch`, and quantizations `fp32` (the default), `fp16`, `int8` and `int4`.
- A version holds at most one build per runtime and quantization.
- Kourou never opens your file: it stores it as is and checks its SHA-256 on arrival.

## Rate limits

- The CLI waits `Retry-After` and retries a `429` up to 3 times, then fails with the `429`.
- A `429` asking to wait over a minute fails at once.

## Uploads that get cut

- The CLI retries a dropped connection or a busy server on its own, picking up from the last byte received.
- After 3 attempts with no progress it stops and prints the `builds resume` and `builds cancel` commands for that build.
- `builds resume` takes the same file and sends only what is missing.
- `builds status` shows how far an upload got and when it expires.
- An upload stays resumable for 24 hours by default, which `--upload-lifetime` changes, from 1 hour to 30 days.

## Download a build

```bash
kourou builds download <model_id> <version_id> <build_id> model.onnx
kourou builds download <model_id> <version_id> <build_id> - | other-tool
```

- The CLI refuses to overwrite an existing file, and writes the file only once its size and SHA-256 match.
- To stdout, a mismatch fails at the end, so check the exit code.

## Give a device a download link

```bash
kourou builds link <model_id> <version_id> <build_id> --lifetime 1h
```

- It prints a `URL EXPIRES` table, or JSON with `--json`, and the device needs no key.
- `--lifetime` runs from 1 minute to 24 hours and is 1 hour by default.
- The link opens only that build, and a device resumes a dropped download on it with a `Range` header.

## Tags

```bash
kourou tags set <model_id> team vision
kourou models list --tag team=vision
kourou tags storage team
kourou tags set-limit team vision 10GB
```

- A model carries one value per tag key, at most 20 tags.
- `tags storage <key>` shows the storage used and the limit per value, limited values no model carries included, and `tags storage <key> <value>` per model carrying that tag, with `(total)`, `(limit)` and `(remaining)` rows.
- `tags set-limit <key> <value> <size|unlimited>` limits the storage of a tag, as bytes or a size such as `10GB`, and `unlimited` lifts it.
- A tag is unlimited by default, and an organisation limits at most 1000 tags.
- A limit stays after the last model drops the tag, and applies again once a model carries it.
- An upload that would pass the limit of a tag its model carries is refused naming the tag, and nothing is stored.
- Lowering a limit below the tag's total deletes nothing and refuses the next upload.

## Storage

```bash
kourou storage
```

- It prints a `USED LIMIT REMAINING` table, such as `0 B  10 GiB  10 GiB`, or `unlimited` when your operator set no limit.
- `--json` gives the sizes in bytes, with `-1` for unlimited.
- Used storage counts stored builds plus the declared size of each unfinished upload not yet expired, and the bytes an expired upload received until the sweep cancels it.
- An upload that would pass the limit is refused with the bytes left, and nothing is stored.

## Subscriptions

```bash
kourou subscriptions create https://hooks.example.com/kourou
kourou subscriptions list
kourou subscriptions delete <subscription_id>
```

- Kourou sends a signed `POST` to each subscribed URL every time a build is stored in your organisation, see [API.md](../API.md#deliveries) for the body and how to verify it.
- `create` prints an `ID URL SECRET CREATED` table, and the secret is shown only then, so save it.
- `list` prints `ID URL CREATED`, oldest first, and `--json` works on all three commands.
- The URL must be `https`, and an organisation has at most 10 subscriptions.
- To change a secret, delete the subscription and create it again.
- A delivery that fails is retried for 24 hours, so a receiver drops duplicates by the event id.

## Output and errors

- Commands print tables, with sizes in binary units such as `900 B` or `1.5 GiB`, or JSON in bytes with `--json`.
- A refused request prints the API's reason and exits with code 1.
- `kourou help` lists every command.
