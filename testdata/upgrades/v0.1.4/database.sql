-- Written by Foliolet v0.1.4 (schema 3) for the seed in ../v0.1.2/seed after edits,
-- publications, and unpublications through the Management API.
PRAGMA application_id = 1179601993;
PRAGMA user_version = 3;

CREATE TABLE catalogs (
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	locales TEXT NOT NULL,
	content_types TEXT NOT NULL,
	seed_digest TEXT NOT NULL,
	sync_key TEXT NOT NULL,
	PRIMARY KEY (space, environment)
) STRICT, WITHOUT ROWID;

CREATE TABLE resources (
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('Entry', 'Asset')),
	id TEXT NOT NULL,
	content_type TEXT NOT NULL,
	draft TEXT NOT NULL,
	published TEXT,
	version INTEGER NOT NULL CHECK (version >= 1),
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	published_version INTEGER,
	published_counter INTEGER NOT NULL,
 revision INTEGER NOT NULL,
	first_published_at TEXT,
	published_at TEXT,
	PRIMARY KEY (space, environment, kind, id),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment),
	CHECK ((published_counter = 0 AND revision = 0 AND first_published_at IS NULL) OR
  (published_counter > 0 AND revision > 0 AND first_published_at IS NOT NULL)),
 CHECK ((published IS NULL AND published_version IS NULL AND published_at IS NULL) OR
  (published IS NOT NULL AND published_version IS NOT NULL AND published_at IS NOT NULL AND
   first_published_at IS NOT NULL))
) STRICT, WITHOUT ROWID;

CREATE TABLE changes (
	sequence INTEGER PRIMARY KEY AUTOINCREMENT,
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('Entry', 'Asset')),
	id TEXT NOT NULL,
	content_type TEXT NOT NULL,
	revision INTEGER NOT NULL,
	first_published_at TEXT NOT NULL,
	deleted_at TEXT,
	UNIQUE (space, environment, kind, id),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment)
) STRICT;

CREATE TABLE webhooks (
	position INTEGER PRIMARY KEY,
	space TEXT NOT NULL,
	id TEXT NOT NULL,
	definition TEXT NOT NULL CHECK (json_valid(definition)),
	UNIQUE (space, id)
) STRICT;

CREATE TABLE events (
	sequence INTEGER PRIMARY KEY AUTOINCREMENT,
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('Entry', 'Asset')),
	resource_id TEXT NOT NULL,
	topic TEXT NOT NULL CHECK (topic <> ''),
	payload TEXT NOT NULL CHECK (json_valid(payload)),
	targets TEXT NOT NULL CHECK (json_valid(targets)),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment)
) STRICT;

CREATE TABLE deliveries (
	sequence INTEGER NOT NULL,
	webhook_id TEXT NOT NULL,
	attempt INTEGER NOT NULL CHECK (attempt >= 1),
	duplicate INTEGER NOT NULL CHECK (duplicate IN (0, 1)),
	outcome TEXT NOT NULL CHECK (outcome IN ('success', 'failed', 'timeout')),
	http_status INTEGER NOT NULL,
	scheduled INTEGER NOT NULL CHECK (scheduled IN (0, 1)),
	PRIMARY KEY (sequence, webhook_id, attempt),
	FOREIGN KEY (sequence) REFERENCES events (sequence)
) STRICT, WITHOUT ROWID;

INSERT INTO catalogs (space, environment, locales, content_types, seed_digest, sync_key) VALUES
	('fixtures', 'main', '[{"code":"en-US","default":true},{"code":"ja","fallback":"en-US"}]', '[{"id":"article","name":"Article","displayField":"title","fields":[{"id":"title","name":"Title","type":"Symbol","required":true,"localized":true},{"id":"hero","name":"Hero","type":"Link","linkType":"Asset"}]}]', 'c34a8acd1002b6e53bf3f6a49bcc85ef9bb2a4da531776ee12d682078bc4e8de', 'AIAJMDZIGFEUPDTMRPGQFMBLWA');
