# Changelog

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
