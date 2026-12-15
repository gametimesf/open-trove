# Changelog

## [1.17.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.16.0...open-trove-v1.17.0) (2026-12-15)


### Features

* site links and comments follow single-page app views ([#67](https://github.com/gametimesf/open-trove/issues/67)) ([4b7fc6c](https://github.com/gametimesf/open-trove/commit/4b7fc6c58b8a4a9a9dc12da4b43adb238599b8fc))


### Bug Fixes

* **deps:** bump golang.org/x/net to v0.64.0 for GO-2026-7052 ([#66](https://github.com/gametimesf/open-trove/issues/66)) ([ec8fdd3](https://github.com/gametimesf/open-trove/commit/ec8fdd32f2550ae0d0ddb8ea201f8beee48626ac))
* focus older comments when their page opens on another view ([#69](https://github.com/gametimesf/open-trove/issues/69)) ([cd19f6e](https://github.com/gametimesf/open-trove/commit/cd19f6e9adf36a2228747ca9c9f63d3f69abfd44))

## [1.16.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.15.0...open-trove-v1.16.0) (2026-12-09)


### Features

* agent plugin that teaches coding agents to use Trove ([#61](https://github.com/gametimesf/open-trove/issues/61)) ([b69d8c1](https://github.com/gametimesf/open-trove/commit/b69d8c1fa3ba0d5940c134572470222e43aac0d6))


### Bug Fixes

* **deps:** patch Echo, gorilla/websocket and Go for open advisories ([#62](https://github.com/gametimesf/open-trove/issues/62)) ([054c5f9](https://github.com/gametimesf/open-trove/commit/054c5f9679280ebc1597f7ad8041356790ec6810))

## [1.15.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.14.1...open-trove-v1.15.0) (2026-10-30)


### Features

* remember allowed intake verdicts so re-uploads only inspect changes ([#58](https://github.com/gametimesf/open-trove/issues/58)) ([6d2b7be](https://github.com/gametimesf/open-trove/commit/6d2b7beb1373fbc5d0d1375a59157958925ad78b))


### Bug Fixes

* inspect site files concurrently so large ZIP uploads finish ([#57](https://github.com/gametimesf/open-trove/issues/57)) ([09893e0](https://github.com/gametimesf/open-trove/commit/09893e055c7c4cbbcf2392c425820d375df795e2))

## [1.14.1](https://github.com/gametimesf/open-trove/compare/open-trove-v1.14.0...open-trove-v1.14.1) (2026-10-29)


### Bug Fixes

* hash changes on an open viewer navigate the document ([#55](https://github.com/gametimesf/open-trove/issues/55)) ([ca41710](https://github.com/gametimesf/open-trove/commit/ca41710ec179e9c4bc2953ca261a86d8ea7b7a8d))

## [1.14.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.13.0...open-trove-v1.14.0) (2026-10-29)


### Features

* comments and links navigate into slides, tabs and other pages ([#53](https://github.com/gametimesf/open-trove/issues/53)) ([e5ac706](https://github.com/gametimesf/open-trove/commit/e5ac7060a3dced2cbe4dab8df18d76fa15c29ec9)), closes [#52](https://github.com/gametimesf/open-trove/issues/52)

## [1.13.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.12.0...open-trove-v1.13.0) (2026-10-29)


### Features

* artifact versions and conditional overwrite ([#47](https://github.com/gametimesf/open-trove/issues/47)) ([77cb77d](https://github.com/gametimesf/open-trove/commit/77cb77daf6e134ca0a16cde42c967b9ca88bc631))
* upload hints for link previews and outdated clients ([#50](https://github.com/gametimesf/open-trove/issues/50)) ([98c1891](https://github.com/gametimesf/open-trove/commit/98c1891f0d9cfe1f5ce38990284c5f975365b3f1))


### Bug Fixes

* **deps:** bump github.com/labstack/echo/v4 to v4.16.1 ([#51](https://github.com/gametimesf/open-trove/issues/51)) ([7c79bd2](https://github.com/gametimesf/open-trove/commit/7c79bd2d146d317e41a2c50a86ae505044435188))
* **deps:** bump golang.org/x/net to v0.62.0 ([#48](https://github.com/gametimesf/open-trove/issues/48)) ([6ff706f](https://github.com/gametimesf/open-trove/commit/6ff706f462c6db9e548a5e1b40cbb28570bd6b5b))

## [1.12.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.11.0...open-trove-v1.12.0) (2026-10-27)


### Features

* ask the sharer before previewing where guests or unknown people can read ([#45](https://github.com/gametimesf/open-trove/issues/45)) ([a4bcb63](https://github.com/gametimesf/open-trove/commit/a4bcb638d070600dffac79d24f65d942d033ae5f))

## [1.11.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.10.0...open-trove-v1.11.0) (2026-10-27)


### Features

* MCP tool calls carry the caller's verified identity ([#43](https://github.com/gametimesf/open-trove/issues/43)) ([c08f511](https://github.com/gametimesf/open-trove/commit/c08f511daf443e51aa42b7c5abb568dbbb15f12f))

## [1.10.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.9.0...open-trove-v1.10.0) (2026-10-27)


### Features

* comment links open the comments sidebar on the thread ([#41](https://github.com/gametimesf/open-trove/issues/41)) ([2bf7b0f](https://github.com/gametimesf/open-trove/commit/2bf7b0ffc48b2c024603857344f52af9f7933440))

## [1.9.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.8.0...open-trove-v1.9.0) (2026-10-26)


### Features

* author preview cards for Slack link previews ([#39](https://github.com/gametimesf/open-trove/issues/39)) ([02ae25c](https://github.com/gametimesf/open-trove/commit/02ae25c87774a50f66f9b6a1012618e1d0e2c08e))

## [1.8.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.7.0...open-trove-v1.8.0) (2026-10-26)


### Features

* rich Slack link previews from artifact content ([#37](https://github.com/gametimesf/open-trove/issues/37)) ([fd8e4b3](https://github.com/gametimesf/open-trove/commit/fd8e4b319d2e130539c29ef8ee0d74effbd0a3de))

## [1.7.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.6.0...open-trove-v1.7.0) (2026-10-24)


### Features

* comment activity notifications domain ([#34](https://github.com/gametimesf/open-trove/issues/34)) ([00e4b4e](https://github.com/gametimesf/open-trove/commit/00e4b4eabc00b339fb5f86a79b737516cbb7ed4c))
* Slack app for comment DMs and link previews ([#36](https://github.com/gametimesf/open-trove/issues/36)) ([ef6e241](https://github.com/gametimesf/open-trove/commit/ef6e2416cb1a1966098e91ffef329aaa5321387a))

## [1.6.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.5.0...open-trove-v1.6.0) (2026-10-24)


### Features

* personal access tokens for API and MCP clients ([#31](https://github.com/gametimesf/open-trove/issues/31)) ([531c844](https://github.com/gametimesf/open-trove/commit/531c844f574c6467e6544895026915e633cee8ac))
* verify identity-proxy JWTs with off/shadow/enforce modes ([#29](https://github.com/gametimesf/open-trove/issues/29)) ([737a10d](https://github.com/gametimesf/open-trove/commit/737a10dce3db0a556bd70585889f69e6d6c01c49))


### Bug Fixes

* exclude browser icon routes from MCP tools ([#30](https://github.com/gametimesf/open-trove/issues/30)) ([02b2d9c](https://github.com/gametimesf/open-trove/commit/02b2d9c16a6afc521a5910f3e2202c33dfbb4547))
* refuse to delete internal objects through the delete route ([#33](https://github.com/gametimesf/open-trove/issues/33)) ([a32668d](https://github.com/gametimesf/open-trove/commit/a32668d31ce9dff335aa41608234bf859f4fb762))

## [1.5.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.4.0...open-trove-v1.5.0) (2026-10-24)


### Features

* random T-cube favicon with PNG fallback ([#24](https://github.com/gametimesf/open-trove/issues/24)) ([d8b843a](https://github.com/gametimesf/open-trove/commit/d8b843a50467f28ef44f9afb454b1737a0c91c5b))


### Bug Fixes

* restore CI with pullable MinIO and patched Go dependencies ([#25](https://github.com/gametimesf/open-trove/issues/25)) ([38d6b74](https://github.com/gametimesf/open-trove/commit/38d6b74d1e3702592a068fb2e8acff57dce37148))

## [1.4.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.3.0...open-trove-v1.4.0) (2026-09-14)


### Features

* support operator-owned image builds ([#21](https://github.com/gametimesf/open-trove/issues/21)) ([e4f6276](https://github.com/gametimesf/open-trove/commit/e4f6276ce5af66ad9b0a7b45384634421b1f9f46))

## [1.3.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.2.0...open-trove-v1.3.0) (2026-09-14)


### Features

* extend the embedded agent guide with local instructions ([#19](https://github.com/gametimesf/open-trove/issues/19)) ([506b638](https://github.com/gametimesf/open-trove/commit/506b638bd8497e0d73928dd00bd77737587b47d0))

## [1.2.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.1.1...open-trove-v1.2.0) (2026-09-10)


### Features

* support deployment-owned llms.txt overrides ([#17](https://github.com/gametimesf/open-trove/issues/17)) ([5b01bfd](https://github.com/gametimesf/open-trove/commit/5b01bfd5d286f67f58ef3f9d2d8f04b7eb4de489))

## [1.1.1](https://github.com/gametimesf/open-trove/compare/open-trove-v1.1.0...open-trove-v1.1.1) (2026-09-09)


### Bug Fixes

* capture complete My Trove activity and uploader attribution ([7997d95](https://github.com/gametimesf/open-trove/commit/7997d954f2c731506fc142812e15ee6d01257a92))

## [1.1.0](https://github.com/gametimesf/open-trove/compare/open-trove-v1.0.2...open-trove-v1.1.0) (2026-08-10)


### Features

* submit comments with command enter ([#10](https://github.com/gametimesf/open-trove/issues/10)) ([5862f4c](https://github.com/gametimesf/open-trove/commit/5862f4c15e195fe0d4f2c1f58acda74cf2317175))

## [1.0.2](https://github.com/gametimesf/open-trove/compare/open-trove-v1.0.1...open-trove-v1.0.2) (2026-07-31)


### Bug Fixes

* sort recent views by access time ([#8](https://github.com/gametimesf/open-trove/issues/8)) ([d94fc90](https://github.com/gametimesf/open-trove/commit/d94fc90feab29a06fb836031ea02989b25b84268))

## [1.0.1](https://github.com/gametimesf/open-trove/compare/open-trove-v1.0.0...open-trove-v1.0.1) (2026-07-30)


### Bug Fixes

* pin GitHub Actions dependencies ([#3](https://github.com/gametimesf/open-trove/issues/3)) ([1a76b5b](https://github.com/gametimesf/open-trove/commit/1a76b5b9b604420dae1a8953f13a524b03e45150))

## 1.0.0 (2026-07-30)


### Features

* make open-trove the portable application upstream ([cd3d0dd](https://github.com/gametimesf/open-trove/commit/cd3d0ddbc0ef340f6943eacf44f3be09e346160c))
* trove — file sharing service with MCP support ([adae0e2](https://github.com/gametimesf/open-trove/commit/adae0e2f25366f9bb0ec4541a09f638bc4a9233c))
