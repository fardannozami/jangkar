FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /jangkar ./cmd/jangkar

# Text corpora need no pdftotext, so the image has no shell and no packages.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /jangkar /jangkar
COPY corpus /corpus
COPY eval /eval
WORKDIR /
ENV HTTP_ADDR=0.0.0.0:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s CMD ["/jangkar", "healthcheck"]
ENTRYPOINT ["/jangkar"]
CMD ["serve"]
