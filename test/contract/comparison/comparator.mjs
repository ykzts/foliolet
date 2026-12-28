// Values that differ between any two services even when they behave the same.
const timestamps = new Set([
  "createdAt", "updatedAt", "publishedAt", "firstPublishedAt", "deletedAt",
]);
// Contentful adds these to resources. Foliolet has no users and does not serve
// tags, locale-based publishing states, or resource names.
const unserved = new Set([
  "createdBy", "updatedBy", "publishedBy", "deletedBy", "fieldStatus", "automationTags", "urn",
]);
const timestampPattern = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/;
// Names of rules and error codes are part of the API and never contain content.
const identifierPattern = /^[A-Za-z_]{1,64}$/;
const absent = Symbol("absent");
const invalidTimestamp = Symbol("invalid sys timestamp");

const isObject = (value) => value !== null && typeof value === "object" && !Array.isArray(value);
const hasOnlyEmptyLists = (value) => isObject(value) &&
  Object.values(value).every((list) => Array.isArray(list) && list.length === 0);

/**
 * Compares two outcomes of one operation. An outcome has a status, an error ID
 * for failures, and the body of a success. A rejected draft or publication also
 * has its problems, and a GraphQL response its errors. The result lists the differences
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
    differences.push({ path: "outcome", local: summarize(local), remote: summarize(remote) });
  }
  if (local.errors && remote.errors) {
    diff(normalizeErrors(local.errors, known), normalizeErrors(remote.errors, known), "errors", report);
  } else if (local.error && remote.error && (local.problems || remote.problems)) {
    diff(
      normalizeProblems(local.problems ?? [], known), normalizeProblems(remote.problems ?? [], known),
      "problems", report,
    );
  } else if (differences.length) {
    // The bodies of a success and a failure have nothing in common to compare.
    return differences;
  }
  diff(local.mediaType ?? absent, remote.mediaType ?? absent, "mediaType", report);
  const localInvalid = local.invalidSyncTimestamps ?? 0;
  const remoteInvalid = remote.invalidSyncTimestamps ?? 0;
  if (localInvalid || remoteInvalid) report("sync tombstones with invalid sys timestamps", localInvalid, remoteInvalid);
  const normalizeBody = local.errors && remote.errors ? normalizeGraphQL : normalize;
  diff(normalizeBody(local.body), normalizeBody(remote.body), "body", report);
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

/**
 * Normalizes a resource or a collection of resources, but no field values
 * except for the linked entries that the SDK puts there.
 */
export function normalize(body) {
  if (!isObject(body)) return body;
  const result = {};
  for (const [name, value] of Object.entries(body)) {
    if (name === "sys" && isObject(value)) {
      result.sys = normalizeSystem(value);
    } else if (name === "items" && Array.isArray(value)) {
      result.items = value.map(normalize);
    } else if (name === "includes" && isObject(value)) {
      // The order of linked resources has no meaning.
      result.includes = mapValues(value, (linked) => (
        Array.isArray(linked) ? linked.map(normalize).sort(byID) : linked
      ));
    } else if (name === "fields" && isObject(value)) {
      result.fields = mapValues(value, (field) => (
        // With all locales, a field holds one value for each of them.
        isObject(field) && !field.sys ? mapValues(field, normalizeLinked) : normalizeLinked(field)
      ));
    } else if (name !== "metadata" || !hasOnlyEmptyLists(value)) {
      result[name] = value;
    }
  }
  return result;
}

const normalizeLinked = (value) => (
  value?.sys?.type === "Entry" && value.fields ? normalize(value) : value
);
const mapValues = (object, change) => Object.fromEntries(
  Object.entries(object).map(([name, value]) => [name, change(value)]),
);
const compareText = (a, b) => (a < b ? -1 : Number(a > b));
const byID = (a, b) => compareText(String(a?.sys?.id), String(b?.sys?.id));

/** Lists GraphQL errors by position and code. Messages are not part of the comparison. */
function normalizeErrors(errors, known) {
  return errors.map((error) => ({
    path: error?.path ?? absent,
    locations: error?.locations?.map((location) => [location?.line, location?.column]) ?? absent,
    code: identify(error?.extensions?.contentful?.code, known),
  })).sort((a, b) => compareText(errorKey(a), errorKey(b)));
}

const errorKey = ({ path, locations, code }) => JSON.stringify([path, locations, code].map(
  (value) => (value === absent ? null : value),
));

/** Maps the path and rule of each problem to the limits or values that the rule expects. */
function normalizeProblems(problems, known) {
  return Object.fromEntries(problems.map((problem) => {
    const path = Array.isArray(problem?.path) ? problem.path : [];
    const place = path.map((part) => (
      typeof part === "number" || known.has(part) ? part : "<other string>"
    )).join(".");
    const rule = identify(problem?.name, known);
    const { type, min, max, expected } = problem ?? {};
    return [`${place || "entry"} (${rule === absent ? "no rule" : rule})`, {
      type: identify(type, known), min: min ?? absent, max: max ?? absent, expected: expected ?? absent,
    }];
  }));
}

/** Makes an identifier printable, because it cannot contain unrelated content. */
function identify(value, known) {
  if (value === undefined || value === null) return absent;
  if (typeof value !== "string" || !identifierPattern.test(value)) return "<other string>";
  known.add(value);
  return value;
}

// GraphQL selections in the comparison use "sys" for resource metadata.
function normalizeGraphQL(value) {
  if (Array.isArray(value)) return value.map(normalizeGraphQL);
  if (!isObject(value)) return value;
  return Object.fromEntries(Object.entries(value).map(([name, child]) => [
    name, name === "sys" && isObject(child) ? normalizeSystem(child) : normalizeGraphQL(child),
  ]));
}

function normalizeTimestamp(value) {
  if (value === undefined || value === null) return value;
  return typeof value === "string" && timestampPattern.test(value) ? "<timestamp>" : invalidTimestamp;
}

export function hasInvalidSystemTimestamp(sys) {
  return Object.entries(sys).some(([name, value]) => timestamps.has(name) &&
    normalizeTimestamp(value) === invalidTimestamp);
}

function normalizeSystem(sys) {
  return Object.fromEntries(Object.entries(sys)
    .filter(([name]) => !unserved.has(name))
    .map(([name, value]) => [name, timestamps.has(name) ? normalizeTimestamp(value) : value]));
}

function diff(local, remote, path, report) {
  if (Object.is(local, remote) && local !== invalidTimestamp) return;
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
  if (value === invalidTimestamp) return "<invalid sys timestamp>";
  if (value === absent || value === undefined) return "absent";
  if (typeof value === "string") {
    return known.has(value) || value === "<timestamp>" ? JSON.stringify(value) : "<other string>";
  }
  if (Array.isArray(value)) {
    return value.every((item) => typeof item === "string" || typeof item === "number")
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
