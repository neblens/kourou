# 0003. Runners read and write a per-job directory on a shared jobs volume

## Status

Accepted, suspended: cycle one has no runner, and the decision returns with export and checks.

## Context

- A runner opens an uploaded model, which is hostile, so it gets no network, no secret and no storage access.
- The worker must still hand it its inputs and read its outputs.
- A check takes one archive and returns one verdict, but an export takes an archive, a sample set and profile choices, and returns a build of up to several GB.
- The same contract must hold under Docker and Kubernetes, the first runner backends.
- An install needs only a Postgres database, one bucket and an admin key, so a Docker SDK is one more thing to depend on.

## Decision

- The worker owns a jobs directory, `JOBS_DIR`, on the same filesystem as the Docker volume `JOBS_VOLUME`.
- Per job, the worker creates `<JOBS_DIR>/<job-id>/in` holding the inputs, here `archive`, and an empty `<JOBS_DIR>/<job-id>/out`.
- The runner sees `in` read-only as `/in` and `out` read-write as `/out`, on a read-only root, with nothing else writable.
- The runner writes its outputs to `/out`, here `/out/verdict.json`, and exits 0 once it has.
- The worker downloads the archive before it starts the runner, so the time limit covers only the runner, and a storage failure retries the job.
- The time limit is carried by the job context, and cancelling it stops the runner.
- The worker reads the verdict back through `os.Root`, as a regular file of at most 1 MiB, then makes every directory of the job writable and removes it.
- The runner runs as the worker's user, or 65534 when the worker is root, so it is never root.
- The Docker backend calls the Docker Engine API over the unix socket with the standard library, with no SDK.
- It mounts the two subdirectories of the volume with `VolumeOptions.Subpath`, which needs Docker Engine 26 or later (API 1.45).
- Under Kubernetes, the same contract uses two `subPath` mounts of one ReadWriteMany volume shared by the worker and runner pods, one of them `readOnly`.
- A `local` backend runs the check script as a plain process for development only, with an empty environment, the in and out directories as its two arguments, and no isolation, and logs a warning.
- An install never uses the `local` backend, and it is the one exception to the isolation guarantee.
- Rejected: one stream on stdin and the verdict on stdout, which carries one input and one small output, and under Kubernetes sends every byte through the API server.
- Rejected: copying the archive in with `PUT /containers/{id}/archive`, which fails on a read-only root and has the daemon, running as root, unpack a tar.

## Consequences

- A job takes any number of inputs and outputs, so the export runners need no other contract.
- The container stays read-only with no network and every capability dropped, with only its two job subdirectories mounted.
- An install needs a size-capped jobs volume beyond Postgres, one bucket and an admin key, ReadWriteMany under Kubernetes.
- A Docker local volume has no quota, so the jobs volume sits on its own size-capped filesystem, and a runner filling it fails jobs, never the host.
- Model bytes sit on the jobs volume while the job runs.
- The worker reads the runner's output as hostile: an invalid verdict is refused and its reason is capped.
- The Docker socket is root-equivalent on the host, so whoever reaches it owns the machine: it goes only to the worker, which holds no admin key.
- Development with no Docker works through the `local` backend, and CI tests both backends to keep them equal.
- Another backend is one new `RunnerBackend` implementation that mounts the same two directories.
- The Kubernetes backend is not built yet.
- Not built yet: a tmpfs `/tmp` scratch for runners and a sweep at startup of leftover job directories.
