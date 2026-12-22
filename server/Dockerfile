# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
ARG SERVICE TARGETOS TARGETARCH
ARG VERSION=dev
ARG RELEASES=
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION -X main.releases=$RELEASES" -o /out/$SERVICE ./server/$SERVICE/cmd/$SERVICE

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS runtime
COPY LICENSE.md /LICENSE.md

FROM runtime AS api
COPY --from=build /out/api /usr/local/bin/api
EXPOSE 3100
ENTRYPOINT ["/usr/local/bin/api"]

FROM runtime AS devices
COPY --from=build /out/devices /usr/local/bin/devices
EXPOSE 3101
ENTRYPOINT ["/usr/local/bin/devices"]

FROM runtime AS admin
COPY --from=build /out/admin /usr/local/bin/admin
EXPOSE 3102
ENTRYPOINT ["/usr/local/bin/admin"]