INSERT INTO resources (space, environment, kind, id, content_type, draft, published, version, created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at) VALUES
	('fixtures', 'main', 'Asset', 'edited-image', '', '{"file":{"en-US":{"url":"//images.example/edited.png","fileName":"edited.png","contentType":"image/png"}},"title":{"en-US":"Unpublished image edit"}}', '{"file":{"en-US":{"url":"//images.example/edited.png","fileName":"edited.png","contentType":"image/png"}},"title":{"en-US":"Published image"}}', 5, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.420019789Z', 3, 2, 2, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.418467082Z');
INSERT INTO resources (space, environment, kind, id, content_type, draft, published, version, created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at) VALUES
	('fixtures', 'main', 'Asset', 'removed-image', '', '{"file":{"en-US":{"url":"//images.example/removed.png","fileName":"removed.png","contentType":"image/png"}},"title":{"en-US":"Seeded and unpublished image"}}', NULL, 3, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.421123867Z', NULL, 1, 1, '1970-01-01T00:00:00Z', NULL);
INSERT INTO resources (space, environment, kind, id, content_type, draft, published, version, created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at) VALUES
	('fixtures', 'main', 'Entry', 'created', 'article', '{"title":{"en-US":"Created and published","ja":"作成して公開"}}', '{"title":{"en-US":"Created and published","ja":"作成して公開"}}', 2, '2026-12-28T03:08:28.411837732Z', '2026-12-28T03:08:28.414121261Z', 1, 1, 1, '2026-12-28T03:08:28.414121261Z', '2026-12-28T03:08:28.414121261Z');
INSERT INTO resources (space, environment, kind, id, content_type, draft, published, version, created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at) VALUES
	('fixtures', 'main', 'Entry', 'draft', 'article', '{"title":{"en-US":"Never published"}}', NULL, 1, '2026-12-28T03:08:28.41060768Z', '2026-12-28T03:08:28.41060768Z', NULL, 0, 0, NULL, NULL);
INSERT INTO resources (space, environment, kind, id, content_type, draft, published, version, created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at) VALUES
	('fixtures', 'main', 'Entry', 'edited', 'article', '{"hero":{"en-US":{"sys":{"type":"Link","linkType":"Asset","id":"edited-image"}}},"title":{"en-US":"Unpublished edit","ja":"初期タイトル"}}', '{"hero":{"en-US":{"sys":{"type":"Link","linkType":"Asset","id":"edited-image"}}},"title":{"en-US":"Published locally","ja":"初期タイトル"}}', 5, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.408240294Z', 3, 2, 2, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.405364059Z');
INSERT INTO resources (space, environment, kind, id, content_type, draft, published, version, created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at) VALUES
	('fixtures', 'main', 'Entry', 'removed', 'article', '{"title":{"en-US":"Seeded and removed"}}', NULL, 3, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.409459197Z', NULL, 1, 1, '1970-01-01T00:00:00Z', NULL);
INSERT INTO resources (space, environment, kind, id, content_type, draft, published, version, created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at) VALUES
	('fixtures', 'main', 'Entry', 'untouched', 'article', '{"title":{"en-US":"Seeded only"}}', '{"title":{"en-US":"Seeded only"}}', 2, '1970-01-01T00:00:00Z', '1970-01-01T00:00:00Z', 1, 1, 1, '1970-01-01T00:00:00Z', '1970-01-01T00:00:00Z');
INSERT INTO changes (sequence, space, environment, kind, id, content_type, revision, first_published_at, deleted_at) VALUES
	(5, 'fixtures', 'main', 'Entry', 'untouched', 'article', 1, '1970-01-01T00:00:00Z', NULL);
INSERT INTO changes (sequence, space, environment, kind, id, content_type, revision, first_published_at, deleted_at) VALUES
	(6, 'fixtures', 'main', 'Entry', 'edited', 'article', 2, '1970-01-01T00:00:00Z', NULL);
INSERT INTO changes (sequence, space, environment, kind, id, content_type, revision, first_published_at, deleted_at) VALUES
	(7, 'fixtures', 'main', 'Entry', 'removed', 'article', 1, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.409459197Z');
INSERT INTO changes (sequence, space, environment, kind, id, content_type, revision, first_published_at, deleted_at) VALUES
	(8, 'fixtures', 'main', 'Entry', 'created', 'article', 1, '2026-12-28T03:08:28.414121261Z', NULL);
INSERT INTO changes (sequence, space, environment, kind, id, content_type, revision, first_published_at, deleted_at) VALUES
	(9, 'fixtures', 'main', 'Asset', 'edited-image', '', 2, '1970-01-01T00:00:00Z', NULL);
INSERT INTO changes (sequence, space, environment, kind, id, content_type, revision, first_published_at, deleted_at) VALUES
	(10, 'fixtures', 'main', 'Asset', 'removed-image', '', 1, '1970-01-01T00:00:00Z', '2026-12-28T03:08:28.421123867Z');
INSERT INTO webhooks (position, space, id, definition) VALUES
	(1, 'fixtures', 'static-1', '{"ID":"static-1","Name":"rebuild","URL":"http://127.0.0.1:9/","Topics":["Entry.publish"],"Filters":[],"Active":true,"Version":1,"CreatedAt":"1970-01-01T00:00:00Z","UpdatedAt":"1970-01-01T00:00:00Z","Timeout":2000000000,"Retries":0,"RetryDelay":0,"Duplicates":0}');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(1, 'fixtures', 'main', 'Entry', 'edited', 'ContentManagement.Entry.save', '{"sys":{"type":"Entry","id":"edited","version":3,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"article"}},"createdAt":"1970-01-01T00:00:00Z","updatedAt":"2026-12-28T03:08:28.40302229Z","publishedVersion":1,"publishedAt":"1970-01-01T00:00:00Z","firstPublishedAt":"1970-01-01T00:00:00Z","publishedCounter":1},"fields":{"hero":{"en-US":{"sys":{"type":"Link","linkType":"Asset","id":"edited-image"}}},"title":{"en-US":"Published locally","ja":"初期タイトル"}}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(2, 'fixtures', 'main', 'Entry', 'edited', 'ContentManagement.Entry.publish', '{"sys":{"type":"Entry","id":"edited","version":4,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"article"}},"createdAt":"1970-01-01T00:00:00Z","updatedAt":"2026-12-28T03:08:28.405364059Z","publishedVersion":3,"publishedAt":"2026-12-28T03:08:28.405364059Z","firstPublishedAt":"1970-01-01T00:00:00Z","publishedCounter":2},"fields":{"hero":{"en-US":{"sys":{"type":"Link","linkType":"Asset","id":"edited-image"}}},"title":{"en-US":"Published locally","ja":"初期タイトル"}}}', '[{"ID":"static-1","Name":"rebuild","URL":"http://127.0.0.1:9/","Topics":["Entry.publish"],"Filters":[],"Active":true,"Version":1,"CreatedAt":"1970-01-01T00:00:00Z","UpdatedAt":"1970-01-01T00:00:00Z","Timeout":2000000000,"Retries":0,"RetryDelay":0,"Duplicates":0}]');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(3, 'fixtures', 'main', 'Entry', 'edited', 'ContentManagement.Entry.save', '{"sys":{"type":"Entry","id":"edited","version":5,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"article"}},"createdAt":"1970-01-01T00:00:00Z","updatedAt":"2026-12-28T03:08:28.408240294Z","publishedVersion":3,"publishedAt":"2026-12-28T03:08:28.405364059Z","firstPublishedAt":"1970-01-01T00:00:00Z","publishedCounter":2},"fields":{"hero":{"en-US":{"sys":{"type":"Link","linkType":"Asset","id":"edited-image"}}},"title":{"en-US":"Unpublished edit","ja":"初期タイトル"}}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(4, 'fixtures', 'main', 'Entry', 'removed', 'ContentManagement.Entry.unpublish', '{"sys":{"type":"DeletedEntry","id":"removed","version":3,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"updatedAt":"2026-12-28T03:08:28.409459197Z"}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(5, 'fixtures', 'main', 'Entry', 'draft', 'ContentManagement.Entry.create', '{"sys":{"type":"Entry","id":"draft","version":1,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"article"}},"createdAt":"2026-12-28T03:08:28.41060768Z","updatedAt":"2026-12-28T03:08:28.41060768Z"},"fields":{"title":{"en-US":"Never published"}}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(6, 'fixtures', 'main', 'Entry', 'created', 'ContentManagement.Entry.create', '{"sys":{"type":"Entry","id":"created","version":1,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"article"}},"createdAt":"2026-12-28T03:08:28.411837732Z","updatedAt":"2026-12-28T03:08:28.411837732Z"},"fields":{"title":{"en-US":"Created and published","ja":"作成して公開"}}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(7, 'fixtures', 'main', 'Entry', 'created', 'ContentManagement.Entry.publish', '{"sys":{"type":"Entry","id":"created","version":2,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"article"}},"createdAt":"2026-12-28T03:08:28.411837732Z","updatedAt":"2026-12-28T03:08:28.414121261Z","publishedVersion":1,"publishedAt":"2026-12-28T03:08:28.414121261Z","firstPublishedAt":"2026-12-28T03:08:28.414121261Z","publishedCounter":1},"fields":{"title":{"en-US":"Created and published","ja":"作成して公開"}}}', '[{"ID":"static-1","Name":"rebuild","URL":"http://127.0.0.1:9/","Topics":["Entry.publish"],"Filters":[],"Active":true,"Version":1,"CreatedAt":"1970-01-01T00:00:00Z","UpdatedAt":"1970-01-01T00:00:00Z","Timeout":2000000000,"Retries":0,"RetryDelay":0,"Duplicates":0}]');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(8, 'fixtures', 'main', 'Asset', 'edited-image', 'ContentManagement.Asset.save', '{"sys":{"type":"Asset","id":"edited-image","version":3,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"createdAt":"1970-01-01T00:00:00Z","updatedAt":"2026-12-28T03:08:28.416585832Z","publishedVersion":1,"publishedAt":"1970-01-01T00:00:00Z","firstPublishedAt":"1970-01-01T00:00:00Z","publishedCounter":1},"fields":{"file":{"en-US":{"url":"//images.example/edited.png","fileName":"edited.png","contentType":"image/png"}},"title":{"en-US":"Published image"}}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(9, 'fixtures', 'main', 'Asset', 'edited-image', 'ContentManagement.Asset.publish', '{"sys":{"type":"Asset","id":"edited-image","version":4,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"createdAt":"1970-01-01T00:00:00Z","updatedAt":"2026-12-28T03:08:28.418467082Z","publishedVersion":3,"publishedAt":"2026-12-28T03:08:28.418467082Z","firstPublishedAt":"1970-01-01T00:00:00Z","publishedCounter":2},"fields":{"file":{"en-US":{"url":"//images.example/edited.png","fileName":"edited.png","contentType":"image/png"}},"title":{"en-US":"Published image"}}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(10, 'fixtures', 'main', 'Asset', 'edited-image', 'ContentManagement.Asset.save', '{"sys":{"type":"Asset","id":"edited-image","version":5,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"createdAt":"1970-01-01T00:00:00Z","updatedAt":"2026-12-28T03:08:28.420019789Z","publishedVersion":3,"publishedAt":"2026-12-28T03:08:28.418467082Z","firstPublishedAt":"1970-01-01T00:00:00Z","publishedCounter":2},"fields":{"file":{"en-US":{"url":"//images.example/edited.png","fileName":"edited.png","contentType":"image/png"}},"title":{"en-US":"Unpublished image edit"}}}', 'null');
INSERT INTO events (sequence, space, environment, kind, resource_id, topic, payload, targets) VALUES
	(11, 'fixtures', 'main', 'Asset', 'removed-image', 'ContentManagement.Asset.unpublish', '{"sys":{"type":"DeletedAsset","id":"removed-image","version":3,"space":{"sys":{"type":"Link","linkType":"Space","id":"fixtures"}},"environment":{"sys":{"type":"Link","linkType":"Environment","id":"main"}},"updatedAt":"2026-12-28T03:08:28.421123867Z"}}', 'null');
INSERT INTO deliveries (sequence, webhook_id, attempt, duplicate, outcome, http_status, scheduled) VALUES
	(2, 'static-1', 1, 0, 'failed', 0, 0);
INSERT INTO deliveries (sequence, webhook_id, attempt, duplicate, outcome, http_status, scheduled) VALUES
	(7, 'static-1', 1, 0, 'failed', 0, 0);
