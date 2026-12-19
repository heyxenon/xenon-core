# Build from the repo root: docker build -f libxenon/cmd/xenon-relay/Dockerfile libxenon
FROM --platform=$BUILDPLATFORM golang:1.27.4 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/xenon-relay ./cmd/xenon-relay

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/xenon-relay /xenon-relay
EXPOSE 8794
ENTRYPOINT ["/xenon-relay"]
CMD ["-listen", "0.0.0.0:8794"]
