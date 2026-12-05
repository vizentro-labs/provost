# syntax=docker/dockerfile:1
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The public half of the licence signing key. Set it for release images so paid features are locked
# without a licence; leave it empty for a community build where everything is unlocked.
ARG VENDOR_KEY=""
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/vizentro-labs/provost/internal/licence.VendorKey=${VENDOR_KEY}" -o /out/provost ./cmd/provost

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/provost /provost
EXPOSE 8080
ENTRYPOINT ["/provost"]
CMD ["serve"]
