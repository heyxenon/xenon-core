# Changelog

## [0.3.0](https://github.com/heyxenon/xenon-core/compare/v0.2.1...v0.3.0) (2026-12-21)


### Features

* **images:** container images for xenon-relay and xenon-join ([#17](https://github.com/heyxenon/xenon-core/issues/17)) ([60c2a9c](https://github.com/heyxenon/xenon-core/commit/60c2a9cef910f6394b2e490a2a380b9ff4f18305))
* **lend:** use a model running on another of your devices ([#56](https://github.com/heyxenon/xenon-core/issues/56)) ([2a391db](https://github.com/heyxenon/xenon-core/commit/2a391dbb6301a2d760fe2a2598741881880775b6))
* **network:** delete the account from the app, and report answers in it ([#14](https://github.com/heyxenon/xenon-core/issues/14)) ([674cc90](https://github.com/heyxenon/xenon-core/commit/674cc90cfc1822d3bd86b920ff494afc1285b681))
* **store:** a store build that never acts on its own device itself ([ab65be7](https://github.com/heyxenon/xenon-core/commit/ab65be7c867e292243ba33c5027fc07ff3a0d5aa))
* **store:** build the store library for the Mac too ([#54](https://github.com/heyxenon/xenon-core/issues/54)) ([1404a75](https://github.com/heyxenon/xenon-core/commit/1404a753e26c7a249aa1e8af68b44d47624b664d))
* **words:** words for the store builds ([#13](https://github.com/heyxenon/xenon-core/issues/13)) ([a219f1a](https://github.com/heyxenon/xenon-core/commit/a219f1a9b836c4154d20714aab9b9f0eca41ba9d))


### Bug Fixes

* **control:** keyboards learn an iPhone's bond after it rejoins or a first ask fails ([#49](https://github.com/heyxenon/xenon-core/issues/49)) ([1b66ef0](https://github.com/heyxenon/xenon-core/commit/1b66ef043ef215905d40e8e56956442b7610eedb))
* **control:** say an iPhone can't use Bluetooth instead of not listening ([#50](https://github.com/heyxenon/xenon-core/issues/50)) ([ce12299](https://github.com/heyxenon/xenon-core/commit/ce122993786e7fd38f1159eb564021eea8049fde))
* **join:** time out slow connections and limit wrong codes across accounts ([#60](https://github.com/heyxenon/xenon-core/issues/60)) ([b3f5eb2](https://github.com/heyxenon/xenon-core/commit/b3f5eb2e936956a3fb1e2aced47c8f55f2696cc7))
* **linux:** words, icons, keyring and sign-in page for the Linux app ([#51](https://github.com/heyxenon/xenon-core/issues/51)) ([88e0fbe](https://github.com/heyxenon/xenon-core/commit/88e0fbe16590d2306799339dbee2621842788e3c))
* **tools:** a failed tool tells the model in plain English ([#48](https://github.com/heyxenon/xenon-core/issues/48)) ([af7b7cd](https://github.com/heyxenon/xenon-core/commit/af7b7cd14f24deaab36d748c0a050ce05c70811e))
* **usage:** say usage counts, not anonymous ([#52](https://github.com/heyxenon/xenon-core/issues/52)) ([1c6c98a](https://github.com/heyxenon/xenon-core/commit/1c6c98aae6266bd7faa948f03d97c6147a98b1c2))
* **words:** name location in the Always location disclosure ([#46](https://github.com/heyxenon/xenon-core/issues/46)) ([61f6e46](https://github.com/heyxenon/xenon-core/commit/61f6e4625ba5c4fed9a89e671bfdb6e0b141c440))
* **words:** pair help names Full Keyboard Access ([#47](https://github.com/heyxenon/xenon-core/issues/47)) ([1c7ddc7](https://github.com/heyxenon/xenon-core/commit/1c7ddc74f8a45e03dec4a1a03e88d8326ac72fdc))
* **words:** Play's wording for the location all the time disclosure ([#55](https://github.com/heyxenon/xenon-core/issues/55)) ([259f4d4](https://github.com/heyxenon/xenon-core/commit/259f4d480cef1d7647709444ee5817ad23a2200d))

## [0.2.1](https://github.com/heyxenon/xenon-core/compare/v0.2.0...v0.2.1) (2026-12-20)


### Bug Fixes

* **build:** arm64 Linux builds, with arm64 hearing libraries ([#36](https://github.com/heyxenon/xenon-core/issues/36)) ([0ba1794](https://github.com/heyxenon/xenon-core/commit/0ba1794e467d4f2172e5d8703c0b21bca96e31cb))
* findings from the docs cross-check ([#42](https://github.com/heyxenon/xenon-core/issues/42)) ([b3e5cbc](https://github.com/heyxenon/xenon-core/commit/b3e5cbc49a770ef8312e495da72252b3dea115aa))
* new usage id each time sharing turns on ([#35](https://github.com/heyxenon/xenon-core/issues/35)) ([faedb06](https://github.com/heyxenon/xenon-core/commit/faedb06fac12ed7acc3fe2eb10e9ab4674aa48f5))
* **tools:** brief lists of another device's tools for small windows ([#39](https://github.com/heyxenon/xenon-core/issues/39)) ([6c35b76](https://github.com/heyxenon/xenon-core/commit/6c35b76d86964d4692380949638d9ed909972846))

## [0.2.0](https://github.com/heyxenon/xenon-core/compare/v0.1.0...v0.2.0) (2026-12-19)


### Features

* **android:** control a Fire TV through its remote service ([#2](https://github.com/heyxenon/xenon-core/issues/2)) ([0d34456](https://github.com/heyxenon/xenon-core/commit/0d34456cd67fd8198d8a1ceca93880f97bf1509a))


### Bug Fixes

* **bind:** read dates in the device's zone on Android ([#18](https://github.com/heyxenon/xenon-core/issues/18)) ([3a2ba33](https://github.com/heyxenon/xenon-core/commit/3a2ba334e56ce9245cca77058b574796dea94232))
* **chats:** close waits for Run, and the failed-turn test waits for its news ([#8](https://github.com/heyxenon/xenon-core/issues/8)) ([22e53ba](https://github.com/heyxenon/xenon-core/commit/22e53ba708ac24a743ea86cb64f3951284bdca52))
* **local:** take ui-venus 9b out of the model list until its licence is settled ([#31](https://github.com/heyxenon/xenon-core/issues/31)) ([0900383](https://github.com/heyxenon/xenon-core/commit/09003831dd8f1e3d6b76c019b28a94a7fef1b449))
* say when a notice can't show, and keep received files in Downloads ([#23](https://github.com/heyxenon/xenon-core/issues/23)) ([9dca503](https://github.com/heyxenon/xenon-core/commit/9dca503e92cb45c8570ad32d2c1761263071dd4a))
* **voice:** keep onnxruntime_go on the ONNX Runtime hearing ships ([#11](https://github.com/heyxenon/xenon-core/issues/11)) ([22acc0d](https://github.com/heyxenon/xenon-core/commit/22acc0d0746d08b7cba837ddadc5b52a9b3271f2))
