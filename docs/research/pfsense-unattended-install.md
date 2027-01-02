# Installing pfSense CE and REST API 2.8.1 unattended from a Nix derivation

Research for [#82](https://github.com/UnstoppableMango/terraform-provider-pfsense/issues/82), part of [#54](https://github.com/UnstoppableMango/terraform-provider-pfsense/issues/54).
[ADR 0005](https://github.com/UnstoppableMango/terraform-provider-pfsense/pull/81) has the Test image built by a Nix derivation with no human at the installer.
This note says what that derivation has to do, and which steps are possible at all.

Researched on 2027-01-02.
Nothing here was built or booted; every claim comes from reading source or docs.
Claims that could not be checked against a primary source are marked **Unverified**.

## Sources and access

- pfrest `pfSense-pkg-RESTAPI`, cloned at tag `v2.8.1` (`4190c8ca`), plus tags `v2.8.4` and `v2.9.0` fetched for comparison.
- `pfsense/pfsense` at `master` (`9363ac5b`, 2026-03-31, `src/etc/version` reads `2.9.0-DEVELOPMENT`) and branch `RELENG_2_7_2`.
- `pfsense/FreeBSD-src` at `devel-main` (2026-03-26) and `RELENG_2_7_2`, which hold the pfSense installer (`release/rc.local`, `usr.sbin/bsdinstall`).
- `NixOS/nix` and `NixOS/nixpkgs` at `master` (both 2027-01-01/02), `cachix/install-nix-action`, and `unmango/actions` at the commit CI pins.
- Netgate docs and forum pages, read through a fetch tool.
- Neither `pfsense/pfsense` nor `pfsense/FreeBSD-src` has a `RELENG_2_8_*` branch or a `v2.8.x` tag, so the exact 2.8.1 source is not public in those repositories.
  Installer and boot behaviour below is read from `RELENG_2_7_2` and `master`, the nearest public trees.
- The session's proxy refused every Netgate download host (`atxfiles.netgate.com`, `frafiles.netgate.com`, `sgpfiles.netgate.com`, `pkg.pfsense.org`, and a third-party mirror), so no ISO URL or size could be checked with a HEAD request.
  The pfrest release asset could be checked: `https://github.com/pfrest/pfSense-pkg-RESTAPI/releases/download/v2.8.1/pfSense-2.8.1-pkg-RESTAPI.pkg` answers 200, 917,741 bytes, last modified 2026-06-07.

## 1. Which CE release, where to fetch it, and whether it may go in a public cache

### REST API 2.8.1 supports only pfSense CE 2.8.1

`docs/INSTALL_AND_CONFIG.md` at `v2.8.1` lists CE 2.8.1 and Plus 25.11.1, 26.03 and 26.03.1.
The list is unchanged at `v2.8.4` and at `v2.9.0` (2026-07-28), so no newer package release moves CE forward either.
pfrest's own CI builds the OpenAPI schema against `pfSense-2.8.0-RELEASE` and `pfSense-2.8.1-RELEASE` VirtualBox VMs (`.github/workflows/build.yml`).

### There is no CE 2.8.1 installer image at a fixed URL

- Netgate staff (stephenw10, forum administrator) wrote in the thread [pfsense 2.8.1 ISO](https://forum.netgate.com/post/1227988) (2025-09): "there is no 2.8.1 ISO/Memstick image available and it's unlikely there will be", and "you can still install 2.7.2 from the legacy installer and then upgrade".
- The [Netgate Installer docs](https://docs.netgate.com/pfsense/en/latest/install/netinstaller.html) call it "the only available method for installing pfSense® software on all devices".
  Its image holds no pfSense packages and fetches them over the Internet, which is how it offers "choices between multiple versions".
  A forum user reports that 2.8.1 is among the versions it offers (same thread as above); **Unverified** whether it still offers 2.8.1 now that CE 2.9.0 is out (announced 2026-08-20, [forum](https://forum.netgate.com/post/1247564)), and the [download page](https://www.pfsense.org/download/) lists CE 2.9.2 as current.
- The [download docs](https://docs.netgate.com/pfsense/en/latest/install/download-installer-image.html) deliver the installer image through a Netgate Store checkout with an account ("The installer is free, but uses the checkout process for delivery"), not a public URL.
- Nothing on those pages describes an unattended or scripted mode for the Netgate Installer, and its source is not public, so whether it can be driven without a human is **Unverified**.
- The last offline CE image is 2.7.2, on the legacy mirror `https://atxfiles.netgate.com/mirror/downloads/` that Netgate staff link to in the threads above.
  The file name `pfSense-CE-2.7.2-RELEASE-amd64.iso.gz`, its size and a published `.sha256` beside it are **Unverified**, because the mirror was refused here.
  A file on that mirror is a fixed URL whose hash can be pinned in `fetchurl`, if it is still there.

### Licence and trademark

- The source is Apache 2.0 ([pfsense.org/license](https://pfsense.org/license)).
  The [ESF software terms](https://www.pfsense.org/assets/RCL-Terms-and-Conditions.pdf) allow "Redistribution and use of the pfSense® software, in source and binary forms, with or without modification", with notice conditions.
- The same document bars distributing "RCL Software", Netgate-branded software, and does not say which parts of a CE image are which.
  The CE builder compiles Netgate's `gnid` into the image when `GNID_REPO_BASE` is set (`tools/builder_common.sh`), and the Netgate Installer is itself Netgate software; whether an installed CE disk carries RCL-licensed parts is **Unverified**.
- ["Can I sell pfSense software"](https://docs.netgate.com/pfsense/en/latest/general/can-i-sell-pfsense.html) forbids commercial redistribution and says a modified distribution "CANNOT be called “pfSense” or anything similar".
  The [trademark page](https://www.netgate.com/company/legal/trademarks) requires written permission for uses likely to confuse.
- A Test image with a package and a config added is a modified distribution.
  Pushing it to a public Cachix cache is non-commercial binary redistribution, which the ESF terms seem to allow, but the RCL question and the naming rule are open.
  This is a reading of the terms, not legal advice: the safe default is a private Cachix cache, and asking Netgate before making it public.

## 2. How the install runs unattended under QEMU

### The 2.7.2 ISO supports a scripted install

`release/rc.local` on `RELENG_2_7_2` of `pfsense/FreeBSD-src` is the installer's entry point.
If `/etc/installerconfig` exists it runs `bsdinstall script /etc/installerconfig` and reboots when done, skipping the licence dialog and the menu.
`usr.sbin/bsdinstall/scripts/script` is FreeBSD's scripted install: the preamble sets variables such as `ZFSBOOT_DISKS` or `PARTITIONS` and `DISTRIBUTIONS`, and a second section after a `#!` line runs inside a chroot of the new system.
The interactive path passes pfSense-specific variables that a script would have to copy: `DISTRIBUTIONS="base.txz"` (the ISO has no `kernel.txz`), `ZFSBOOT_POOL_NAME=pfSense`, the `ZFSBOOT_DATASETS` layout, `ROOTPASS_PLAIN=pfsense` and the `BSDINSTALL_SKIP_*` flags.
The interactive `auto` script also runs `fix_fstab` and `copy_configxml_from_usb`, which the scripted path does not; **Unverified** whether a scripted install boots as cleanly as an interactive one.

Two things stand in the way on a serial console:

- On a console that is not syscons, `rc.local` asks `Console type [vt100]:` and reads stdin before it checks for `installerconfig`, so a serial install needs one Enter.
  With QEMU's default VGA present the check `kbdcontrol -d` succeeds and the prompt is skipped, but the console output is then on the VGA screen.
- The ISO builder writes only `autoboot_delay="3"` and `kern.cam.boot_delay=10000` into the installer's `loader.conf` (`create_iso_image` in `tools/builder_common.sh`), so whether loader and kernel output reach the serial port is **Unverified**.

Adding `/etc/installerconfig`, and `console="comconsole,vidconsole"` in `/boot/loader.conf`, means remastering the ISO.
`xorriso` can add files while replaying the original boot records, and runs in the Nix sandbox; that the remastered ISO still boots is **Unverified**.

### Other routes

- **Driving the menus**: the NixOS test driver's `Machine` has `send_console` (serial stdin), `wait_for_console_text` (serial regex), `send_key`/`send_chars` (QEMU monitor keystrokes) and `wait_for_text` (OCR) in `nixos/lib/test-driver/src/test_driver/machine/__init__.py`.
  `driver.create_machine(start_command=...)` starts a VM that is not NixOS; it warns that the SSH backdoor is not supported, and `start()` does not wait for the NixOS backdoor shell.
  `expect` against `qemu -nographic` does the same with less machinery.
- **Prior art**: [hargut/aws-packer-pfsense](https://github.com/hargut/aws-packer-pfsense) (2018, pfSense 2.4.2) drives the installer with a fixed list of Packer keystrokes and waits over VNC, then picks console option 8 (shell) and fetches `config.xml` into `/conf/config.xml` over Packer's HTTP server.
  pfrest upstream builds its VMs by hand (known, not re-derived here).
  No Nix-based pfSense or FreeBSD-installer automation turned up.
- **Writing a disk image directly from Linux**: the 2.7 installer lays out ZFS (pool `pfSense`, boot environment `ROOT/default`).
  Writing that from a Nix build would need the ZFS kernel module, which the sandbox cannot load, or a userspace ZFS writer; not a practical route.
- **Building CE from source** (`build.sh`, `tools/builder_common.sh`, with `create_ova_image` and memstick targets): it needs a FreeBSD build host, poudriere and Netgate's package repositories, and the 2.8.1 source is not public, so it cannot produce 2.8.1.
- **The Netgate Installer**: needs the Internet and a store checkout, and has no documented scripted mode.

## 3. How a checked-in `config.xml` gets onto the disk

pfSense reads three places, all in the public source:

1. **Installer copy**: `bsdinstall copy_configxml_from_usb` looks for `config.xml` or `conf/config.xml` on any FAT32 partition, copies it to `/cf/conf/config.xml`, removes `trigger_initial_wizard`, and touches `needs_package_sync` if the file contains `<package>` (`usr.sbin/bsdinstall/scripts/auto`, `RELENG_2_7_2`).
   The [docs](https://docs.netgate.com/pfsense/en/latest/backup/restore-during-install.html) say FAT or FAT32 with a partition table, not exFAT.
   It runs only on the interactive path.
2. **External Configuration Locator** (`src/etc/rc.ecl`, run from `src/etc/pfSense-rc` at every boot, before `rc.bootup`): it mounts each slice that is not the boot disk or swap, trying msdosfs, then UFS, then cd9660, then UDF, and restores `/config.xml` or `/config/config.xml`.
   On the first boot after an install it touches `needs_package_sync` and removes `trigger_initial_wizard`.
   Netgate's docs warn that leaving the drive attached restores it on every boot.
   For a throwaway VM that is useful: a Nix-built cd9660 or FAT image holding `config.xml`, attached to each Acceptance run, would apply the checked-in config at every boot without it being baked into the disk.
3. **Writing `/cf/conf/config.xml` directly**, from the chroot section of `installerconfig` or from the console shell.
   `config.inc` falls back to `/conf.default/config.xml` only when neither a `config.xml` nor a config backup can be read.

`needs_package_sync` matters because the REST API package is not in Netgate's repository.
With it set, `pfSense-rc` skips `pfSense-upgrade` and `rc.start_packages` on that boot, and `rc.bootup` runs `rc.package_reinstall_all` in the background.
With no network that retries `pkg update` and gives up after five attempts, leaving a notice; it does not remove installed packages (`package_reinstall_all` in `src/etc/inc/pkg-utils.inc`).
Without the flag, `rc.bootup` calls `register_all_installed_packages()`, which registers any installed package missing from `config.xml`.
Writing the file directly (route 3) with no `<package>` in it avoids the flag entirely.

### The smallest useful `config.xml`

pfSense's shipped default `config.xml` is not in the public tree at either `master` or `RELENG_2_7_2`; it is packaged as `pfSense-default-config` at build time (`core_pkg_create default-config` in `tools/builder_common.sh`).
What the source does show:

- The root element is `<pfsense>`, and `<version>` is upgraded on boot when older than `latest_config` (`23.3` in 2.7.2, `24.5` on `master`; 2.8.1's value is **Unverified**).
- A missing or unusable webGUI certificate is replaced with a self-signed one on start (`system_webgui_start` in `src/etc/inc/system.inc`), so the file needs no `<cert>`.
- The factory account is `admin`/`pfsense` (`globals.inc`).
- The REST API's settings live at `installedpackages/package[RESTAPI]/conf` (`Models/RESTAPISettings.inc`).
  Its defaults in `info.xml` already enable the API with `BasicAuth` and an access list allowing all IPv4 and IPv6, which is what the suite needs.
  Installing the package after the config is in place writes those defaults, so the checked-in file does not need a package section at all.

A sketch, **Unverified** against a running 2.8.1; a copy of 2.8.1's default config would be the better starting point:

```xml
<?xml version="1.0"?>
<pfsense>
	<version>23.3</version>
	<system>
		<hostname>pfsense</hostname>
		<domain>test</domain>
		<group><name>admins</name><scope>system</scope><gid>1999</gid><member>0</member><priv>page-all</priv></group>
		<user>
			<name>admin</name><scope>system</scope><groupname>admins</groupname><uid>0</uid>
			<bcrypt-hash><!-- bcrypt of the checked-in password --></bcrypt-hash>
		</user>
		<nextuid>2000</nextuid>
		<nextgid>2000</nextgid>
		<webgui><protocol>https</protocol></webgui>
		<enableserial/>
		<primaryconsole>serial</primaryconsole>
		<serialspeed>115200</serialspeed>
		<timezone>Etc/UTC</timezone>
	</system>
	<interfaces>
		<wan><enable/><if>vtnet0</if><ipaddr>dhcp</ipaddr></wan>
		<lan><enable/><if>vtnet1</if><ipaddr>192.168.1.1</ipaddr><subnet>24</subnet></lan>
	</interfaces>
</pfsense>
```

Putting the test harness on LAN rather than WAN lets the anti-lockout rule admit it and sidesteps WAN's private-network block: a QEMU user-mode network on `192.168.1.0/24` with a `hostfwd` to `192.168.1.1:443`.
An empty `<filter>` leaves LAN without its default allow rule; the anti-lockout rule still admits the webGUI port, which the REST API shares (**Unverified**).

## 4. Installing the REST API `.pkg` with no network

- The port's `Makefile.j2` declares no `RUN_DEPENDS` and sets `NO_ARCH`, and `make_package.py` vendors the Composer dependencies into the package, so `pkg-static add /path/to/pfSense-2.8.1-pkg-RESTAPI.pkg` needs no repository.
  pfrest's docs install from a URL; their release workflow uses `pkg -C /dev/null add` on a local file.
- The package's `pkg-install.in` POST-INSTALL runs `php -f /etc/rc.packages RESTAPI POST-INSTALL`, which registers it in `config.xml`, then builds endpoints, forms and schemas, restores `backup.json` if one exists, and restarts the webGUI.
  That needs a running pfSense, so the package should go in on the first boot of the installed system, not in the installer's chroot (running it in the chroot is **Unverified** and likely to half-fail).
- It survives later boots: it is a normal registered package.
  It survives an ECL or installer config import too, since neither removes packages; if the imported `config.xml` lacks the package entry, `register_all_installed_packages()` re-adds it with default settings, but any REST API settings in the old config are lost.
  Order matters: put the config in place first, then install the package, so the package's entry lands in the final config.
- The `.pkg` is a `fetchurl` with a pinned hash, attached to the VM on a Nix-built FAT or cd9660 disk, and mounted from the console shell.

## 5. Whether a Nix build with the `kvm` feature can do this, and GitHub runners

- Nix adds `kvm` to the default `system-features` when `/dev/kvm` is readable and writable by the daemon (`src/libstore/globals.cc`), and bind-mounts `/dev/kvm` into the sandbox when the feature is enabled (`linux-derivation-builder.cc`).
  A derivation with `requiredSystemFeatures = [ "kvm" ]` then builds only there.
- The sandbox has no network, but QEMU's user-mode networking runs inside QEMU, so host-guest traffic needs no host network; this is how NixOS tests run.
- CI's `unmango/actions/setup-nix` (pinned `e8bbcbd1`) calls `cachix/install-nix-action` v31.11.1, whose `enable_kvm` defaults to `true`: it adds a udev rule making `/dev/kvm` mode 0666 before installing Nix, so the daemon detects `kvm` and the `nixbld` users can open it.
  That `ubuntu-latest` has `/dev/kvm` at all for public repositories is already in ADR 0005 and not re-checked here.
- **What cannot run in the sandbox**: anything that fetches pfSense itself.
  A pure derivation can start only from a file with a fixed hash, and the only such CE file is the 2.7.2 ISO.
  The Netgate Installer, and an upgrade from 2.7.2 to 2.8.1, both download from Netgate at install time, and their output disk is not byte-reproducible, so it cannot be a fixed-output derivation either.
  Reaching 2.8.1 means a step outside the sandbox, with network, whose output disk is then added to the store and cached.
  Whether an upgrade from 2.7.2 can still stop at 2.8.1 now that 2.9 is current depends on Netgate keeping a 2.8.1 repository or a "previous stable" branch (`pkg_list_repos` in `pkg-utils.inc` reads the branch list Netgate supplies); **Unverified**.

## 6. Rough timings

No timing was measured.
The Packer prior art waits 45 seconds for the ISO to boot and about three more minutes of fixed keystroke delays through the install and first boot, on NVMe, for pfSense 2.4.2.
Estimates for 2.7.2 or 2.8.1 under KVM, **Unverified**: an install of about 2 to 5 minutes (extracting `base.txz` onto ZFS), a first boot with the package install of 2 to 3 minutes, and a cold boot of the finished image to a REST API that answers of about 1 to 2 minutes.
With the ECL, a first boot that sets `needs_package_sync` adds the background reinstall's retries, and a restore on each boot adds a config write.

## Recommended route

There is no way to reach CE 2.8.1 from a pinned file, so split the Test image into two steps.

1. **Mint, impure, rare.** A `nix run` script, run on hades with network, boots an installer under QEMU/KVM and produces a CE 2.8.1 disk with nothing else changed.
   Two candidates, to try in this order:
   - the 2.7.2 ISO, fetched with a pinned hash, remastered with `xorriso` to add `/etc/installerconfig` and a serial console, installed with no keystrokes, then upgraded to 2.8.1 from the console shell, if Netgate still serves a 2.8.1 repository;
   - the Netgate Installer image, downloaded once through the store checkout, driven over the serial console with `expect` or the NixOS test driver's console helpers, choosing CE 2.8.1 if it is still offered.

   The resulting qcow2 goes into the store with `nix store add-file`, and its hash is pinned in the repository.
   This is the step Cachix keeps; nothing can rebuild it from source.
2. **Configure, pure, every input change.** A derivation with `requiredSystemFeatures = [ "kvm" ]` takes the base disk, the `fetchurl` of the REST API package, and the checked-in `config.xml`.
   It boots the base disk once with a Nix-built FAT or cd9660 disk holding both files, and over the serial console copies `config.xml` to `/cf/conf/config.xml`, runs `pkg-static add`, and powers off.
   The output is the Test image.
   Attaching the config disk at every Acceptance run, so the ECL restores it at each boot, is an alternative to baking it in.

If neither candidate in step 1 can still produce 2.8.1, the fallback is to move off CE: pfrest also supports Plus, but Plus has no offline installer either and needs eligibility, so this is a question for #54, not a workaround.

## Open risks

- **No fixed source for 2.8.1** (blocker for a pure build): Netgate says no 2.8.1 ISO or memstick exists, and CE 2.9 is current.
  If the Netgate Installer and the upgrade repositories stop offering 2.8.1, there is no way to mint a new base image, only the one already cached.
- **Licence for a public cache**: binary redistribution looks allowed for ESF software, but RCL-licensed parts and the "cannot be called pfSense" rule for modified images are unresolved.
  Keep the cache private until Netgate answers.
- **Netgate Installer automation**: no documented scripted mode, closed source, and a store account is needed to download it.
- **Scripted 2.7.2 install**: skipping the interactive `auto` steps (`fix_fstab`, the pfSense extras) and booting a remastered ISO are both untested.
- **Serial console**: whether the installer media and the installed system put loader and kernel output on COM1 without remastering is unverified.
- **2.8.1 specifics**: config version, default config contents, and installer behaviour are read from 2.7.2 and `master`, because 2.8.x source is not public.
- **Timings**: all estimates; the first real build should record them, as ADR 0005 expects.
