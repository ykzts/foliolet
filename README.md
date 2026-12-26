# Foliolet

Foliolet is an independent local emulator for Contentful workflows.

## Run locally

Build with Go 1.25 or later and start the server with a seed directory.

```sh
CGO_ENABLED=0 go build -o foliolet ./cmd/foliolet
./foliolet serve --seed testdata/seeds/populated
```

The server listens on `127.0.0.1:8080` by default. Use `--addr 127.0.0.1:0`
to let the OS assign a free port. After initialization and binding, the process
writes one line to stdout, for example `FOLIOLET_ADDR=127.0.0.1:49152`.
`GET /healthz` returns HTTP 204. Send SIGINT or SIGTERM to shut down gracefully.

See [the seed format](docs/seed.md) for fixture layout, examples, and metadata defaults.
