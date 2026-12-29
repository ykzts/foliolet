# Changelog

## [0.2.2](https://github.com/ykzts/foliolet/compare/v0.2.1...v0.2.2) (2026-12-29)


### Features

* emulate local Images API transformations ([#207](https://github.com/ykzts/foliolet/issues/207)) ([e70caa1](https://github.com/ykzts/foliolet/commit/e70caa1c3ca94b68883d912a42665aef500a694e)), refs [#204](https://github.com/ykzts/foliolet/issues/204)


### Bug Fixes

* use the latest Foliolet image in the Next.js example ([#205](https://github.com/ykzts/foliolet/issues/205)) ([d25c358](https://github.com/ykzts/foliolet/commit/d25c35826ca5bdfc6a8b914a64cf7dba573ef7af)), refs [#202](https://github.com/ykzts/foliolet/issues/202)

## [0.2.1](https://github.com/ykzts/foliolet/compare/v0.2.0...v0.2.1) (2026-12-29)


### Features

* add JSON Schemas for native seed fixtures ([#201](https://github.com/ykzts/foliolet/issues/201)) ([1e68bda](https://github.com/ykzts/foliolet/commit/1e68bdac291a6fe4b92c909343ffdfaa5e4a9ee3)), refs [#200](https://github.com/ykzts/foliolet/issues/200)
* preserve public metadata tags in Delivery and Preview ([#195](https://github.com/ykzts/foliolet/issues/195)) ([d4ca77f](https://github.com/ykzts/foliolet/commit/d4ca77f3f34312b834213b743cf10c0744f9be11))
* support global full-text entry search ([#194](https://github.com/ykzts/foliolet/issues/194)) ([001cdde](https://github.com/ykzts/foliolet/commit/001cdded9a49c2152f0f095b5a9b5cf921dce120))
* support GraphQL string contains filters ([#199](https://github.com/ykzts/foliolet/issues/199)) ([274fa07](https://github.com/ykzts/foliolet/commit/274fa077f71c4ad43e02614ddce8a8e60223696c))
* validate published seed entries offline ([#190](https://github.com/ykzts/foliolet/issues/190)) ([768f1f9](https://github.com/ykzts/foliolet/commit/768f1f973c965437bf913222d53d7544f093cd82))
* warn about ignored Images API parameters ([#192](https://github.com/ykzts/foliolet/issues/192)) ([381fc0d](https://github.com/ykzts/foliolet/commit/381fc0d95e215380716ce862392f1e31ecd98d3d)), refs [#186](https://github.com/ykzts/foliolet/issues/186)

## [0.2.0](https://github.com/ykzts/foliolet/compare/v0.1.4...v0.2.0) (2026-12-28)


### ⚠ BREAKING CHANGES

* Remove `--upgrade-database` from `foliolet serve`. Remove that option from scripts and pass the original `--seed` or `--import` with `--database`. Foliolet backs up and migrates compatible databases on startup. Use `--reset-database` with a seed or export only to replace stored contents.
* When restarting with the original export, databases created before Foliolet imported its field default values may require a one-time `--upgrade-database`. Back up the file and use the original export and the same asset file options. Locally edited content types keep their definitions and can be updated through the Management API.
* Creating an entry, asset or content type with an ID that is already in use now returns the error ID `VersionMismatch` instead of `Conflict`. The status is still 409. This only affects you if a script checks the error ID or the error name of the SDK, for example to skip resources that already exist. Check for `VersionMismatch` or for the status 409 instead.
* When restarting with the original export, databases created before Foliolet imported omitted fields require a one-time `--upgrade-database`. Back up the file and use the original export and asset file options. Edited content types keep their current definitions and can be updated through the Management API.
* Database files now use schema version 4, so a file from an earlier release no longer opens as it is. This only affects you if you pass `--database`. Back up the file and add `--upgrade-database` to a single start with the original seed or export to keep its contents, or pass `--reset-database` to replace them with the seed. Earlier releases cannot open an upgraded file. See [Upgrade with a database file](https://github.com/ykzts/foliolet#upgrade-with-a-database-file).
* Container image tags no longer start with `v`. When you upgrade from `v0.1.4` or earlier, remove the `v` from the image tag, including in `FOLIOLET_VERSION`, Compose files and tools that update the tag for you. Image tags up to `v0.1.4` keep the `v` and stay available, so you can also stay on one of them until you are ready to change.

### Features

* apply default values when entries are created ([#162](https://github.com/ykzts/foliolet/issues/162)) ([829e7b3](https://github.com/ykzts/foliolet/commit/829e7b3b6b23ecd444986a018b402b9d25159edb)), refs [#158](https://github.com/ykzts/foliolet/issues/158)
* change field IDs with newId ([#164](https://github.com/ykzts/foliolet/issues/164)) ([cded0f6](https://github.com/ykzts/foliolet/commit/cded0f6c4ae06a8a6a9bec4c56015f0ac450942a)), refs [#159](https://github.com/ykzts/foliolet/issues/159)
* import Contentful field default values ([#171](https://github.com/ykzts/foliolet/issues/171)) ([9b127a1](https://github.com/ykzts/foliolet/commit/9b127a19b70fbf53502cff4db361545ef7641982))
* list activated content types through the Management API ([#161](https://github.com/ykzts/foliolet/issues/161)) ([508d610](https://github.com/ykzts/foliolet/commit/508d610b1dfa837c33e1aa0b376ea79d9a4114d3)), refs [#154](https://github.com/ykzts/foliolet/issues/154)
* manage content types through the Management API ([#152](https://github.com/ykzts/foliolet/issues/152)) ([4bbb012](https://github.com/ykzts/foliolet/commit/4bbb0121a5bf7ca5e037aaffcf66474df373687d))
* migrate persistent databases on startup ([#172](https://github.com/ykzts/foliolet/issues/172)) ([38387bb](https://github.com/ykzts/foliolet/commit/38387bb7975d9685c0dd49c92b501be3ffc96878))
* publish image tags without the leading v ([#145](https://github.com/ykzts/foliolet/issues/145)) ([c39a289](https://github.com/ykzts/foliolet/commit/c39a289ab78ac286c23f1791c9ea8b1359fc55c6))
* publish latest and minor version image tags ([#150](https://github.com/ykzts/foliolet/issues/150)) ([83f7083](https://github.com/ykzts/foliolet/commit/83f7083afbcebe22a34bbb27b464f4de8eee84d1)), refs [#143](https://github.com/ykzts/foliolet/issues/143)
* return metadata for entries and assets ([#182](https://github.com/ykzts/foliolet/issues/182)) ([5613309](https://github.com/ykzts/foliolet/commit/561330954474a77c75b981cf4f148c50766351ed))
* sign Webhook requests with a configurable secret ([#142](https://github.com/ykzts/foliolet/issues/142)) ([60f1a8d](https://github.com/ykzts/foliolet/commit/60f1a8df4c55357e90565e0fa51074150766f59c)), refs [#138](https://github.com/ykzts/foliolet/issues/138)
* start from a database file without the seed ([#151](https://github.com/ykzts/foliolet/issues/151)) ([b7f6802](https://github.com/ykzts/foliolet/commit/b7f6802eaa5eb10fd2dc35a9109ab9fa0a396ce8)), refs [#148](https://github.com/ykzts/foliolet/issues/148)


### Bug Fixes

* honor omitted fields in Contentful exports ([#167](https://github.com/ykzts/foliolet/issues/167)) ([1557417](https://github.com/ykzts/foliolet/commit/1557417b6321d624d961158621504cb9c9b991ec))
* include assets linked from the last entry level ([#180](https://github.com/ykzts/foliolet/issues/180)) ([2c5ab08](https://github.com/ykzts/foliolet/commit/2c5ab0845039678a24b11c3197d56b40e0a9bd16))
* limit content types to 50 fields ([#166](https://github.com/ykzts/foliolet/issues/166)) ([a431fbb](https://github.com/ykzts/foliolet/commit/a431fbb24721b89c09518e971ae505a6c5356bdb))
* return sys timestamps with three fractional digits ([#179](https://github.com/ykzts/foliolet/issues/179)) ([4ad9c48](https://github.com/ykzts/foliolet/commit/4ad9c48ae9ff9438afa16b8439bb3531ac311cfc))
* return VersionMismatch for updates without a version ([#163](https://github.com/ykzts/foliolet/issues/163)) ([71f898e](https://github.com/ykzts/foliolet/commit/71f898e2d55c382a6526be33c6c9fb6c49d16b5c))
* sort REST resource IDs case-insensitively ([#178](https://github.com/ykzts/foliolet/issues/178)) ([1974b99](https://github.com/ykzts/foliolet/commit/1974b99d13b7ef3a98da3d8ae8b77548d2cf0359))

## [0.1.4](https://github.com/ykzts/foliolet/compare/v0.1.3...v0.1.4) (2026-12-27)


### Features

* enforce unique, regexp and linkContentType when publishing ([#131](https://github.com/ykzts/foliolet/issues/131)) ([5793f83](https://github.com/ykzts/foliolet/commit/5793f833cc46518b1ba32bbdeb0f8cd688a263c7)), refs [#118](https://github.com/ykzts/foliolet/issues/118)
* expose arrays of symbols and links in GraphQL ([#129](https://github.com/ykzts/foliolet/issues/129)) ([e0ef2e6](https://github.com/ykzts/foliolet/commit/e0ef2e6bd052b8e82bdb7f497ca463d67eca96c9)), refs [#115](https://github.com/ykzts/foliolet/issues/115)
* report GraphQL errors for broken links ([#124](https://github.com/ykzts/foliolet/issues/124)) ([2c21b45](https://github.com/ykzts/foliolet/commit/2c21b45d73bae0fdd06e47be6b5461e4dc4719ee)), refs [#110](https://github.com/ykzts/foliolet/issues/110)
* search the words of a field with the match operator ([#127](https://github.com/ykzts/foliolet/issues/127)) ([a004735](https://github.com/ykzts/foliolet/commit/a00473586962d507fd3a44a7ad8a98b9a6904831)), refs [#119](https://github.com/ykzts/foliolet/issues/119)
* serve drafts to GraphQL queries on the preview address ([#125](https://github.com/ykzts/foliolet/issues/125)) ([b084b9d](https://github.com/ykzts/foliolet/commit/b084b9d98aad62a02fa1fa61f827499dd3469484))
* serve Rich Text fields through GraphQL ([#128](https://github.com/ykzts/foliolet/issues/128)) ([ee4a9af](https://github.com/ykzts/foliolet/commit/ee4a9afff3bc792b175f5a84e3754a1ceb5019c9)), refs [#116](https://github.com/ykzts/foliolet/issues/116)
* upgrade schema 2 database files without losing edits ([#130](https://github.com/ykzts/foliolet/issues/130)) ([cbf374d](https://github.com/ykzts/foliolet/commit/cbf374d122430a7db780a51d8483a9889d780bd4)), refs [#120](https://github.com/ykzts/foliolet/issues/120)


### Bug Fixes

* compare drafts in reference filters on the preview address ([#136](https://github.com/ykzts/foliolet/issues/136)) ([16ea3b1](https://github.com/ykzts/foliolet/commit/16ea3b127862b60fc6f81690d5ded2feb0466d76)), refs [#126](https://github.com/ykzts/foliolet/issues/126)
* read integers in any JSON notation ([#122](https://github.com/ykzts/foliolet/issues/122)) ([26c5913](https://github.com/ykzts/foliolet/commit/26c5913c70ff0fea6234518247c4c4012cfa6f4d))

## [0.1.3](https://github.com/ykzts/foliolet/compare/v0.1.2...v0.1.3) (2026-12-26)

> [!WARNING]
> **Database files from v0.1.2 and earlier cannot be opened by v0.1.3.** The
> schema version changed from 2 to 3 for synchronization. This affects you only
> if you use `--database` with an existing file. Without `--database`, state is
> kept in memory and every process starts from the seed.
>
> Startup fails and leaves the old file unchanged. Keep that file, and either
> pass a new path to `--database` to start again from the seed, or keep using
> v0.1.2 with the old file to continue with its contents.
>
> **Do not pass `--reset-database` if you need your local edits.** It initializes
> the file from the seed again, deletes all stored drafts and publications, and
> invalidates sync tokens. See
> [Upgrade with a database file](https://github.com/ykzts/foliolet/blob/main/README.md#upgrade-with-a-database-file).


### Features

* enforce content type validations when publishing entries ([#104](https://github.com/ykzts/foliolet/issues/104)) ([f5d83c9](https://github.com/ykzts/foliolet/commit/f5d83c93087cc994a54c1ad335a1b8e91d14b583)), refs [#85](https://github.com/ykzts/foliolet/issues/85)
* filter delivery entries by linked entries ([#106](https://github.com/ykzts/foliolet/issues/106)) ([fbc4f6e](https://github.com/ykzts/foliolet/commit/fbc4f6ef378f7be6a5ca2279e4ca1f0aee69b979))
* serve a read-only GraphQL Content API ([#108](https://github.com/ykzts/foliolet/issues/108)) ([e27223a](https://github.com/ykzts/foliolet/commit/e27223a6c1eea6f315d74d7a27eea324f518fed9))
* serve drafts through the Preview API ([#105](https://github.com/ykzts/foliolet/issues/105)) ([e4f6ab2](https://github.com/ykzts/foliolet/commit/e4f6ab2b1cd1933aa93773c07498c4657cbf2778)), refs [#87](https://github.com/ykzts/foliolet/issues/87)
* support ne, nin and all filters in delivery collections ([#95](https://github.com/ykzts/foliolet/issues/95)) ([8b42fe7](https://github.com/ykzts/foliolet/commit/8b42fe7583842ed80a238da07c39360f3f56d784)), refs [#88](https://github.com/ykzts/foliolet/issues/88)
* support synchronization with the Delivery SDK ([#102](https://github.com/ykzts/foliolet/issues/102)) ([42a61f2](https://github.com/ykzts/foliolet/commit/42a61f283dab35d74d9766de443794b16b166b07)), refs [#90](https://github.com/ykzts/foliolet/issues/90)
* validate entry fields against the declared content type ([#97](https://github.com/ykzts/foliolet/issues/97)) ([8beeab6](https://github.com/ykzts/foliolet/commit/8beeab6594c0da481cb328fa8c8cf7d8cf7b4975)), refs [#84](https://github.com/ykzts/foliolet/issues/84)


### Bug Fixes

* avoid startup race in smoke test ([#103](https://github.com/ykzts/foliolet/issues/103)) ([dbbf8fd](https://github.com/ykzts/foliolet/commit/dbbf8fd9a98ae6259f3c9b3927b2536da95b7409))
* default delivery collections to publication order ([#94](https://github.com/ykzts/foliolet/issues/94)) ([4d7b900](https://github.com/ykzts/foliolet/commit/4d7b900515ffe59f36e268ffc75c7dccfe057e66))
* reject value filters and ordering on delivery Text fields ([#101](https://github.com/ykzts/foliolet/issues/101)) ([1532b02](https://github.com/ykzts/foliolet/commit/1532b022bb7cbb8c9a9c8ae9307c42936c33d44d))


### Performance Improvements

* read only searched values in delivery collections ([#99](https://github.com/ykzts/foliolet/issues/99)) ([78046b8](https://github.com/ykzts/foliolet/commit/78046b86a5d42dd1d6196aef5016457b63333cbf)), refs [#91](https://github.com/ykzts/foliolet/issues/91)

## [0.1.2](https://github.com/ykzts/foliolet/compare/v0.1.1...v0.1.2) (2026-12-26)


### Features

* add livez and readyz endpoints and a container health check ([#81](https://github.com/ykzts/foliolet/issues/81)) ([31e16fd](https://github.com/ykzts/foliolet/commit/31e16fd4bd570ac839e8f088941c059c3a9ed73a)), refs [#79](https://github.com/ykzts/foliolet/issues/79)
* allow browser applications to read the Delivery API across origins ([#76](https://github.com/ykzts/foliolet/issues/76)) ([ee52b2e](https://github.com/ykzts/foliolet/commit/ee52b2e3280c690f2a2528425a27c772b8e30d89)), refs [#63](https://github.com/ykzts/foliolet/issues/63)
* allow test controls from clients outside loopback ([#68](https://github.com/ykzts/foliolet/issues/68)) ([84d9e3f](https://github.com/ykzts/foliolet/commit/84d9e3f209c9f322a692ea6fb85b3a72113467f4))
* serve asset files downloaded by contentful-export ([#80](https://github.com/ykzts/foliolet/issues/80)) ([ec6e2dc](https://github.com/ykzts/foliolet/commit/ec6e2dce7f6d6aa2e732002201f23a495b78ed9c)), refs [#78](https://github.com/ykzts/foliolet/issues/78)
* serve local asset files referenced by a seed ([#77](https://github.com/ykzts/foliolet/issues/77)) ([021817c](https://github.com/ykzts/foliolet/commit/021817cc85eede4f8f8d690a4756e65fa1185d44)), refs [#72](https://github.com/ykzts/foliolet/issues/72)
* support pagination and content type filters in management lists ([#69](https://github.com/ykzts/foliolet/issues/69)) ([f6178df](https://github.com/ykzts/foliolet/commit/f6178df31e7f6d29c7462c1d04b950e8c8cf0e13)), refs [#62](https://github.com/ykzts/foliolet/issues/62)
* support the select parameter in delivery collections ([#67](https://github.com/ykzts/foliolet/issues/67)) ([21c41fa](https://github.com/ykzts/foliolet/commit/21c41fa65982c072b35a3d6367cfc55a265456ee)), refs [#66](https://github.com/ykzts/foliolet/issues/66)


### Bug Fixes

* accept ISO 8601 dates without a full timestamp in delivery queries ([#75](https://github.com/ykzts/foliolet/issues/75)) ([70b47c4](https://github.com/ykzts/foliolet/commit/70b47c4b28bc0ffe2b9d897d81dc7c7fba2863d3)), refs [#61](https://github.com/ykzts/foliolet/issues/61)
* omit other locales' values of fields that are not localized ([#74](https://github.com/ykzts/foliolet/issues/74)) ([b26aa10](https://github.com/ykzts/foliolet/commit/b26aa10de0203e103b8021f6e74f5cdf534aec1b)), refs [#70](https://github.com/ykzts/foliolet/issues/70)
* return default-locale values for fields that are not localized ([#71](https://github.com/ykzts/foliolet/issues/71)) ([c395e34](https://github.com/ykzts/foliolet/commit/c395e345a009c7f4dcb3bfcb8305bc71cb0cfa00)), refs [#60](https://github.com/ykzts/foliolet/issues/60)

## [0.1.1](https://github.com/ykzts/foliolet/compare/v0.1.0...v0.1.1) (2026-12-26)


### Bug Fixes

* reject management requests from foreign origins and hosts ([#65](https://github.com/ykzts/foliolet/issues/65)) ([46e4df0](https://github.com/ykzts/foliolet/commit/46e4df034b008b8e492cd21657b7eef14bfe93c9))


### Performance Improvements

* skip the seed digest for in-memory databases ([#57](https://github.com/ykzts/foliolet/issues/57)) ([1fd66c6](https://github.com/ykzts/foliolet/commit/1fd66c6620cb473f6451c63bc2793d518c75072f)), refs [#54](https://github.com/ykzts/foliolet/issues/54)

## 0.1.0 (2026-12-26)


### Features

* add deterministic reset and webhook delivery checks ([#34](https://github.com/ykzts/foliolet/issues/34)) ([864db9a](https://github.com/ykzts/foliolet/commit/864db9a19ef754ffe1681d4de0ac2b51b6033c75)), refs [#12](https://github.com/ykzts/foliolet/issues/12)
* add management api entry crud and version locking ([#30](https://github.com/ykzts/foliolet/issues/30)) ([043918e](https://github.com/ykzts/foliolet/commit/043918ebfcbcc52673c78cae3a1c9bc68e7d57ac)), refs [#9](https://github.com/ykzts/foliolet/issues/9)
* bootstrap the foliolet HTTP server ([#21](https://github.com/ykzts/foliolet/issues/21)) ([c2f33bb](https://github.com/ykzts/foliolet/commit/c2f33bb2535a3c4870ff4c6b03d71b1d4fa74026))
* dispatch local webhooks for committed entry changes ([#33](https://github.com/ykzts/foliolet/issues/33)) ([156c48b](https://github.com/ykzts/foliolet/commit/156c48ba5afdd592dbd7b4c30c5c1ddf6d9d93db)), refs [#11](https://github.com/ykzts/foliolet/issues/11)
* extend management editing and publication to assets ([#47](https://github.com/ykzts/foliolet/issues/47)) ([6193410](https://github.com/ykzts/foliolet/commit/61934104dbf93b584252d086b2f00a2f2600d955)), refs [#16](https://github.com/ykzts/foliolet/issues/16)
* filter order and paginate delivery collections ([#31](https://github.com/ykzts/foliolet/issues/31)) ([d014ff8](https://github.com/ykzts/foliolet/commit/d014ff8717d02eff319838d5f1ab56884881df8e)), refs [#8](https://github.com/ykzts/foliolet/issues/8)
* import contentful export files as local seeds ([#46](https://github.com/ykzts/foliolet/issues/46)) ([e4c2fa2](https://github.com/ykzts/foliolet/commit/e4c2fa24c146ad530ad60d03357d78d90744e278))
* include linked resources in delivery collections ([#29](https://github.com/ykzts/foliolet/issues/29)) ([4292e8d](https://github.com/ykzts/foliolet/commit/4292e8ded655b31693436a1e5cb0b862bffa38d4)), refs [#7](https://github.com/ykzts/foliolet/issues/7)
* initialize an isolated sqlite store from the seed ([#26](https://github.com/ykzts/foliolet/issues/26)) ([5f25b1f](https://github.com/ykzts/foliolet/commit/5f25b1f0fab87660944434f9e56a8c97fac55b1f)), refs [#3](https://github.com/ykzts/foliolet/issues/3)
* keep local state in an opt-in database file ([#49](https://github.com/ykzts/foliolet/issues/49)) ([ec3c6e1](https://github.com/ykzts/foliolet/commit/ec3c6e1d75ce9f88ba42378baea39292b6bf74f7)), refs [#19](https://github.com/ykzts/foliolet/issues/19)
* load deterministic JSON seed fixtures ([#24](https://github.com/ykzts/foliolet/issues/24)) ([9b3e911](https://github.com/ykzts/foliolet/commit/9b3e911238679ea029187b71364eb5e5465699a1)), refs [#2](https://github.com/ykzts/foliolet/issues/2)
* manage webhook subscriptions through the management api ([#50](https://github.com/ykzts/foliolet/issues/50)) ([813410e](https://github.com/ykzts/foliolet/commit/813410e01aa6052483adc94eb22026066c81bb9e)), refs [#18](https://github.com/ykzts/foliolet/issues/18)
* publish and unpublish entries atomically ([#32](https://github.com/ykzts/foliolet/issues/32)) ([07c087a](https://github.com/ykzts/foliolet/commit/07c087aef11cc3dbf5ec638a2922bd08b11d580d)), refs [#10](https://github.com/ykzts/foliolet/issues/10)
* resolve localized delivery fields and fallbacks ([#28](https://github.com/ykzts/foliolet/issues/28)) ([3204551](https://github.com/ykzts/foliolet/commit/32045516ff421b55b47bbd25a80b9eb9c40ca175)), refs [#6](https://github.com/ykzts/foliolet/issues/6)
* serve published entries and assets through the delivery api ([#27](https://github.com/ykzts/foliolet/issues/27)) ([2f1b3d0](https://github.com/ykzts/foliolet/commit/2f1b3d00a36223ab1ee402cbe25156036b2c8f89)), refs [#5](https://github.com/ykzts/foliolet/issues/5)
* simulate webhook retries, timeouts and duplicate deliveries ([#48](https://github.com/ykzts/foliolet/issues/48)) ([bd7d8b1](https://github.com/ykzts/foliolet/commit/bd7d8b1f7dbc99d1e53e52e9f71a7c9ba09ddeaa)), refs [#17](https://github.com/ykzts/foliolet/issues/17)
