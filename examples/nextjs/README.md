# Next.js example

This App Router example reads the same seeded article through Delivery and
Preview using the official `contentful` SDK in a Server Component. Both
listeners use dummy tokens.

## Start and check the example

Use Node.js 24 or later, npm, and Docker with Compose v2. Run these commands
from `examples/nextjs` with ports 3000, 9080, and 9081 free.

```sh
chmod -R a+rX seed
docker compose up -d --wait --wait-timeout 60
npm ci
npm run dev
```

Compose waits for the image's built-in `foliolet healthcheck` to report
readiness. Open <http://127.0.0.1:3000> to see the published **Hill trail
guide** and its cover. From another terminal in this directory, run
`npm run smoke` to verify the published view, the cover bytes, and that
`?preview=1` still shows published content with the default configuration.

Stop Next.js with Ctrl+C, then restart it with local preview enabled.

```sh
FOLIOLET_PREVIEW=1 npm run dev
```

Open <http://127.0.0.1:3000/?preview=1> to see the unpublished edit and the
draft **Weekend itinerary**. The home page still shows published content.
Run `npm run smoke -- --preview-enabled` to check both views and their
linked image.

To shut down, stop Next.js with Ctrl+C and run `docker compose down`.
Foliolet keeps its state in memory and starts from the read-only seed.

### Seed permissions

The container runs as UID/GID `65532:65532`. With a restrictive umask such
as `077`, a bind-mounted seed may fail with
`stat /seed/seed.json: permission denied`. Give the container read access
to the sample files and traversal access to the sample directories. The
startup commands set these permissions on the example's public fixtures. Use
`docker compose logs foliolet` to inspect startup errors.

## Browser access to files

Foliolet builds absolute local file URLs from the host and port used by the
SDK, which are different for Delivery and Preview. A browser on another
device would interpret `127.0.0.1` as its own address. This example uses the
linked cover's path as a same-origin image URL. Next.js rewrites that one
path to the Delivery listener, so the browser fetches the image from the
same origin as the page.

Use Foliolet's `--public-url` when browsers can reach a dedicated asset
origin that forwards the required `/files/` URLs. When Foliolet runs on a
private address, use a same-origin route scoped to the intended files, as
in this example. Keep the Foliolet ports on loopback and forward only the
files you intend to serve. The rewrite covers a single published image.
Management and test controls stay off the browser-facing origin.

Keep the Preview view local. The opt-in switch is for local development
and anyone who can reach the enabled app can request the Preview view.
