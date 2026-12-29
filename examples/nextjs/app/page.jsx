import { createClient } from "contentful";
import { coverPath, deliveryOrigin, previewOrigin } from "../foliolet.mjs";

export default async function Articles({ searchParams }) {
  const params = await searchParams;
  const previewEnabled = process.env.FOLIOLET_PREVIEW === "1";
  const preview = previewEnabled && params.preview === "1";
  const origin = preview ? previewOrigin : deliveryOrigin;
  const client = createClient({
    space: "demo",
    environment: "main",
    accessToken: preview ? "dummy-preview-token" : "dummy-delivery-token",
    host: new URL(origin).host,
    insecure: true,
    proxy: false,
    timeout: 5000,
    retryOnError: false,
  });
  const { items } = await client.getEntries({ content_type: "article", include: 1 });

  return (
    <main>
      <h1>{preview ? "Preview articles" : "Published articles"}</h1>
      {previewEnabled && (
        <nav>
          <a href={preview ? "/" : "/?preview=1"}>
            {preview ? "View published articles" : "View preview articles"}
          </a>
        </nav>
      )}
      {items.map(({ sys, fields }) => {
        const cover = fields.image?.fields;
        // Both APIs return an absolute URL. Use the same-origin route only
        // for the known local cover linked from the entry.
        const showCover = cover?.file?.url === origin + coverPath;
        return (
          <article key={sys.id}>
            <h2>{fields.title}</h2>
            {showCover && (
              <img src={coverPath} alt={cover.title} width={480} height={270} />
            )}
          </article>
        );
      })}
    </main>
  );
}
