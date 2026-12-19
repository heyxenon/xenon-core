# Build from the repo root: docker build -f libxenon/cmd/xenon-join/Dockerfile libxenon
FROM --platform=$BUILDPLATFORM golang:1.27.4 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/xenon-join ./cmd/xenon-join
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/xenon-join /xenon-join
COPY --from=build --chown=nonroot:nonroot /out/data /var/lib/xenon-join
VOLUME /var/lib/xenon-join
EXPOSE 8792
ENTRYPOINT ["/xenon-join"]
CMD ["-listen", "0.0.0.0:8792"]
