# Changelog

## [0.2.0](https://github.com/pdeslaur/hl/compare/v0.1.0...v0.2.0) (2026-12-13)


### Features

* **agentbin:** embed the agent builds gzipped ([#111](https://github.com/pdeslaur/hl/issues/111)) ([5586cc3](https://github.com/pdeslaur/hl/commit/5586cc32161a7a728d9b334578b40cd5252db52a))
* **cli:** make hl host apply parallel (all hosts by default) and drop hl host add ([#123](https://github.com/pdeslaur/hl/issues/123)) ([65bd61e](https://github.com/pdeslaur/hl/commit/65bd61e36c1f45ead5289f3e72bef71e8912bcae))
* **dashboard:** add interactive time-series charts, fixed Y scales, and full-width workspace ([#122](https://github.com/pdeslaur/hl/issues/122)) ([7cac67a](https://github.com/pdeslaur/hl/commit/7cac67a98f338e27071458405f0dae540bf356c6))
* **dashboard:** add the dashboard, a card per service from each hlet ([#113](https://github.com/pdeslaur/hl/issues/113)) ([2dd153a](https://github.com/pdeslaur/hl/commit/2dd153a48b86bf25240d21ac4d3b7c0b8a3a6abe))
* **dashboard:** redesign as responsive split workbench ([#119](https://github.com/pdeslaur/hl/issues/119)) ([0edbce7](https://github.com/pdeslaur/hl/commit/0edbce70b75e70c0ec87eba567561f1cfccf11e2))
* **hl-agent:** add snapshot, each service's units and containers for hlet ([#107](https://github.com/pdeslaur/hl/issues/107)) ([b445099](https://github.com/pdeslaur/hl/commit/b445099c9428e09c270aa22d412342a0a20881bf))
* **hlet:** add hlet, serving a host's snapshot and live samples ([#110](https://github.com/pdeslaur/hl/issues/110)) ([ae4dabc](https://github.com/pdeslaur/hl/commit/ae4dabc8ae3bc1a0f15d3c2eed20a8af97963380))
* **hlet:** list facets' sidecar containers in the dashboard's spec.json ([#105](https://github.com/pdeslaur/hl/issues/105)) ([2df6507](https://github.com/pdeslaur/hl/commit/2df6507d38eea9835adc5afdd2131dbbf5ce4272))
* **hlet:** run hlet on every host with services ([#112](https://github.com/pdeslaur/hl/issues/112)) ([40c9e5e](https://github.com/pdeslaur/hl/commit/40c9e5e36af043f0d9d0d5abb70667cb12c07de1))
* **hlet:** run the dashboard as the service hlet.dashboard names ([#114](https://github.com/pdeslaur/hl/issues/114)) ([73cb94d](https://github.com/pdeslaur/hl/commit/73cb94d9a20cfb204613cd312d34408785dcbe89))
* **hlet:** snapshot every host with services each minute ([#108](https://github.com/pdeslaur/hl/issues/108)) ([4745cc1](https://github.com/pdeslaur/hl/commit/4745cc1e4c9abbade4acd431be92ecc8c70a4824))


### Bug Fixes

* **dashboard:** align service table columns consistently across hosts ([#124](https://github.com/pdeslaur/hl/issues/124)) ([95c5222](https://github.com/pdeslaur/hl/commit/95c52220bac1efe2fcc65853b16e87de04edd365))
* **dashboard:** match hl status on one-shots, leftover units and sensors ([#117](https://github.com/pdeslaur/hl/issues/117)) ([758831a](https://github.com/pdeslaur/hl/commit/758831afdb9da5b4e32da215c50975761389549f))
* **hl-agent:** run the snapshot's podman through setpriv, not runuser ([#116](https://github.com/pdeslaur/hl/issues/116)) ([815727a](https://github.com/pdeslaur/hl/commit/815727a81a973de4967ed0144968f8e6e03c36a6))
* **hlet:** label the agent's directory for systemd under SELinux ([#109](https://github.com/pdeslaur/hl/issues/109)) ([70b812c](https://github.com/pdeslaur/hl/commit/70b812c5cba961fbc7814323f167439e801046f0))
* **hlet:** let the system bus use the snapshot's pipes under SELinux ([#118](https://github.com/pdeslaur/hl/issues/118)) ([b096157](https://github.com/pdeslaur/hl/commit/b0961574e3499ec0dfb4dc11671b6914f5a91883))
* **hlet:** report working-set memory (memory.current - inactive_file) ([#121](https://github.com/pdeslaur/hl/issues/121)) ([8761754](https://github.com/pdeslaur/hl/commit/876175432edfb99f187852f453f5aadcfaab9473))
* **podman:** delegate memory and cpu cgroup controllers to user@.service ([#127](https://github.com/pdeslaur/hl/issues/127)) ([423f03b](https://github.com/pdeslaur/hl/commit/423f03b96457c979901bb4ca019b9dde1292f58b))
* **pod:** quote env values holding quotes or backslashes ([#125](https://github.com/pdeslaur/hl/issues/125)) ([52c8744](https://github.com/pdeslaur/hl/commit/52c8744e2d63937b49b719040d231de7a1fc9363))


### Performance Improvements

* **dashboard:** cache hlet polling and preserve table scroll on refresh ([#120](https://github.com/pdeslaur/hl/issues/120)) ([e5c969d](https://github.com/pdeslaur/hl/commit/e5c969d61ff05f48df0129b48d4f1450f40346dc))
* **dashboard:** fetch only new hlet samples on each poll ([#128](https://github.com/pdeslaur/hl/issues/128)) ([2f6c480](https://github.com/pdeslaur/hl/commit/2f6c48098f1eb65d002dce1a68a84910766fb96c))

## 0.1.0 (2026-12-12)


### Miscellaneous Chores

* prepare v0.1.0 release ([#102](https://github.com/pdeslaur/hl/issues/102)) ([871be66](https://github.com/pdeslaur/hl/commit/871be66c28e68f2487bb01d09b65daa85a06a8dd))
