# Changelog

## [0.11.0](https://github.com/HyperbolicLabs/torus/compare/v0.10.0...v0.11.0) (2026-12-10)


### Features

* **cli:** publish from private --ui previews ([#73](https://github.com/HyperbolicLabs/torus/issues/73)) ([004d681](https://github.com/HyperbolicLabs/torus/commit/004d6816044347e13670004b4e2e16e0f75d504e))


### Bug Fixes

* record VM or bare metal for runs inside a container ([#74](https://github.com/HyperbolicLabs/torus/issues/74)) ([4234cc4](https://github.com/HyperbolicLabs/torus/commit/4234cc4d388d4f7c72b632d587ca258f6322e6ce))

## [0.10.0](https://github.com/HyperbolicLabs/torus/compare/v0.9.2...v0.10.0) (2026-12-09)


### Features

* Adds Nix dev env flake ([#68](https://github.com/HyperbolicLabs/torus/issues/68)) ([b070c94](https://github.com/HyperbolicLabs/torus/commit/b070c940cbcb78e8fec557850ed2db6712e6ef71))
* **collect:** record NCCL settings from NCCL's config files ([#72](https://github.com/HyperbolicLabs/torus/issues/72)) ([0871092](https://github.com/HyperbolicLabs/torus/commit/087109220b9bb5abd6791f2a90afbb40f11c1a08))

## [0.9.2](https://github.com/HyperbolicLabs/torus/compare/v0.9.1...v0.9.2) (2026-12-04)


### Bug Fixes

* **collect:** a GPU named SXM is SXM without an NVLink peer ([#66](https://github.com/HyperbolicLabs/torus/issues/66)) ([f006e24](https://github.com/HyperbolicLabs/torus/commit/f006e24ce615170e1ee674a259d535c1522414f8))

## [0.9.1](https://github.com/HyperbolicLabs/torus/compare/v0.9.0...v0.9.1) (2026-12-04)


### Bug Fixes

* **api:** public result lists return up to 25 results ([#64](https://github.com/HyperbolicLabs/torus/issues/64)) ([9bbda98](https://github.com/HyperbolicLabs/torus/commit/9bbda983822d49e926aa4577961aa134ab1e0602))

## [0.9.0](https://github.com/HyperbolicLabs/torus/compare/v0.8.1...v0.9.0) (2026-12-04)


### Features

* **cli:** torus login, logout and whoami; submit as your account ([#61](https://github.com/HyperbolicLabs/torus/issues/61)) ([1429ba5](https://github.com/HyperbolicLabs/torus/commit/1429ba54c9778ca7d5b54f95ebd48dd8a581bc14))


### Bug Fixes

* **cli:** call a personal account personal ([#63](https://github.com/HyperbolicLabs/torus/issues/63)) ([d1ca395](https://github.com/HyperbolicLabs/torus/commit/d1ca395dbd670501c9d3ca88a77c443186a29ec9))

## [0.8.1](https://github.com/HyperbolicLabs/torus/compare/v0.8.0...v0.8.1) (2026-12-04)


### Bug Fixes

* **nccl:** find the all_reduce_perf_mpi build NGC containers ship ([#59](https://github.com/HyperbolicLabs/torus/issues/59)) ([dad625f](https://github.com/HyperbolicLabs/torus/commit/dad625fdbeec03cd5614709ca9b65769c2d7dc0b))

## [0.8.0](https://github.com/HyperbolicLabs/torus/compare/v0.7.0...v0.8.0) (2026-12-04)


### ⚠ BREAKING CHANGES

* **nccl:** find nccl-tests on the host; never download or build it ([#57](https://github.com/HyperbolicLabs/torus/issues/57))

### Features

* **nccl:** find nccl-tests on the host; never download or build it ([#57](https://github.com/HyperbolicLabs/torus/issues/57)) ([3166876](https://github.com/HyperbolicLabs/torus/commit/3166876f57b9b9c71ba5b1b9aed3b8b2d0c02327))

## [0.7.0](https://github.com/HyperbolicLabs/torus/compare/v0.6.1...v0.7.0) (2026-12-04)


### Miscellaneous Chores

* move the hosted service to a private repository ([#55](https://github.com/HyperbolicLabs/torus/issues/55)) ([22404de](https://github.com/HyperbolicLabs/torus/commit/22404de0575e3da6d3556bad8b0ebdd3bf22859c))

## [0.6.1](https://github.com/HyperbolicLabs/torus/compare/v0.6.0...v0.6.1) (2026-12-04)


### Bug Fixes

* **web:** keep the install command's flag level on iPhone ([#51](https://github.com/HyperbolicLabs/torus/issues/51)) ([8f32d95](https://github.com/HyperbolicLabs/torus/commit/8f32d952496e1bf723e0fe232a3370464762f170))

## [0.6.0](https://github.com/HyperbolicLabs/torus/compare/v0.5.0...v0.6.0) (2026-12-04)


### Features

* **web:** VM or bare metal on the lists; rank among the same GPU count ([#48](https://github.com/HyperbolicLabs/torus/issues/48)) ([43df2a1](https://github.com/HyperbolicLabs/torus/commit/43df2a1678d08a99d7f2c2131d0163ed42a3e10a))


### Bug Fixes

* **store:** memory filter of 2 GiB or more no longer fails with a 500 ([#47](https://github.com/HyperbolicLabs/torus/issues/47)) ([74929e1](https://github.com/HyperbolicLabs/torus/commit/74929e116bb5bc65d94be2b5dc9e970101af01c3))
* **web:** header says "hosted by hyperbolic" ([#49](https://github.com/HyperbolicLabs/torus/issues/49)) ([0a0aaf4](https://github.com/HyperbolicLabs/torus/commit/0a0aaf4a7964f8f380d1fcb0d70aae83e8c3cc88))

## [0.5.0](https://github.com/HyperbolicLabs/torus/compare/v0.4.1...v0.5.0) (2026-12-04)


### Features

* **web:** compare two to four results side by side ([#45](https://github.com/HyperbolicLabs/torus/issues/45)) ([7705839](https://github.com/HyperbolicLabs/torus/commit/7705839f3abdf0a01cd183fd9572b9bcc7f3724d))
* **web:** link previews show the torus, and a new home subhead ([#46](https://github.com/HyperbolicLabs/torus/issues/46)) ([f43b681](https://github.com/HyperbolicLabs/torus/commit/f43b6815ab6c9aa2542708641551e7e2efdf33a9))


### Bug Fixes

* **web:** show dates in the reader's time zone, shorter in lists ([#43](https://github.com/HyperbolicLabs/torus/issues/43)) ([ec65919](https://github.com/HyperbolicLabs/torus/commit/ec65919d5b21a5cb572b1405edd52a70b415e4b5))

## [0.4.1](https://github.com/HyperbolicLabs/torus/compare/v0.4.0...v0.4.1) (2026-12-03)


### Bug Fixes

* **schema:** reserve provider and region labels until submissions are authenticated ([#40](https://github.com/HyperbolicLabs/torus/issues/40)) ([5325a0f](https://github.com/HyperbolicLabs/torus/commit/5325a0fb588b8b811425777bea61e37ddbc839c6))
* **web:** put the install command's flag on the line's baseline, at its size ([#42](https://github.com/HyperbolicLabs/torus/issues/42)) ([cf16cd3](https://github.com/HyperbolicLabs/torus/commit/cf16cd36894a2c2ce75e50e02546ab4e96a235d5))

## [0.4.0](https://github.com/HyperbolicLabs/torus/compare/v0.3.1...v0.4.0) (2026-12-03)


### Features

* **bench:** warm up each message size before timing it, more across hosts ([#37](https://github.com/HyperbolicLabs/torus/issues/37)) ([bc223cf](https://github.com/HyperbolicLabs/torus/commit/bc223cf773eaab823fbf7520cecf8da14bd11d08))


### Bug Fixes

* **bench:** scale warm-up with --iters, allow --warmup 0, forward it only when set ([#39](https://github.com/HyperbolicLabs/torus/issues/39)) ([337c772](https://github.com/HyperbolicLabs/torus/commit/337c7722d8bf1a966cf534f4144ec38dfc64794d))
* **nccl:** pick nccl-tests by inspecting it and launch it the way it was built ([#34](https://github.com/HyperbolicLabs/torus/issues/34)) ([b38fd50](https://github.com/HyperbolicLabs/torus/commit/b38fd509f744ec6b88550597b2e19ad4a9eb185e))
* normalize A100 SXM product names to A100-SXM ([#33](https://github.com/HyperbolicLabs/torus/issues/33)) ([0414f90](https://github.com/HyperbolicLabs/torus/commit/0414f90e4308579204bc15c67043bc2ee47b6914))
* **server:** bound what one request can cost, and stop document copies granting control ([#36](https://github.com/HyperbolicLabs/torus/issues/36)) ([b016cdf](https://github.com/HyperbolicLabs/torus/commit/b016cdfe394fc3b8aa3a5e7f1d1894eaae1d7340))
* **server:** finish the hardening from review: logs, upload budget, limits in the schema ([#38](https://github.com/HyperbolicLabs/torus/issues/38)) ([d062e56](https://github.com/HyperbolicLabs/torus/commit/d062e5648438435aae4ca4ce40034f08779d8673))

## [0.3.1](https://github.com/HyperbolicLabs/torus/compare/v0.3.0...v0.3.1) (2026-12-03)


### Bug Fixes

* **web:** center the docs page on wide screens ([#31](https://github.com/HyperbolicLabs/torus/issues/31)) ([62c2e3e](https://github.com/HyperbolicLabs/torus/commit/62c2e3e42df5e242f86df8345a1650fc968a22c1))

## [0.3.0](https://github.com/HyperbolicLabs/torus/compare/v0.2.2...v0.3.0) (2026-12-03)


### Features

* **server:** classify results with rules; unrank what isn't comparable ([#30](https://github.com/HyperbolicLabs/torus/issues/30)) ([6b17c6f](https://github.com/HyperbolicLabs/torus/commit/6b17c6f54152da724879c76bab8d014d4fc0da57))
* **web:** Hyperbolic favicon ([#28](https://github.com/HyperbolicLabs/torus/issues/28)) ([e9b7df9](https://github.com/HyperbolicLabs/torus/commit/e9b7df9d1c89054ad1e6135a7c30fdc994493810))

## [0.2.2](https://github.com/HyperbolicLabs/torus/compare/v0.2.1...v0.2.2) (2026-12-03)


### Bug Fixes

* **server:** publish every NCCL variable unless it may identify a host ([#27](https://github.com/HyperbolicLabs/torus/issues/27)) ([075dc8e](https://github.com/HyperbolicLabs/torus/commit/075dc8e30c65867336eaabb7fde58c28db7ed2b5))
* **server:** publish NCCL channel and transport tuning values ([#25](https://github.com/HyperbolicLabs/torus/issues/25)) ([765291a](https://github.com/HyperbolicLabs/torus/commit/765291a0bef3393c45f472c5d0047f2d0039711a))

## [0.2.1](https://github.com/HyperbolicLabs/torus/compare/v0.2.0...v0.2.1) (2026-12-03)


### Bug Fixes

* **bench:** record the NCCL settings multi-node runs use ([#24](https://github.com/HyperbolicLabs/torus/issues/24)) ([507557d](https://github.com/HyperbolicLabs/torus/commit/507557d635b7a343e5ce7bf8ccd647f8d7813e3a))
* **web:** docs sit on a solid sheet over the dotted background ([#21](https://github.com/HyperbolicLabs/torus/issues/21)) ([c934a6f](https://github.com/HyperbolicLabs/torus/commit/c934a6f19f9f6cde90d2dc1fa5d375f9ecf6b131))
* **web:** versioned static asset URLs ([#23](https://github.com/HyperbolicLabs/torus/issues/23)) ([5d60550](https://github.com/HyperbolicLabs/torus/commit/5d60550ad90b744dfba0e83e0b3089aa4a3cfe92))

## [0.2.0](https://github.com/HyperbolicLabs/torus/compare/v0.1.2...v0.2.0) (2026-12-03)


### Features

* **web:** /docs page covering the CLI, results, API and self-hosting ([#16](https://github.com/HyperbolicLabs/torus/issues/16)) ([55ee467](https://github.com/HyperbolicLabs/torus/commit/55ee467e8419e99624cdfc3a7822b95490368ca3))
* **web:** tighter docs with reference tables; shorter hero subtitle ([#20](https://github.com/HyperbolicLabs/torus/issues/20)) ([23a65a8](https://github.com/HyperbolicLabs/torus/commit/23a65a8165bc9b396065a997770f9ed937a0b732))

## [0.1.2](https://github.com/HyperbolicLabs/torus/compare/v0.1.1...v0.1.2) (2026-12-03)


### Bug Fixes

* **cli:** publish hint names the endpoint the run used ([#14](https://github.com/HyperbolicLabs/torus/issues/14)) ([a931085](https://github.com/HyperbolicLabs/torus/commit/a931085bd9cdaaaa7fe3052b0cec121c52a62873))

## [0.1.1](https://github.com/HyperbolicLabs/torus/compare/v0.1.0...v0.1.1) (2026-12-03)


### Bug Fixes

* **web:** all_reduce column stays on screen on phones ([#13](https://github.com/HyperbolicLabs/torus/issues/13)) ([249c56c](https://github.com/HyperbolicLabs/torus/commit/249c56c7080fb8bcffa04dc5c2f4eecb3f6905a8))
* **web:** install command wraps on phones; brighter torus on small screens ([#11](https://github.com/HyperbolicLabs/torus/issues/11)) ([507f7e0](https://github.com/HyperbolicLabs/torus/commit/507f7e088bd1c858eb76a124d9fd8f37e8847b1f))

## 0.1.0 (2026-12-03)


### Features

* **cli:** results stay local unless --submit; --ui prints a view link ([afbedb5](https://github.com/HyperbolicLabs/torus/commit/afbedb53688345998c60447d4a00518676b50c70))
* **cluster:** environment detectors and ssh settings for multi-node ([cba5508](https://github.com/HyperbolicLabs/torus/commit/cba5508c52d393e33da644c3feaa21b558f3c42b))
* CPU and memory as headline facts, size charts on result pages ([64b5680](https://github.com/HyperbolicLabs/torus/commit/64b5680fca25eddc87566f3cc10377b89a52f3e2))
* initial torus CLI, schema, docs and community files ([14320e6](https://github.com/HyperbolicLabs/torus/commit/14320e66d0855afaae7fce80476600191c2a2298))
* land the reviewed v1 stack ([#3](https://github.com/HyperbolicLabs/torus/issues/3)–[#7](https://github.com/HyperbolicLabs/torus/issues/7)) on main ([94e9870](https://github.com/HyperbolicLabs/torus/commit/94e98702533783eeb9824ed2399e26f479407c42))
* results server, public API and landing page ([5319f04](https://github.com/HyperbolicLabs/torus/commit/5319f04b7d1e75350ba8337761522116c4f28471))
* **server:** torus-server with public and admin listeners and landing page ([1369f0a](https://github.com/HyperbolicLabs/torus/commit/1369f0a60a0abe7c8bf1a638319e5677b0c3c84f))
* **store:** postgres store with public/private split and embedded migrations ([d24ad5c](https://github.com/HyperbolicLabs/torus/commit/d24ad5c86f3ecec1dfe39278d002354118d9b262))
* **web:** /view draws a result from its link, in the browser ([a21b1bd](https://github.com/HyperbolicLabs/torus/commit/a21b1bd46e255879a8b3097c284201b517fcaaf1))
* **web:** cap public list at 10 with account CTA, animated back link, hosted-by wordmark ([fc3789e](https://github.com/HyperbolicLabs/torus/commit/fc3789ed9bb09918f3b62402b0da40ac36fe9a06))
* **web:** full results page with GPU, nodes, CPU and memory filters ([9274070](https://github.com/HyperbolicLabs/torus/commit/9274070ea6d462364efa2c5f8ca563e53dd16910))
* **web:** landing page shows how to publish with a run or a saved run ([3b3efd9](https://github.com/HyperbolicLabs/torus/commit/3b3efd9f257c3fc335b5813b341ef29314805447))
* **web:** live torus visual with 2D-torus all_reduce animation ([77e733d](https://github.com/HyperbolicLabs/torus/commit/77e733d18bff4883ec670422ea60b772086c4173))
* **web:** one install line with a private/publish switch; shorter copy ([f21cd9e](https://github.com/HyperbolicLabs/torus/commit/f21cd9efe5354f58151751e3947c3ab0e0557a45))


### Bug Fixes

* install.sh and the landing command point at the serving deployment ([897e37e](https://github.com/HyperbolicLabs/torus/commit/897e37ee12fa36539b8c649804123909873300ae))
* **web:** calmer back link, right-aligned with the result header ([bbbbf57](https://github.com/HyperbolicLabs/torus/commit/bbbbf5769265ada8760959772088c04047e26f37))
* **web:** drop icon from back link ([f541e62](https://github.com/HyperbolicLabs/torus/commit/f541e622ec821e9bfe7524bd1deef2981bbf8393))
* **web:** drop privacy line from landing page subtitle ([107b648](https://github.com/HyperbolicLabs/torus/commit/107b648cff138be9051f4c05e85af8d2e19e4e09))
* **web:** headline says open GPU benchmarks ([272af07](https://github.com/HyperbolicLabs/torus/commit/272af07ec9cfd1e4b8440958a47a129438731248))
* **web:** hyperbolic.ai in the brand color under the wordmark ([4a127f8](https://github.com/HyperbolicLabs/torus/commit/4a127f82d5ed89ca464340d2746c39fda488f6a8))
* **web:** landing shows only the publish command ([26fbfab](https://github.com/HyperbolicLabs/torus/commit/26fbfabd114cf0868a66f9a13592876e55f6de3c))
* **web:** landing table links rows from the GPU cell ([15751a3](https://github.com/HyperbolicLabs/torus/commit/15751a395c910335d8508f8b6804fbd4c7ef72f1))
* **web:** larger, conventional back link ([ecb2293](https://github.com/HyperbolicLabs/torus/commit/ecb229391ed982a921bb805eeb315392c0b8b6bb))
