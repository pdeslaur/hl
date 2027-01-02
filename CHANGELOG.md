# Changelog

## [0.13.0](https://github.com/pdeslaur/hl/compare/v0.12.0...v0.13.0) (2027-01-02)


### Features

* **dashboard:** restart a single container from its service's page ([#507](https://github.com/pdeslaur/hl/issues/507)) ([b0afd31](https://github.com/pdeslaur/hl/commit/b0afd31a1eedc521780808cfbb55b3973ceed184))
* **hlet:** restart a single container when an admin asks ([#458](https://github.com/pdeslaur/hl/issues/458)) ([db68671](https://github.com/pdeslaur/hl/commit/db68671460a1376ba44ae8149efa17c6087f0f4e))


### Bug Fixes

* **agent:** remember the restarts an interrupted apply still owes ([#512](https://github.com/pdeslaur/hl/issues/512)) ([4b33f42](https://github.com/pdeslaur/hl/commit/4b33f42ab5f628531b88f1620f9650294d0fce5b))
* **chrony:** refuse an empty list or malformed time servers ([#548](https://github.com/pdeslaur/hl/issues/548)) ([4827b78](https://github.com/pdeslaur/hl/commit/4827b78e7f403401967affb56ee5f9ae18295651))
* **cli:** point hl apply to hl host apply for a host's name ([#553](https://github.com/pdeslaur/hl/issues/553)) ([e1552a7](https://github.com/pdeslaur/hl/commit/e1552a75a118855c1061a0a9f13fdb3b7ed48957))
* **cli:** print a workload's warnings when applying it ([#550](https://github.com/pdeslaur/hl/issues/550)) ([e7aee9f](https://github.com/pdeslaur/hl/commit/e7aee9f805b16756674e367c10a676a5ce96e052))
* **mtls:** accept a host's hlet as an mTLS caller ([#468](https://github.com/pdeslaur/hl/issues/468)) ([40ce142](https://github.com/pdeslaur/hl/commit/40ce142b225a6136852edea552f037fa264fbae8)), refs [#454](https://github.com/pdeslaur/hl/issues/454)
* **mtls:** name socket and requests where mtls.port isn't needed ([#472](https://github.com/pdeslaur/hl/issues/472)) ([f6747aa](https://github.com/pdeslaur/hl/commit/f6747aa9fe645016e38312781ed72e2d05c687a7))
* **mtls:** refuse mtls.port on a limited caller's target ([#471](https://github.com/pdeslaur/hl/issues/471)) ([5ae4d84](https://github.com/pdeslaur/hl/commit/5ae4d8442df25a86fd5b8a9c76e60733f1ba1e7a)), refs [#456](https://github.com/pdeslaur/hl/issues/456)
* **network:** keep the host off its services' VLANs ([#474](https://github.com/pdeslaur/hl/issues/474)) ([348fe65](https://github.com/pdeslaur/hl/commit/348fe651a049c7e86e48cd224356a86eba909095)), refs [#460](https://github.com/pdeslaur/hl/issues/460)
* **network:** refuse a host link that isn't an interface name ([#473](https://github.com/pdeslaur/hl/issues/473)) ([912fe92](https://github.com/pdeslaur/hl/commit/912fe920d1227217f015b1aeb39d3ff3a9b876c9))
* **network:** remove the interfaces of VLANs a host no longer has ([#500](https://github.com/pdeslaur/hl/issues/500)) ([c0712f7](https://github.com/pdeslaur/hl/commit/c0712f7dde6bb65dbb98102b948c735c7604430e))
* **nfs:** always mount NAS shares nosuid and nodev ([#546](https://github.com/pdeslaur/hl/issues/546)) ([ddbbdde](https://github.com/pdeslaur/hl/commit/ddbbddec9aa797a86ad9cff2381a887209f64bc2))
* **nfs:** keep a stuck pod or unmount from blocking share recovery ([#547](https://github.com/pdeslaur/hl/issues/547)) ([715b197](https://github.com/pdeslaur/hl/commit/715b19723479ae911d6a7ab8e1e206ac9a69bbb5))
* **nfs:** refuse NAS settings that add lines to mount units ([#545](https://github.com/pdeslaur/hl/issues/545)) ([cc8921d](https://github.com/pdeslaur/hl/commit/cc8921d963f40b0d6822d2657859fb67f1897a66))
* **service:** refuse . and .. segments in the names of files ([#477](https://github.com/pdeslaur/hl/issues/477)) ([9d5e56b](https://github.com/pdeslaur/hl/commit/9d5e56bf402815b715f39423fae4a39c897570ad))
* **service:** refuse a derived secret with an invalid variable name ([#478](https://github.com/pdeslaur/hl/issues/478)) ([466ccf8](https://github.com/pdeslaur/hl/commit/466ccf8edd737720119f2ed9244623172372f392))
* **service:** refuse names and paths that aren't plain ([#488](https://github.com/pdeslaur/hl/issues/488)) ([36191b1](https://github.com/pdeslaur/hl/commit/36191b1bb6c1f9b193f5f0b26d94b38e31e10d81))
* **service:** refuse unknown fields on files entries ([#496](https://github.com/pdeslaur/hl/issues/496)) ([9086a43](https://github.com/pdeslaur/hl/commit/9086a43223fc9af8f38f737c637585e6347f190d))
* **spire:** install the socket's SELinux rules with the agent ([#495](https://github.com/pdeslaur/hl/issues/495)) ([40a14c1](https://github.com/pdeslaur/hl/commit/40a14c1161490563cc98b51de66720f7d69db254))
* **ssh:** restart the SSH server when ssh.sshd is removed ([#513](https://github.com/pdeslaur/hl/issues/513)) ([5d8548e](https://github.com/pdeslaur/hl/commit/5d8548e005d8cf42e0d3964ab202d4ea5cfe9f21))

## [0.12.0](https://github.com/pdeslaur/hl/compare/v0.11.0...v0.12.0) (2027-01-01)


### ⚠ BREAKING CHANGES

* **spire:** modules.Needs.SPIFFEDelegates, modules.SPIFFEDelegate and the spiffe.delegated export are gone, and spire.#DelegatedID is now spire.#IdentityID. Export spiffe.identities with the unit that may get each identity instead. A lab using hl-agents must update it to 0.10.0 or later along with hl.

### Features

* **spire:** remove SPIRE delegates and the admin socket ([#449](https://github.com/pdeslaur/hl/issues/449)) ([74bc8f2](https://github.com/pdeslaur/hl/commit/74bc8f2214222704b51d19b255e25b37b7d65c67))

## [0.11.0](https://github.com/pdeslaur/hl/compare/v0.10.0...v0.11.0) (2027-01-01)


### Features

* **spire:** let a module give one unit several SPIFFE IDs ([#447](https://github.com/pdeslaur/hl/issues/447)) ([503a9bc](https://github.com/pdeslaur/hl/commit/503a9bc9a605b0517b5db68693935a45f91ddb92))


### Bug Fixes

* **agent:** hide a secret that an update removes from a file ([#441](https://github.com/pdeslaur/hl/issues/441)) ([750ae6f](https://github.com/pdeslaur/hl/commit/750ae6fefec0bb82b2c2c1f0431f50bdb15ec000))
* **caddy:** keep the ID token and claim headers that sign-in adds ([#445](https://github.com/pdeslaur/hl/issues/445)) ([5160a89](https://github.com/pdeslaur/hl/commit/5160a89c175f9f3956da51d44f9326bce6226290))
* **dashboard:** show a container that is still starting as starting ([#446](https://github.com/pdeslaur/hl/issues/446)) ([4d1ffef](https://github.com/pdeslaur/hl/commit/4d1ffef1014557a4fda01bcd699a3a02926e7c25)), refs [#439](https://github.com/pdeslaur/hl/issues/439)
* **hlet:** report a restarted service once its containers are up ([#448](https://github.com/pdeslaur/hl/issues/448)) ([dac47e2](https://github.com/pdeslaur/hl/commit/dac47e238f6205bec915f8e602e345ee6dc5bf69))
* **spec:** resolve packages imported only in a subdirectory ([#437](https://github.com/pdeslaur/hl/issues/437)) ([d56baad](https://github.com/pdeslaur/hl/commit/d56baadbe73097f9671849bd675d55aeaa56c4fc))

## [0.10.0](https://github.com/pdeslaur/hl/compare/v0.9.1...v0.10.0) (2027-01-01)


### Features

* **mesh:** warn when mesh.tailscale exposes a localhost the service relies on ([#432](https://github.com/pdeslaur/hl/issues/432)) ([949cf7a](https://github.com/pdeslaur/hl/commit/949cf7a4af9f29ee67a8d99b28c1d59a07043be5))

## [0.9.1](https://github.com/pdeslaur/hl/compare/v0.9.0...v0.9.1) (2027-01-01)


### Bug Fixes

* **caddy:** check the path a limited mTLS caller sends, not only its cleaned copy ([#422](https://github.com/pdeslaur/hl/issues/422)) ([724a421](https://github.com/pdeslaur/hl/commit/724a42150b388ca61506b56fa6de132ee64e0d24)), refs [#418](https://github.com/pdeslaur/hl/issues/418)
* **caddy:** keep the secret headers a spec names out of the logs ([#379](https://github.com/pdeslaur/hl/issues/379)) ([97e6cc1](https://github.com/pdeslaur/hl/commit/97e6cc16996f024904dab4d41ae08981cf061868))
* **hlet:** name the snapshot's runtime directory from its path ([#408](https://github.com/pdeslaur/hl/issues/408)) ([c8a4038](https://github.com/pdeslaur/hl/commit/c8a403811878ed85a15e46164df4695339487101))
* **jetkvm:** refuse hosts whose init isn't initd ([#388](https://github.com/pdeslaur/hl/issues/388)) ([027d126](https://github.com/pdeslaur/hl/commit/027d126cb7d128d5cc1bbdc5e15c38bc15e3fb5d))
* **lego:** mention the deploy hook in the renew script only when one is set ([#381](https://github.com/pdeslaur/hl/issues/381)) ([2833d8e](https://github.com/pdeslaur/hl/commit/2833d8e6170e479f51232a7cad11e49ff079b939))
* let requests finish when the dashboard or hlet stops ([#368](https://github.com/pdeslaur/hl/issues/368)) ([b25b752](https://github.com/pdeslaur/hl/commit/b25b75245ebeed57a3847c3d5a9f5df0d727fc26))
* **mtls:** remove a limited caller's query string when query is empty ([#431](https://github.com/pdeslaur/hl/issues/431)) ([b78ce08](https://github.com/pdeslaur/hl/commit/b78ce0843e64fae69880b8ffbe8484831e7f1c97)), refs [#419](https://github.com/pdeslaur/hl/issues/419)
* **restic:** require the mount holding the configured repository ([#374](https://github.com/pdeslaur/hl/issues/374)) ([6d18eef](https://github.com/pdeslaur/hl/commit/6d18eef7d6381fe141a16f2ed4b3a0e9ce3a7152))
* **tailscale:** keep the auth key out of process arguments ([#396](https://github.com/pdeslaur/hl/issues/396)) ([4c63fec](https://github.com/pdeslaur/hl/commit/4c63fecf4816990889afd1cb407e2a9a0bfe60b0)), refs [#390](https://github.com/pdeslaur/hl/issues/390)
* **wireguard:** name the deployed ruleset in the forwarder's rules.v4 comment ([#401](https://github.com/pdeslaur/hl/issues/401)) ([1085610](https://github.com/pdeslaur/hl/commit/1085610d13c9254fbed783e3ea323ed633207bfa))

## [0.9.0](https://github.com/pdeslaur/hl/compare/v0.8.0...v0.9.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* **certs:** on systemd hosts, certs.lego without a deployHook runs as the user its unit names, uid 1992 by default. It refuses a home under /home, /root, /run/user, /tmp or /var/tmp, and an exec DNS provider or a credentials file no longer has root's access. A second instance on a host needs its own uid.

### Features

* **dashboard:** restart, start and stop services for admins ([#367](https://github.com/pdeslaur/hl/issues/367)) ([c86c255](https://github.com/pdeslaur/hl/commit/c86c255ddb400a41c9d72f2ce5a8d6dc3e410b2e))
* **dashboard:** show the user Caddy signed in ([#362](https://github.com/pdeslaur/hl/issues/362)) ([774e29b](https://github.com/pdeslaur/hl/commit/774e29b11e306fbd0044a886f8a6a879d33d6e2b))
* **hlet:** let hlet start restart and stop units for the services the spec allows ([#361](https://github.com/pdeslaur/hl/issues/361)) ([5e26365](https://github.com/pdeslaur/hl/commit/5e2636598a1891438be934886adb46d7b96c1e65)), refs [#357](https://github.com/pdeslaur/hl/issues/357)
* **hlet:** restart and stop services when an admin asks through the dashboard ([#366](https://github.com/pdeslaur/hl/issues/366)) ([74c915c](https://github.com/pdeslaur/hl/commit/74c915c8e6372cab6449e83fb895fa0ed33e37c9))


### Bug Fixes

* **agent:** limit each service's time and output in a snapshot ([#348](https://github.com/pdeslaur/hl/issues/348)) ([a9c370e](https://github.com/pdeslaur/hl/commit/a9c370ea7b2f5fecc2b991b0a8482903ce04df38))
* **agent:** reload udev when gpu.udev is removed ([#352](https://github.com/pdeslaur/hl/issues/352)) ([cf52f58](https://github.com/pdeslaur/hl/commit/cf52f58b108b7b9b2a0950bcf6556694c393cb6c))
* **apparmor:** refuse sharing a profile's rules between services or with the host ([#303](https://github.com/pdeslaur/hl/issues/303)) ([1fd807f](https://github.com/pdeslaur/hl/commit/1fd807f7a75f9db5b1533366317657472833b33a))
* **backup:** isolate the offsite copy from the service whose user it runs as ([#309](https://github.com/pdeslaur/hl/issues/309)) ([9ec11a8](https://github.com/pdeslaur/hl/commit/9ec11a8c6a1f08cbcbca1feb2f7446aa4016081e)), refs [#215](https://github.com/pdeslaur/hl/issues/215)
* **certs:** sandbox lego's renewal on systemd hosts ([#306](https://github.com/pdeslaur/hl/issues/306)) ([8d0b13c](https://github.com/pdeslaur/hl/commit/8d0b13c8d7b1cdb6084ff580cb7d686e66092683)), refs [#226](https://github.com/pdeslaur/hl/issues/226)
* **credentials:** stop a service's user from escalating to root through its credentials directory ([#287](https://github.com/pdeslaur/hl/issues/287)) ([925c079](https://github.com/pdeslaur/hl/commit/925c079e04f12c69ba2e36de01e541af0f25a2ac))
* **dashboard:** show services as unknown when their host's snapshot is old ([#349](https://github.com/pdeslaur/hl/issues/349)) ([f08731f](https://github.com/pdeslaur/hl/commit/f08731f6e58efac412afea8a843d1098e268404a))
* **edge:** fail closed when the forwarder's firewall doesn't load at boot ([#320](https://github.com/pdeslaur/hl/issues/320)) ([b31ff1c](https://github.com/pdeslaur/hl/commit/b31ff1c276c115c837627d444c38752a0a1c5558))
* **hl-agent:** refuse options where they have no effect ([#347](https://github.com/pdeslaur/hl/issues/347)) ([10b41bb](https://github.com/pdeslaur/hl/commit/10b41bb4660f5fdb607026447da9803029d1eb28))
* **hlet:** only sample containers' cgroups in their service's own slice ([#350](https://github.com/pdeslaur/hl/issues/350)) ([c72fbac](https://github.com/pdeslaur/hl/commit/c72fbacd8ca14c22fd4366694c2da76714c72c0a))
* **wire:** name the file that shrank while it was sent ([#337](https://github.com/pdeslaur/hl/issues/337)) ([ef4e2e0](https://github.com/pdeslaur/hl/commit/ef4e2e0c93247035d97e5b85d31ecba0d2440c3a))


### Performance Improvements

* **agent:** report only the files hl asks about ([#330](https://github.com/pdeslaur/hl/issues/330)) ([d1d4278](https://github.com/pdeslaur/hl/commit/d1d4278b4b0bed549cb378d4e20758f81b3ec68a))

## [0.8.0](https://github.com/pdeslaur/hl/compare/v0.7.0...v0.8.0) (2026-12-30)


### ⚠ BREAKING CHANGES

* **certs:** lego now gets DNS credentials exactly as stored. If you added quotes or backslashes to one to work around the old behavior, remove them. A credential for lego holding a line break, even at its end, is now an error.
* **certs:** hl check now refuses some certificate settings that worked, such as uppercase domains, or a home with a trailing slash, a double slash or "..". After correcting the spelling of home, run hl host apply twice: the first apply deletes lego's files, and the second restores them.

### Bug Fixes

* **apparmor:** refuse profile names that aren't plain file names ([#188](https://github.com/pdeslaur/hl/issues/188)) ([1d617b7](https://github.com/pdeslaur/hl/commit/1d617b7848b17c59547de5f244c1c7cdec7d7211)), refs [#184](https://github.com/pdeslaur/hl/issues/184)
* **apparmor:** reload the profile when its rules are removed ([#189](https://github.com/pdeslaur/hl/issues/189)) ([00e15eb](https://github.com/pdeslaur/hl/commit/00e15ebdec7826f8d3f1e68659632a90891aa30b))
* **backup:** keep each service's restic cache in a private directory ([#230](https://github.com/pdeslaur/hl/issues/230)) ([2ffa40f](https://github.com/pdeslaur/hl/commit/2ffa40f3fabb5635aa8d224c36d69af9e8a94dae)), refs [#214](https://github.com/pdeslaur/hl/issues/214)
* **backup:** keep the report token out of curl's arguments ([#218](https://github.com/pdeslaur/hl/issues/218)) ([d9c8f26](https://github.com/pdeslaur/hl/commit/d9c8f26ed2d0f4dffa1f411ffeafbafe4d59b85f)), refs [#213](https://github.com/pdeslaur/hl/issues/213)
* **backup:** list excluded volumes in the backup unit, not marker files ([#231](https://github.com/pdeslaur/hl/issues/231)) ([d05c4db](https://github.com/pdeslaur/hl/commit/d05c4dba8038de1a3a7a0bad54952d192fd39e4f)), refs [#216](https://github.com/pdeslaur/hl/issues/216)
* **certs:** pass DNS credentials to lego unchanged ([#254](https://github.com/pdeslaur/hl/issues/254)) ([377cdf9](https://github.com/pdeslaur/hl/commit/377cdf9472acfc8ce22a106c0a2ab65b9121e4c8)), refs [#227](https://github.com/pdeslaur/hl/issues/227)
* **certs:** refuse unsafe values in lego's settings ([#244](https://github.com/pdeslaur/hl/issues/244)) ([ed938e1](https://github.com/pdeslaur/hl/commit/ed938e1e10f96ea34d39916ac556e94148cd3418)), refs [#228](https://github.com/pdeslaur/hl/issues/228)
* **certs:** stop only lego's own renewal loop on init.d hosts ([#245](https://github.com/pdeslaur/hl/issues/245)) ([c98dc46](https://github.com/pdeslaur/hl/commit/c98dc4634d7b2ea043ca5aa55d2d8c38b73df155))
* **compile:** let each binary choose its modules ([#239](https://github.com/pdeslaur/hl/issues/239)) ([5747c9f](https://github.com/pdeslaur/hl/commit/5747c9f8c7281d820c9e306cb05f22bf3822459e)), refs [#225](https://github.com/pdeslaur/hl/issues/225)
* **devid:** refuse host certificates that can sign others ([#187](https://github.com/pdeslaur/hl/issues/187)) ([4a491f1](https://github.com/pdeslaur/hl/commit/4a491f1f7d161aecb4d20382fb2e766e7a5983d1))
* **restic:** never run a repository's path as shell code ([#232](https://github.com/pdeslaur/hl/issues/232)) ([3fd59da](https://github.com/pdeslaur/hl/commit/3fd59da38fad3c8d894c68b07282b95ea806a75a)), refs [#217](https://github.com/pdeslaur/hl/issues/217)
* **secrets:** derive the bcrypt salt from the account name alone ([#180](https://github.com/pdeslaur/hl/issues/180)) ([1f9821e](https://github.com/pdeslaur/hl/commit/1f9821eeaaaa8bbe71d9159ff7fe84447063d83b)), refs [#178](https://github.com/pdeslaur/hl/issues/178)
* **secrets:** reject empty secret values ([#181](https://github.com/pdeslaur/hl/issues/181)) ([fcc0ab9](https://github.com/pdeslaur/hl/commit/fcc0ab95587672a3cf4655036cd9152f82d02822)), refs [#179](https://github.com/pdeslaur/hl/issues/179)

## [0.7.0](https://github.com/pdeslaur/hl/compare/v0.6.0...v0.7.0) (2026-12-29)


### Features

* **spire:** give each agent of a fleet its own SPIRE entry ([#169](https://github.com/pdeslaur/hl/issues/169)) ([daf34a1](https://github.com/pdeslaur/hl/commit/daf34a1f0bee0b72138311f642b9ea41be2237a2))
* **spire:** let a host module use the DelegatedIdentity API ([#170](https://github.com/pdeslaur/hl/issues/170)) ([4929cbd](https://github.com/pdeslaur/hl/commit/4929cbd76cbc45c4e29046a9e08fdca8c257c7b6))

## [0.6.0](https://github.com/pdeslaur/hl/compare/v0.5.2...v0.6.0) (2026-12-23)


### Features

* **console:** show the agent's upload progress for each host ([#164](https://github.com/pdeslaur/hl/issues/164)) ([8ec83c0](https://github.com/pdeslaur/hl/commit/8ec83c0047f3e797bb6dfb55552b88f4d5350f52))
* **dashboard:** show /var's disk when it has its own ([#160](https://github.com/pdeslaur/hl/issues/160)) ([bfff4f7](https://github.com/pdeslaur/hl/commit/bfff4f7fccb819bee695b5ead2373cc29f36cfa0))
* **hlet:** log disk usage every minute ([#161](https://github.com/pdeslaur/hl/issues/161)) ([945a9ec](https://github.com/pdeslaur/hl/commit/945a9ec7f2d2e78825d16500cae7a1a299f36f67))
* **modules:** let a workload module add its own subcommands ([#158](https://github.com/pdeslaur/hl/issues/158)) ([59ee133](https://github.com/pdeslaur/hl/commit/59ee1338bcf820dad9e5d5843e645cae7e5244ae))


### Bug Fixes

* **deploy:** check the agent's hash when installing it ([#163](https://github.com/pdeslaur/hl/issues/163)) ([97c51a2](https://github.com/pdeslaur/hl/commit/97c51a2f852a88f83e003eee7a21a25bb34c275b))
* **nfs:** wait for a boot's own mounts before healing ([#162](https://github.com/pdeslaur/hl/issues/162)) ([476d500](https://github.com/pdeslaur/hl/commit/476d5005fddda43a2403cb3691c88ea8c8aa7a24))

## [0.5.2](https://github.com/pdeslaur/hl/compare/v0.5.1...v0.5.2) (2026-12-21)


### Bug Fixes

* **service:** wait out a slow boot instead of failing a service's network ([#156](https://github.com/pdeslaur/hl/issues/156)) ([b66b1a1](https://github.com/pdeslaur/hl/commit/b66b1a1ff64df5c0b56897c09d9b51dfd7eb96ac))

## [0.5.1](https://github.com/pdeslaur/hl/compare/v0.5.0...v0.5.1) (2026-12-20)


### Bug Fixes

* **hlet:** sample only services that have a user of their own ([#154](https://github.com/pdeslaur/hl/issues/154)) ([a36d0d9](https://github.com/pdeslaur/hl/commit/a36d0d90b245d06c13ab0d6a48c277d4e29fe3d2))

## [0.5.0](https://github.com/pdeslaur/hl/compare/v0.4.0...v0.5.0) (2026-12-20)


### Features

* add first-class workloads and module-registered CLI subsurfaces ([#150](https://github.com/pdeslaur/hl/issues/150)) ([c1623f6](https://github.com/pdeslaur/hl/commit/c1623f6dec06f889596a136166102a8763870f7d))

## [0.4.0](https://github.com/pdeslaur/hl/compare/v0.3.1...v0.4.0) (2026-12-19)


### Features

* **release:** attach hl binaries to releases and publish a Homebrew formula ([#149](https://github.com/pdeslaur/hl/issues/149)) ([f4712f9](https://github.com/pdeslaur/hl/commit/f4712f990e89d2e9db45bd3ce2b43ba777715475))
* **transport:** reach the SSH agent on Windows ([#148](https://github.com/pdeslaur/hl/issues/148)) ([6ba7bb2](https://github.com/pdeslaur/hl/commit/6ba7bb2d9d87999bdda77da081af177b7bff7e9e))


### Bug Fixes

* **move:** don't let a failed unit block readying the new host ([#146](https://github.com/pdeslaur/hl/issues/146)) ([9183db5](https://github.com/pdeslaur/hl/commit/9183db5a6423d840519687069b90173777386ba9))

## [0.3.1](https://github.com/pdeslaur/hl/compare/v0.3.0...v0.3.1) (2026-12-18)


### Bug Fixes

* **hl-agent:** query user managers as their user, not through -M ([#143](https://github.com/pdeslaur/hl/issues/143)) ([3ef4d57](https://github.com/pdeslaur/hl/commit/3ef4d5757c42c1515e978d063df2b88addc4b151))

## [0.3.0](https://github.com/pdeslaur/hl/compare/v0.2.0...v0.3.0) (2026-12-16)


### Features

* **cli:** confirm the plan before hl apply and hl host apply ([#136](https://github.com/pdeslaur/hl/issues/136)) ([98972a4](https://github.com/pdeslaur/hl/commit/98972a49a3462a323fe2fd7a3fd8c4a0dc699431))
* **hlet:** keep samples across restarts ([#132](https://github.com/pdeslaur/hl/issues/132)) ([96a0edc](https://github.com/pdeslaur/hl/commit/96a0edc47b5b0033938a78b103de65793c91bc38))
* **oci:** refresh an expired session token ([#139](https://github.com/pdeslaur/hl/issues/139)) ([6ae3ed3](https://github.com/pdeslaur/hl/commit/6ae3ed38bdf2de341833e8a7a3f92e5a1244f5e1))
* **spec:** load CUE files from the spec's subdirectories ([#134](https://github.com/pdeslaur/hl/issues/134)) ([f23bc6e](https://github.com/pdeslaur/hl/commit/f23bc6e29007e26155c07d09969ef21de40a8953))
* **watchdog:** reset a hung host with its hardware watchdog ([#142](https://github.com/pdeslaur/hl/issues/142)) ([bba2a55](https://github.com/pdeslaur/hl/commit/bba2a55837c0be2c8c70227967001e5c9d8c7de9))


### Bug Fixes

* **agent:** start failed units when nothing else changes ([#140](https://github.com/pdeslaur/hl/issues/140)) ([5fa57d2](https://github.com/pdeslaur/hl/commit/5fa57d29c5af4b1e2ac8676ce97214d95c4209a7))
* **dashboard:** count memory the kernel can't drop, peak from samples ([#130](https://github.com/pdeslaur/hl/issues/130)) ([2fc15f9](https://github.com/pdeslaur/hl/commit/2fc15f9337fdf9a7e50d65161ecba5784e3802f9))
* **dashboard:** keep menu pane header sticky on scroll ([#141](https://github.com/pdeslaur/hl/issues/141)) ([19605bb](https://github.com/pdeslaur/hl/commit/19605bbed89d68ba336d66af8a5672587a2f178b))
* **hlet:** count reclaimable slab as cache, not memory ([#133](https://github.com/pdeslaur/hl/issues/133)) ([1086170](https://github.com/pdeslaur/hl/commit/1086170fa0873e9b637aa4e882ac29d8739fcf8d))
* **move:** ready the new host before the old one lets go ([#138](https://github.com/pdeslaur/hl/issues/138)) ([53a1fa5](https://github.com/pdeslaur/hl/commit/53a1fa5495776da2780f2f21d6e3e75d8b4e7a4c))
* **service:** hold the network namespace without a resident podman ([#129](https://github.com/pdeslaur/hl/issues/129)) ([5a07a82](https://github.com/pdeslaur/hl/commit/5a07a82abb2908cd55483fa3cf68df277d163876))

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
