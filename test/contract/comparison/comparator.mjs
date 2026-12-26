// Values that differ between any two services even when they behave the same.
const timestamps = new Set(["createdAt", "updatedAt", "publishedAt", "firstPublishedAt"]);
// Contentful adds these to resources. Foliolet has no users and does not serve
// tags, locale-based publishing states, or resource names.
const unserved = new Set([
  "createdBy", "updatedBy", "publishedBy", "fieldStatus", "automationTags", "urn",
]);
const timestampPattern = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/;
const absent = Symbol("absent");

const isObject = (value) => value !== null && typeof value === "object" && !Array.isArray(value);
const hasOnlyEmptyLists = (value) => isObject(value) &&
  Object.values(value).every((list) => Array.isArray(list) && list.length === 0);

/**
 * Compares two outcomes of one operation. An outcome has a status, an error ID
 * for failures, and the body of a success. The result lists the differences
 * without any remote string that is not part of the local outcome or of
 * knownStrings, so that it can be logged.
 */
export function compareOutcomes(local, remote, knownStrings = []) {
  const known = new Set(knownStrings);
  collectStrings(local, known);
  const differences = [];
  const report = (path, left, right) => differences.push({
    path, local: describe(left, known), remote: describe(right, known),
  });

  if (local.status !== remote.status || local.error !== remote.error) {
    // The bodies of a success and a failure have nothing in common to compare.
    return [{ path: "outcome", local: summarize(local), remote: summarize(remote) }];
  }
  diff(local.mediaType ?? absent, remote.mediaType ?? absent, "mediaType", report);
  diff(normalize(local.body), normalize(remote.body), "body", report);
  return differences;
}

export function collectStrings(value, strings = new Set()) {
  if (typeof value === "string") {
    strings.add(value);
  } else if (value !== null && typeof value === "object") {
    for (const child of Object.values(value)) collectStrings(child, strings);
  }
  return strings;
}

/** Normalizes a resource or a collection of resources, but no field values. */
export function normalize(body) {
  if (!isObject(body)) return body;
  const result = {};
  for (const [name, value] of Object.entries(body)) {
    if (name === "sys" && isObject(value)) {
      result.sys = normalizeSystem(value);
    } else if (name === "items" && Array.isArray(value)) {
      result.items = value.map(normalize);
    } else if (name !== "metadata" || !hasOnlyEmptyLists(value)) {
      result[name] = value;
    }
  }
  return result;
}

function normalizeSystem(sys) {
  return Object.fromEntries(Object.entries(sys)
    .filter(([name]) => !unserved.has(name))
    .map(([name, value]) => [
      name, timestamps.has(name) && timestampPattern.test(value) ? "<timestamp>" : value,
    ]));
}

function diff(local, remote, path, report) {
  if (Object.is(local, remote)) return;
  if (Array.isArray(local) && Array.isArray(remote)) {
    diffLists(local, remote, path, report);
  } else if (isObject(local) && isObject(remote)) {
    for (const name of [...new Set([...Object.keys(local), ...Object.keys(remote)])].sort()) {
      diff(property(local, name), property(remote, name), `${path}.${name}`, report);
    }
  } else {
    report(path, local, remote);
  }
}

const property = (object, name) => (Object.hasOwn(object, name) ? object[name] : absent);

function diffLists(local, remote, path, report) {
  const localIDs = local.map((item) => item?.sys?.id);
  const remoteIDs = remote.map((item) => item?.sys?.id);
  const identified = [...localIDs, ...remoteIDs].every((id) => typeof id === "string") &&
    new Set(localIDs).size === localIDs.length && new Set(remoteIDs).size === remoteIDs.length;
  if (!identified) {
    if (local.length !== remote.length) report(`${path}.length`, local.length, remote.length);
    for (let i = 0; i < Math.min(local.length, remote.length); i++) {
      diff(local[i], remote[i], `${path}[${i}]`, report);
    }
    return;
  }
  // One moved resource is one difference, not one for each of its values.
  if (localIDs.length !== remoteIDs.length || localIDs.some((id, i) => id !== remoteIDs[i])) {
    report(`${path} order`, localIDs, remoteIDs);
  }
  for (const [i, id] of localIDs.entries()) {
    const match = remoteIDs.indexOf(id);
    if (match !== -1) diff(local[i], remote[match], `${path}[${id}]`, report);
  }
}

function summarize({ status, error }) {
  const id = typeof error === "string" && /^[A-Za-z][A-Za-z.]{0,63}$/.test(error) ? ` ${error}` : "";
  return `${status}${id}`;
}

function describe(value, known) {
  if (value === absent || value === undefined) return "absent";
  if (typeof value === "string") {
    return known.has(value) || value === "<timestamp>" ? JSON.stringify(value) : "<other string>";
  }
  if (Array.isArray(value)) {
    return value.every((item) => typeof item === "string")
      ? `[${value.map((item) => describe(item, known)).join(", ")}]`
      : `<list of ${value.length}>`;
  }
  return isObject(value) ? "<object>" : String(value);
}

export function formatDifferences({ view, name, differences }) {
  return [
    `MISMATCH ${view}: ${name}`,
    ...differences.flatMap(({ path, local, remote }) => [
      `  ${path}`, `    Foliolet:   ${local}`, `    Contentful: ${remote}`,
    ]),
  ].join("\n");
}
