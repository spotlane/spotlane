# Changelog

## [0.6.0](https://github.com/spotlane/spotlane/compare/v0.5.4...v0.6.0) (2026-12-28)


### Features

* add metrics and alert settings to the config and installers ([#45](https://github.com/spotlane/spotlane/issues/45)) ([c0fb4c5](https://github.com/spotlane/spotlane/commit/c0fb4c56562309485c85c6d8ce8ee9b5e782ca47))

## [0.5.4](https://github.com/spotlane/spotlane/compare/v0.5.3...v0.5.4) (2026-12-21)


### Bug Fixes

* **server:** adopt or delete the GCP VM of a launch that outlives its deadline ([#43](https://github.com/spotlane/spotlane/issues/43)) ([bf5151b](https://github.com/spotlane/spotlane/commit/bf5151b3c99635677cd0a26ff97ccff65e6d8aa1))

## [0.5.3](https://github.com/spotlane/spotlane/compare/v0.5.2...v0.5.3) (2026-12-19)


### Bug Fixes

* **images:** keep the build profile loaded during the Windows image build ([#41](https://github.com/spotlane/spotlane/issues/41)) ([78aebfc](https://github.com/spotlane/spotlane/commit/78aebfc223a2f09dea4834234362d1be8b6ac315))

## [0.5.2](https://github.com/spotlane/spotlane/compare/v0.5.1...v0.5.2) (2026-12-18)


### Bug Fixes

* **images:** lift the WinRM operation quota before uploading the agent ([#39](https://github.com/spotlane/spotlane/issues/39)) ([38af00a](https://github.com/spotlane/spotlane/commit/38af00ad2b18d5a76e2be6e130e2e91cd5b15d10))

## [0.5.1](https://github.com/spotlane/spotlane/compare/v0.5.0...v0.5.1) (2026-12-17)


### Bug Fixes

* **images:** delete the Packer account from GCP Windows images ([#37](https://github.com/spotlane/spotlane/issues/37)) ([af9f7c0](https://github.com/spotlane/spotlane/commit/af9f7c07d41e53f80824444b2b8d896cd1990d3e))

## [0.5.0](https://github.com/spotlane/spotlane/compare/v0.4.2...v0.5.0) (2026-12-17)


### Features

* **images:** skip sysprep on the AWS Windows image ([#35](https://github.com/spotlane/spotlane/issues/35)) ([6e17490](https://github.com/spotlane/spotlane/commit/6e17490de97cf89cd172ae597af780d772c47144))

## [0.4.2](https://github.com/spotlane/spotlane/compare/v0.4.1...v0.4.2) (2026-12-16)


### Bug Fixes

* **server:** keep starting GitHub jobs when the anonymous API limit runs out ([#33](https://github.com/spotlane/spotlane/issues/33)) ([be8d1f1](https://github.com/spotlane/spotlane/commit/be8d1f1e695c40dbcfabfb1cd7892618ae534af2))

## [0.4.1](https://github.com/spotlane/spotlane/compare/v0.4.0...v0.4.1) (2026-12-16)


### Bug Fixes

* **server:** leave machines of other installs in the same account alone ([#31](https://github.com/spotlane/spotlane/issues/31)) ([2574ca8](https://github.com/spotlane/spotlane/commit/2574ca8e9e1e5a73a39a7a09117b236620cc304e))

## [0.4.0](https://github.com/spotlane/spotlane/compare/v0.3.2...v0.4.0) (2026-12-16)


### Features

* add cache, sticky disks, GPU, Windows, private networking and warm pools ([#29](https://github.com/spotlane/spotlane/issues/29)) ([20a94fb](https://github.com/spotlane/spotlane/commit/20a94fb885d4957ebc5c8a31993b626589413394))

## [0.3.2](https://github.com/spotlane/spotlane/compare/v0.3.1...v0.3.2) (2026-12-11)


### Bug Fixes

* **gcp:** arm64 on C4A/N4A and a Cloud Run-safe /health check ([#27](https://github.com/spotlane/spotlane/issues/27)) ([b12a980](https://github.com/spotlane/spotlane/commit/b12a9807ac09fe86322e5599f709ebba4d676421))

## [0.3.1](https://github.com/spotlane/spotlane/compare/v0.3.0...v0.3.1) (2026-12-11)


### Bug Fixes

* **server:** name clouds whose offerings failed in the placement reason ([#25](https://github.com/spotlane/spotlane/issues/25)) ([6a848cb](https://github.com/spotlane/spotlane/commit/6a848cbd2012e37a181cd6ef5d07c1149afeec6e))

## [0.3.0](https://github.com/spotlane/spotlane/compare/v0.2.2...v0.3.0) (2026-12-10)


### ⚠ BREAKING CHANGES

* **labels:** jobs labelled runs-on=... are no longer handled.

### Features

* **agent:** print runner details in GitHub's "Set up job" step ([#23](https://github.com/spotlane/spotlane/issues/23)) ([46ed580](https://github.com/spotlane/spotlane/commit/46ed580f05cbfb1e6e5e4f1b39bd8f8dbcb9449a))


### Bug Fixes

* **labels:** accept only spotlane= job labels ([#19](https://github.com/spotlane/spotlane/issues/19)) ([e925769](https://github.com/spotlane/spotlane/commit/e92576903c4a485db02227fd71a0f02370d5b8be))

## [0.2.2](https://github.com/spotlane/spotlane/compare/v0.2.1...v0.2.2) (2026-12-10)


### Bug Fixes

* **aws:** one SQS queue policy per queue ([#20](https://github.com/spotlane/spotlane/issues/20)) ([1ee60f5](https://github.com/spotlane/spotlane/commit/1ee60f5b48de4e5f68e16c75527d7c9e451c7127))
* **images:** prefix build logs without GNU sed ([#21](https://github.com/spotlane/spotlane/issues/21)) ([d9a5cf0](https://github.com/spotlane/spotlane/commit/d9a5cf0f80ab8adfa0b7757802afa84a71854323))

## [0.2.1](https://github.com/spotlane/spotlane/compare/v0.2.0...v0.2.1) (2026-12-10)


### Bug Fixes

* **images:** scope builder ignore file to its Dockerfile ([#14](https://github.com/spotlane/spotlane/issues/14)) ([3ea7c36](https://github.com/spotlane/spotlane/commit/3ea7c368169f5f5dd1e72cad57c62b8ea3b42c57))

## [0.2.0](https://github.com/spotlane/spotlane/compare/v0.1.0...v0.2.0) (2026-12-10)


### Features

* **images:** build runner images in the operator's account ([#12](https://github.com/spotlane/spotlane/issues/12)) ([182ddeb](https://github.com/spotlane/spotlane/commit/182ddeb79d45299dfc861f156ad47332ca720f28))


### Bug Fixes

* **images:** upload binary after reboot and remove snaps in order ([#11](https://github.com/spotlane/spotlane/issues/11)) ([1eed9a7](https://github.com/spotlane/spotlane/commit/1eed9a74e317b904442284da4137eb4a4207865f))

## 0.1.0 (2026-12-09)


### Features

* add runner agent, cloud installers, and CI provider docs ([b7cdf5b](https://github.com/spotlane/spotlane/commit/b7cdf5bb0ce64cb0f9d4753d1fea2ef292a758cd))
* **deploy:** installer updates for the next server release ([#3](https://github.com/spotlane/spotlane/issues/3)) ([6b86c7a](https://github.com/spotlane/spotlane/commit/6b86c7a0ba72f3198a5d40202dd868f7b36cb69f))
* **deploy:** job history indexes and spend bucket TTL ([#6](https://github.com/spotlane/spotlane/issues/6)) ([596a828](https://github.com/spotlane/spotlane/commit/596a82823b3219e2a25bc8c0cf7911ae2ffe46f4))
* **gcp:** release plan, pinned installer checks and live GCP test ([#7](https://github.com/spotlane/spotlane/issues/7)) ([09575b2](https://github.com/spotlane/spotlane/commit/09575b2d95110086ae4c862dbde74f384b0f95ff))
* open-source Spotlane CLI and shared packages ([e2b0bb3](https://github.com/spotlane/spotlane/commit/e2b0bb394f8bd81256b7f8a2199368b763a25436))
* **release:** release-please pipeline, signed artifacts, AWS image copy ([#4](https://github.com/spotlane/spotlane/issues/4)) ([d9215fd](https://github.com/spotlane/spotlane/commit/d9215fde8300c4c6ed7bc54c69f71ee3fa623477))
