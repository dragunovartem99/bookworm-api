# The binary is compiled in CI (see .github/workflows/deploy.yaml) and shipped
# alongside this file: the SQLite driver is a large pure-Go package, so building
# it on the VPS took minutes. Locally, `make build` produces bin/bookworm-api.

# An empty data directory with the right owner: a fresh named volume copies
# ownership from the image, and the nonroot user must be able to write there.
FROM alpine AS data
RUN mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot

COPY --chown=nonroot:nonroot bin/bookworm-api /usr/local/bin/bookworm-api
COPY --from=data --chown=nonroot:nonroot /data /data

USER nonroot:nonroot
EXPOSE 50008
ENTRYPOINT ["/usr/local/bin/bookworm-api"]
